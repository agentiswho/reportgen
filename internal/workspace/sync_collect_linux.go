//go:build linux

package workspace

import (
	"context"
	"errors"
	"time"

	"github.com/agentiswho/reportgen/internal/issues"
)

// collectAndCommit uses only a trusted in-process, authenticated source. The
// actual product adapter must enforce disclosure policy and bind its verified
// clock before using this primitive. Successful pagination is non-atomic, so
// the returned resource quality remains partial even after a durable commit.
func (s *issueSyncSession) collectAndCommit(ctx context.Context, source issues.VerifiedSource) (syncIssueResult, resourceSyncState, error) {
	if s == nil {
		return syncIssueResult{}, resourceSyncFailed, failure("SYNC_SESSION_CLOSED")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return syncIssueResult{}, resourceSyncCancelled, err
	}
	if s.completed {
		result := s.result
		result.Status = "already_completed"
		return result, resourceSyncPartial, nil
	}
	if s.closed {
		return syncIssueResult{}, resourceSyncFailed, failure("SYNC_SESSION_CLOSED")
	}
	scope, err := s.collectionScope(ctx)
	if err != nil {
		return syncCollectionFailure(ctx, err)
	}
	var evidence syncIssueEvidence
	switch s.plan.Mode {
	case "full":
		value, err := issues.CollectVerifiedRepository(ctx, source, scope, s.plan.principal, s.plan.RepositoryID)
		if err != nil {
			return syncCollectionFailure(ctx, err)
		}
		if value.Repository.ID != s.plan.RepositoryID {
			return syncIssueResult{}, resourceSyncFailed, failure("SOURCE_SCOPE_MISMATCH")
		}
		evidence.Full = &value
	case "incremental":
		since, valid := parseSyncStamp(s.plan.Since)
		if !valid {
			return syncIssueResult{}, resourceSyncFailed, failure("DATABASE_ERROR")
		}
		value, err := issues.CollectVerifiedSinceRepository(ctx, source, scope, s.plan.principal, s.plan.RepositoryID, since)
		if err != nil {
			return syncCollectionFailure(ctx, err)
		}
		if value.Repository.ID != s.plan.RepositoryID {
			return syncIssueResult{}, resourceSyncFailed, failure("SOURCE_SCOPE_MISMATCH")
		}
		evidence.Delta = &value
	default:
		return syncIssueResult{}, resourceSyncFailed, failure("DATABASE_ERROR")
	}
	result, err := commitIssueSync(ctx, s.opts, s.plan, evidence, time.Now())
	if Code(err) == "RECONCILIATION_REQUIRED" && s.plan.Mode == "incremental" && s.requested == issueSyncAuto {
		// A complete set of pages can refresh independently changing metadata;
		// it is still a non-atomic observation, and absence is not deletion.
		scope, scopeErr := s.collectionScope(ctx)
		if scopeErr != nil {
			return syncCollectionFailure(ctx, scopeErr)
		}
		full, fetchErr := issues.CollectVerifiedRepository(ctx, source, scope, s.plan.principal, s.plan.RepositoryID)
		if fetchErr != nil {
			return syncCollectionFailure(ctx, fetchErr)
		}
		promoted, promoteErr := promoteIssueSyncToFull(ctx, s.opts, s.plan)
		if promoteErr != nil {
			return syncCollectionFailure(ctx, promoteErr)
		}
		s.plan = promoted
		result, err = commitIssueSync(ctx, s.opts, s.plan, syncIssueEvidence{Full: &full}, time.Now())
	}
	if err != nil {
		return syncCollectionFailure(ctx, err)
	}
	s.completed, s.closed, s.result = true, true, result
	s.lease.close()
	return result, resourceSyncPartial, nil
}

func syncCollectionFailure(ctx context.Context, err error) (syncIssueResult, resourceSyncState, error) {
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return syncIssueResult{}, resourceSyncCancelled, err
	}
	return syncIssueResult{}, resourceSyncFailed, err
}

// collectionScope snapshots the original settings before network access. A
// change during fetch is detected before commit, but does not revoke a request
// already in progress. The commit transaction checks the settings again.
func (s *issueSyncSession) collectionScope(ctx context.Context) (issues.Scope, error) {
	store, err := openIssueStoreMode(ctx, s.opts, false, false)
	if err != nil {
		return issues.Scope{}, err
	}
	defer store.close()
	conn, err := store.db.db.Conn(ctx)
	if err != nil {
		return issues.Scope{}, sqliteError(err)
	}
	defer conn.Close()
	if _, err = conn.ExecContext(ctx, "BEGIN"); err != nil {
		return issues.Scope{}, sqliteError(err)
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	principal, err := sourcePrincipalTx(ctx, store, conn)
	if err != nil {
		return issues.Scope{}, err
	}
	if principal != s.plan.principal || store.id != s.plan.workspaceID {
		return issues.Scope{}, failure("SOURCE_INCONSISTENT")
	}
	if err = verifyExpectedSyncRepository(ctx, store, conn, s.plan.RepositoryID); err != nil {
		return issues.Scope{}, err
	}
	selected, err := selectedSyncRepository(ctx, conn, s.plan.owner, s.plan.repository)
	if err != nil || selected != s.plan.RepositoryID {
		return issues.Scope{}, failure("SOURCE_INCONSISTENT")
	}
	digest, err := issueSyncConfigDigest(store)
	if err != nil {
		return issues.Scope{}, err
	}
	if digest != s.plan.configDigest {
		return issues.Scope{}, failure("SOURCE_INCONSISTENT")
	}
	return issues.Scope{Host: store.scope.Host, Owner: store.scope.Owner, Repository: s.plan.repository, IncludeBodies: store.bodyAllowed, TypeFallback: store.typeFallback}, nil
}
