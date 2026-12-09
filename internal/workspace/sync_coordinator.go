package workspace

import (
	"context"
	"regexp"
	"strings"
)

// A resource job owns its transaction, validation and checkpoint. Success
// means the resource meets its completeness contract; a committed partial
// observation is not a successful resource. The coordinator reports the job's
// outcome; it does not make an unsafe job atomic or verify completeness.
type resourceSyncJob struct {
	ID  string
	Run func(context.Context) resourceSyncState
}

type resourceSyncState string

const (
	resourceSyncSuccess   resourceSyncState = "success"
	resourceSyncPartial   resourceSyncState = "partial"
	resourceSyncFailed    resourceSyncState = "failed"
	resourceSyncCancelled resourceSyncState = "cancelled"
	resourceSyncNotRun    resourceSyncState = "not_run"
	resourceSyncPlanned   resourceSyncState = "planned"
)

type resourceSyncOutcome struct {
	ID    string
	State resourceSyncState
}

type syncExecution struct {
	State     resourceSyncState
	Resources []resourceSyncOutcome
}

type syncExecutionOptions struct {
	Strict, AllowPartial, DryRun bool
}

var syncJobID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/-]{0,200}$`)

// coordinateResources validates the complete plan before invoking any job.
// Strict failure does not roll back other resources that committed already.
// Partial status is never success and must map to a nonzero adapter exit.
func coordinateResources(ctx context.Context, opts syncExecutionOptions, jobs []resourceSyncJob) (syncExecution, error) {
	if opts.Strict && opts.AllowPartial || len(jobs) == 0 || len(jobs) > 128 {
		return syncExecution{}, failure("SYNC_OPTIONS_INVALID")
	}
	seen := make(map[string]bool, len(jobs))
	result := syncExecution{Resources: make([]resourceSyncOutcome, len(jobs))}
	for i, job := range jobs {
		if len(job.ID) > 201 || !syncJobID.MatchString(job.ID) || job.Run == nil {
			return syncExecution{}, failure("SYNC_OPTIONS_INVALID")
		}
		key := strings.ToLower(job.ID)
		if seen[key] {
			return syncExecution{}, failure("SYNC_OPTIONS_INVALID")
		}
		for _, part := range strings.Split(job.ID, "/") {
			if part == "" || part == "." || part == ".." {
				return syncExecution{}, failure("SYNC_OPTIONS_INVALID")
			}
		}
		seen[key] = true
		result.Resources[i] = resourceSyncOutcome{ID: job.ID, State: resourceSyncNotRun}
	}
	if ctx.Err() != nil {
		result.State = resourceSyncCancelled
		return result, nil
	}
	if opts.DryRun {
		result.State = resourceSyncPlanned
		for i := range result.Resources {
			result.Resources[i].State = resourceSyncPlanned
		}
		return result, nil
	}
	anySuccess, incomplete, cancelled := false, false, false
	for i, job := range jobs {
		if ctx.Err() != nil || cancelled {
			cancelled = true
			continue
		}
		state := job.Run(ctx)
		switch state {
		case resourceSyncSuccess:
			anySuccess = true
		case resourceSyncPartial, resourceSyncFailed:
			incomplete = true
		case resourceSyncCancelled:
			cancelled = true
		default:
			state = resourceSyncFailed
			incomplete = true
		}
		result.Resources[i].State = state
	}
	switch {
	case cancelled || ctx.Err() != nil:
		result.State = resourceSyncCancelled
	case !incomplete:
		result.State = resourceSyncSuccess
	case opts.AllowPartial && anySuccess:
		result.State = resourceSyncPartial
	default:
		result.State = resourceSyncFailed
	}
	return result, nil
}
