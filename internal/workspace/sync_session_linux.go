//go:build linux

package workspace

import (
	"context"
	"sync"
	"time"
)

// issueSyncSession owns the resource lease from recovery through commit or
// failure. It is not a public adapter and does not authenticate source data or
// enforce disclosure policy. Production run writers must use this session;
// the lower-level primitives remain private for transactional testing.
type issueSyncSession struct {
	mu        sync.Mutex
	opts      Options
	lease     *issueSyncLease
	plan      syncIssuePlan
	requested issueSyncMode
	completed bool
	closed    bool
	result    syncIssueResult
}

func startIssueSyncSession(ctx context.Context, opts Options, repository string, startedAt time.Time, overlap time.Duration, clock syncSourceClock) (_ *issueSyncSession, err error) {
	return startIssueSyncSessionMode(ctx, opts, repository, startedAt, overlap, clock, issueSyncAuto)
}

func startIssueSyncSessionMode(ctx context.Context, opts Options, repository string, startedAt time.Time, overlap time.Duration, clock syncSourceClock, mode issueSyncMode) (_ *issueSyncSession, err error) {
	started, ok := syncTime(startedAt)
	source, sourceOK := syncTime(clock.SourceDate)
	received, receivedOK := syncTime(clock.ReceivedAt)
	if !validIssueSyncMode(mode) || !ok || !sourceOK || !receivedOK || source.Nanosecond() != 0 || source.Add(-time.Second).Year() < 1 || overlap <= 0 || overlap > 24*time.Hour || started.Before(received) || started.Sub(received) > 5*time.Minute {
		return nil, failure("SOURCE_INVALID")
	}
	if opts.Principal != nil {
		principal := *opts.Principal
		opts.Principal = &principal
	}
	opts.Repositories = append([]string(nil), opts.Repositories...)
	opts.Projects = append([]int(nil), opts.Projects...)
	lease, err := acquireIssueSyncLease(ctx, opts, repository)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			lease.close()
		}
	}()
	opts.ExpectedWorkspaceID = lease.workspaceID
	opts.expectedStore = lease.storeIdentity
	opts.expectedDatabase = lease.databaseIdentity
	opts.expectedRepositoryID = lease.repositoryID
	if _, err = recoverLockedIssueRuns(ctx, opts, lease, started); err != nil {
		return nil, err
	}
	plan, err := beginIssueSyncMode(ctx, opts, repository, started, overlap, clock, mode)
	if err != nil {
		return nil, err
	}
	if plan.workspaceID != lease.workspaceID || plan.RepositoryID != lease.repositoryID || plan.principal != lease.principalID {
		return nil, failure("SOURCE_INCONSISTENT")
	}
	return &issueSyncSession{opts: opts, lease: lease, plan: plan, requested: mode}, nil
}

func (s *issueSyncSession) commit(ctx context.Context, evidence syncIssueEvidence, completedAt time.Time) (syncIssueResult, error) {
	if s == nil {
		return syncIssueResult{}, failure("SYNC_SESSION_CLOSED")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.completed {
		result := s.result
		result.Status = "already_completed"
		return result, nil
	}
	if s.closed {
		return syncIssueResult{}, failure("SYNC_SESSION_CLOSED")
	}
	result, err := commitIssueSync(ctx, s.opts, s.plan, evidence, completedAt)
	if err != nil {
		return syncIssueResult{}, err
	}
	s.completed, s.closed, s.result = true, true, result
	s.lease.close()
	return result, nil
}

func (s *issueSyncSession) finish(ctx context.Context, status, code string, finishedAt time.Time) error {
	if s == nil {
		return failure("SYNC_SESSION_CLOSED")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return failure("SYNC_SESSION_CLOSED")
	}
	if err := finishIssueSync(ctx, s.opts, s.plan, status, code, finishedAt); err != nil {
		return err
	}
	s.closed = true
	s.lease.close()
	return nil
}

// close releases exclusivity without pretending the run completed. A future
// session can mark the remaining running record interrupted while leased.
func (s *issueSyncSession) close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		s.lease.close()
	}
}
