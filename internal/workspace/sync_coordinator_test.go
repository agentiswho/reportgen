package workspace

import (
	"context"
	"strings"
	"testing"
)

func TestSyncCoordinatorKeepsSuccessfulResourcesWithFailures(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts syncExecutionOptions
		want resourceSyncState
	}{
		{"default strict", syncExecutionOptions{}, resourceSyncFailed},
		{"explicit strict", syncExecutionOptions{Strict: true}, resourceSyncFailed},
		{"allow partial", syncExecutionOptions{AllowPartial: true}, resourceSyncPartial},
	} {
		t.Run(tc.name, func(t *testing.T) {
			committed := map[string]int{}
			jobs := []resourceSyncJob{
				{ID: "issues/app", Run: func(context.Context) resourceSyncState { committed["issues"]++; return resourceSyncSuccess }},
				{ID: "synthetic/app", Run: func(context.Context) resourceSyncState { return resourceSyncFailed }},
				{ID: "issues/other", Run: func(context.Context) resourceSyncState { committed["other"]++; return resourceSyncSuccess }},
			}
			result, err := coordinateResources(context.Background(), tc.opts, jobs)
			if err != nil || result.State != tc.want || committed["issues"] != 1 || committed["other"] != 1 || len(committed) != 2 {
				t.Fatal("resource independence or aggregate outcome failed", err)
			}
			if result.Resources[0].State != resourceSyncSuccess || result.Resources[1].State != resourceSyncFailed || result.Resources[2].State != resourceSyncSuccess {
				t.Fatal("resource outcomes lost")
			}
		})
	}
}

func TestSyncCoordinatorValidatesBeforeWorkAndDryRunIsPure(t *testing.T) {
	calls := 0
	job := resourceSyncJob{ID: "issues/app", Run: func(context.Context) resourceSyncState { calls++; return resourceSyncSuccess }}
	for _, tc := range []struct {
		name string
		opts syncExecutionOptions
		jobs []resourceSyncJob
	}{
		{"conflicting flags", syncExecutionOptions{Strict: true, AllowPartial: true}, []resourceSyncJob{job}},
		{"duplicate scoped job", syncExecutionOptions{}, []resourceSyncJob{job, {ID: "ISSUES/APP", Run: job.Run}}},
		{"path segment", syncExecutionOptions{}, []resourceSyncJob{job, {ID: "issues/../other", Run: job.Run}}},
		{"missing callback", syncExecutionOptions{}, []resourceSyncJob{job, {ID: "issues/other"}}},
		{"oversized job id", syncExecutionOptions{}, []resourceSyncJob{job, {ID: strings.Repeat("A", 1<<20), Run: job.Run}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := coordinateResources(context.Background(), tc.opts, tc.jobs); Code(err) != "SYNC_OPTIONS_INVALID" || calls != 0 {
				t.Fatal("invalid plan caused work", err)
			}
		})
	}
	result, err := coordinateResources(context.Background(), syncExecutionOptions{DryRun: true}, []resourceSyncJob{job})
	if err != nil || result.State != resourceSyncPlanned || result.Resources[0].State != resourceSyncPlanned || calls != 0 {
		t.Fatal("dry run invoked resource", err)
	}
}

func TestSyncCoordinatorHandlesPartialCancellationAndInvalidOutcomes(t *testing.T) {
	job := func(id string, state resourceSyncState) resourceSyncJob {
		return resourceSyncJob{ID: id, Run: func(context.Context) resourceSyncState { return state }}
	}
	for _, tc := range []struct {
		name string
		jobs []resourceSyncJob
		want resourceSyncState
	}{
		{"partial only", []resourceSyncJob{job("issues/app", resourceSyncPartial)}, resourceSyncFailed},
		{"invalid result", []resourceSyncJob{job("issues/app", "unexpected")}, resourceSyncFailed},
		{"all successful", []resourceSyncJob{job("issues/app", resourceSyncSuccess)}, resourceSyncSuccess},
		{"cancelled", []resourceSyncJob{job("issues/app", resourceSyncCancelled), job("issues/other", resourceSyncSuccess)}, resourceSyncCancelled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := coordinateResources(context.Background(), syncExecutionOptions{AllowPartial: true}, tc.jobs)
			if err != nil || result.State != tc.want {
				t.Fatal("unexpected aggregate outcome", err)
			}
			if tc.name == "cancelled" && result.Resources[1].State != resourceSyncNotRun {
				t.Fatal("work continued after cancellation")
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	result, err := coordinateResources(ctx, syncExecutionOptions{}, []resourceSyncJob{job("issues/app", resourceSyncSuccess)})
	if err != nil || result.State != resourceSyncCancelled || result.Resources[0].State != resourceSyncNotRun {
		t.Fatal("pre-cancelled run started work", err)
	}
	result, err = coordinateResources(ctx, syncExecutionOptions{DryRun: true}, []resourceSyncJob{job("issues/app", resourceSyncSuccess)})
	if err != nil || result.State != resourceSyncCancelled || result.Resources[0].State != resourceSyncNotRun {
		t.Fatal("cancelled dry-run reported a completed plan", err)
	}
}
