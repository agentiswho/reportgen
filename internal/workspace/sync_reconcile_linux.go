//go:build linux

package workspace

import "context"

// promoteIssueSyncToFull changes only a still-running incremental plan. The
// original start cutoff and checkpoint remain unchanged; the subsequent full
// commit rechecks scope, baseline, checkpoint and configuration in its own
// transaction. The caller must retain the resource lease throughout.
func promoteIssueSyncToFull(ctx context.Context, opts Options, plan syncIssuePlan) (syncIssuePlan, error) {
	if !syncID(plan.RunID) || plan.Mode != "incremental" || plan.Since == "" || !plan.checkpoint.exists {
		return syncIssuePlan{}, failure("SOURCE_INVALID")
	}
	s, tx, err := openVerifiedIssueSyncWrite(ctx, opts)
	if err != nil {
		return syncIssuePlan{}, err
	}
	defer s.close()
	defer tx.Rollback()
	principal, err := sourcePrincipalTx(ctx, s, tx)
	if err != nil {
		return syncIssuePlan{}, err
	}
	if s.id != plan.workspaceID || principal != plan.principal || opts.expectedRepositoryID != plan.RepositoryID {
		return syncIssuePlan{}, failure("SOURCE_INCONSISTENT")
	}
	result, err := tx.ExecContext(ctx, `UPDATE issue_sync_runs SET mode='full',since_at=NULL WHERE id=? AND workspace_id=? AND repository_id=? AND principal_id=? AND config_digest=? AND baseline_sequence=? AND baseline_snapshot_id=? AND previous_checkpoint_run_id IS ? AND previous_watermark IS ? AND previous_checkpoint_sequence IS ? AND previous_checkpoint_snapshot_id IS ? AND mode='incremental' AND started_at=? AND source_date=? AND clock_received_at=? AND cutoff=? AND overlap_ns=? AND since_at=? AND status='running' AND error_code IS NULL AND completed_at IS NULL AND result_snapshot_id IS NULL AND result_observation_sequence IS NULL AND result_reused IS NULL`, plan.RunID, plan.workspaceID, plan.RepositoryID, plan.principal, plan.configDigest[:], plan.baselineSequence, plan.baseline, nullableSyncString(plan.checkpoint.run), nullableSyncString(plan.checkpoint.watermark), nullableSyncSequence(plan.checkpoint), nullableSyncString(plan.checkpoint.snapshot), plan.started, plan.sourceDate, plan.clockReceived, plan.cutoff, int64(plan.overlap), plan.Since)
	if err != nil {
		return syncIssuePlan{}, sqliteError(err)
	}
	if count, countErr := result.RowsAffected(); countErr != nil || count != 1 {
		return syncIssuePlan{}, failure("SYNC_CONFLICT")
	}
	if err = tx.Commit(); err != nil {
		return syncIssuePlan{}, sqliteError(err)
	}
	plan.Mode, plan.Since = "full", ""
	return plan, nil
}
