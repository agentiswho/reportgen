//go:build linux

package workspace

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/agentiswho/reportgen/internal/issues"
)

type syncIssuePlan struct {
	RunID, RepositoryID, Mode, Since                                                                string
	workspaceID, principal, owner, repository, baseline, started, sourceDate, clockReceived, cutoff string
	baselineSequence                                                                                int64
	overlap                                                                                         time.Duration
	checkpoint                                                                                      syncCheckpoint
	configDigest                                                                                    [32]byte
}

// syncSourceClock must be supplied by a trusted adapter from an authenticated
// GitHub response observed before the run starts. Date has one-second HTTP
// precision. This primitive does not itself verify the response or clock.
type syncSourceClock struct{ SourceDate, ReceivedAt time.Time }
type syncIssueResult struct {
	SnapshotID string
	Reused     bool
	Status     string
}
type syncIssueEvidence struct {
	Full  *issues.Snapshot
	Delta *issues.Delta
}

type issueSyncMode string

const (
	issueSyncAuto        issueSyncMode = "auto"
	issueSyncFull        issueSyncMode = "full"
	issueSyncIncremental issueSyncMode = "incremental"
)

func validIssueSyncMode(mode issueSyncMode) bool {
	return mode == issueSyncAuto || mode == issueSyncFull || mode == issueSyncIncremental
}

type syncCheckpoint struct {
	run, watermark, snapshot string
	sequence                 int64
	exists                   bool
	configDigest             [32]byte
}

func syncTime(t time.Time) (time.Time, bool) {
	u := t.UTC()
	return u, !t.IsZero() && u.Year() >= 1 && u.Year() <= 9999
}
func syncStamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
func parseSyncStamp(value string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}, false
	}
	u, ok := syncTime(t)
	return u, ok && syncStamp(u) == value
}
func syncID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// Columns passed to these helpers are fixed SQL identifiers, never input.
func syncText(column string, limit int) string {
	return "CASE WHEN typeof(" + column + ")='text' AND length(CAST(" + column + " AS BLOB))<=" + strconv.Itoa(limit) + " THEN " + column + " END"
}
func syncOptionalText(column string, limit int) string {
	return "CASE WHEN " + column + " IS NULL THEN NULL WHEN typeof(" + column + ")='text' AND length(CAST(" + column + " AS BLOB))<=" + strconv.Itoa(limit) + " THEN " + column + " ELSE char(0) END"
}
func syncInteger(column string) string {
	return "CASE WHEN typeof(" + column + ")='integer' THEN " + column + " END"
}
func syncOptionalInteger(column string) string {
	return "CASE WHEN " + column + " IS NULL THEN NULL WHEN typeof(" + column + ")='integer' THEN " + column + " ELSE -1 END"
}

func issueSyncConfigDigest(s *issueStore) ([32]byte, error) {
	data, err := json.Marshal(struct {
		Version       int
		Scope         sourceScope
		IncludeBodies bool
		TypeFallback  map[string]string
	}{1, s.scope, s.bodyAllowed, s.typeFallback})
	if err != nil {
		return [32]byte{}, failure("CONFIG_INVALID")
	}
	return sha256.Sum256(data), nil
}

type syncQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func sourcePrincipalTx(ctx context.Context, s *issueStore, tx syncQuery) (string, error) {
	if err := s.checkScope(ctx, tx); err != nil {
		return "", err
	}
	var principal sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT `+syncText("principal_id", 19)+` FROM source_scope WHERE workspace_id=?`, s.id).Scan(&principal); err != nil {
		return "", sqliteError(err)
	}
	if !principal.Valid || !validIssueID(principal.String) || s.observed == nil {
		return "", failure("WORKSPACE_PRINCIPAL_UNBOUND")
	}
	if principal.String != *s.observed {
		return "", failure("WORKSPACE_PRINCIPAL_MISMATCH")
	}
	return principal.String, nil
}
func selectedSyncRepository(ctx context.Context, tx syncQuery, owner, repo string) (string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT `+syncText("id", 19)+` FROM issue_repositories WHERE owner=? COLLATE NOCASE AND name=? COLLATE NOCASE LIMIT 2`, owner, repo)
	if err != nil {
		return "", sqliteError(err)
	}
	defer rows.Close()
	if !rows.Next() {
		if err = rows.Err(); err != nil {
			return "", sqliteError(err)
		}
		return "", failure("SOURCE_NOT_RETAINED")
	}
	var id string
	if err = rows.Scan(&id); err != nil {
		return "", sqliteError(err)
	}
	if rows.Next() {
		return "", failure("SOURCE_INCONSISTENT")
	}
	if err = rows.Err(); err != nil {
		return "", sqliteError(err)
	}
	if !validIssueID(id) {
		return "", failure("DATABASE_ERROR")
	}
	return id, nil
}
func latestIssueObservation(ctx context.Context, tx *sql.Tx, repoID string) (int64, string, error) {
	var seq int64
	var id string
	err := tx.QueryRowContext(ctx, `SELECT `+syncInteger("o.sequence")+`,`+syncText("o.snapshot_id", 32)+` FROM issue_observations o JOIN issue_snapshots s ON s.id=o.snapshot_id WHERE s.repository_id=? ORDER BY o.sequence DESC LIMIT 1`, repoID).Scan(&seq, &id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", failure("SOURCE_NOT_RETAINED")
	}
	if err != nil {
		return 0, "", sqliteError(err)
	}
	if seq <= 0 || !syncID(id) {
		return 0, "", failure("DATABASE_ERROR")
	}
	return seq, id, nil
}
func readSyncCheckpoint(ctx context.Context, tx *sql.Tx, workspaceID, repoID, principal string) (syncCheckpoint, error) {
	var cp syncCheckpoint
	var runDigest []byte
	var hasRunError int
	var runWorkspace, runRepo, runPrincipal, runStatus, runCutoff, runSourceDate, runReceived, runStarted, runSnapshot, observationSnapshot, snapshotRepo sql.NullString
	var runSequence, runReused, runOverlap sql.NullInt64
	columns := []string{syncText("c.run_id", 32), syncText("c.watermark", 64), syncInteger("c.observation_sequence"), syncText("c.snapshot_id", 32), syncText("r.workspace_id", 32), syncText("r.repository_id", 19), syncText("r.principal_id", 19), syncText("r.status", 16), syncText("r.cutoff", 64), syncText("r.source_date", 64), syncText("r.clock_received_at", 64), syncText("r.started_at", 64), syncInteger("r.overlap_ns"), syncText("r.result_snapshot_id", 32), syncInteger("r.result_observation_sequence"), syncInteger("r.result_reused"), syncText("o.snapshot_id", 32), syncText("s.repository_id", 19), "CASE WHEN typeof(r.config_digest)='blob' AND length(r.config_digest)=32 THEN r.config_digest END", "CASE WHEN r.error_code IS NULL THEN 0 ELSE 1 END"}
	err := tx.QueryRowContext(ctx, `SELECT `+strings.Join(columns, ",")+` FROM issue_sync_checkpoints c LEFT JOIN issue_sync_runs r ON r.id=c.run_id LEFT JOIN issue_observations o ON o.sequence=c.observation_sequence LEFT JOIN issue_snapshots s ON s.id=c.snapshot_id WHERE c.workspace_id=? AND c.repository_id=?`, workspaceID, repoID).Scan(&cp.run, &cp.watermark, &cp.sequence, &cp.snapshot, &runWorkspace, &runRepo, &runPrincipal, &runStatus, &runCutoff, &runSourceDate, &runReceived, &runStarted, &runOverlap, &runSnapshot, &runSequence, &runReused, &observationSnapshot, &snapshotRepo, &runDigest, &hasRunError)
	if errors.Is(err, sql.ErrNoRows) {
		return cp, nil
	}
	if err != nil {
		return cp, sqliteError(err)
	}
	if hasRunError != 0 || len(runDigest) != sha256.Size || !syncID(cp.run) || !syncID(cp.snapshot) || cp.sequence <= 0 || !runWorkspace.Valid || runWorkspace.String != workspaceID || !runRepo.Valid || runRepo.String != repoID || !runPrincipal.Valid || runPrincipal.String != principal || !runStatus.Valid || runStatus.String != "success" || !runCutoff.Valid || runCutoff.String != cp.watermark || !runSourceDate.Valid || !runReceived.Valid || !runStarted.Valid || !runOverlap.Valid || runOverlap.Int64 <= 0 || runOverlap.Int64 > int64(24*time.Hour) || !runSnapshot.Valid || runSnapshot.String != cp.snapshot || !runSequence.Valid || runSequence.Int64 != cp.sequence || !runReused.Valid || runReused.Int64 < 0 || runReused.Int64 > 1 || !observationSnapshot.Valid || observationSnapshot.String != cp.snapshot || !snapshotRepo.Valid || snapshotRepo.String != repoID {
		return syncCheckpoint{}, failure("DATABASE_ERROR")
	}
	if _, ok := parseSyncStamp(cp.watermark); !ok {
		return syncCheckpoint{}, failure("DATABASE_ERROR")
	}
	source, sourceOK := parseSyncStamp(runSourceDate.String)
	received, receivedOK := parseSyncStamp(runReceived.String)
	started, startedOK := parseSyncStamp(runStarted.String)
	if !sourceOK || source.Nanosecond() != 0 || syncStamp(source.Add(-time.Second)) != cp.watermark || !receivedOK || !startedOK || started.Before(received) || started.Sub(received) > 5*time.Minute {
		return syncCheckpoint{}, failure("DATABASE_ERROR")
	}
	cp.exists = true
	copy(cp.configDigest[:], runDigest)
	return cp, nil
}
func nullableSyncString(v string) any {
	if v == "" {
		return nil
	}
	return v
}
func nullableSyncSequence(cp syncCheckpoint) any {
	if !cp.exists {
		return nil
	}
	return cp.sequence
}

// beginIssueSync records a plan after binding an existing repository and source
// principal. It is an internal primitive; callers must separately enforce
// policy and bind actual source evidence before committing a result.
func beginIssueSync(ctx context.Context, opts Options, repo string, startedAt time.Time, overlap time.Duration, clock syncSourceClock) (syncIssuePlan, error) {
	return beginIssueSyncMode(ctx, opts, repo, startedAt, overlap, clock, issueSyncAuto)
}

func beginIssueSyncMode(ctx context.Context, opts Options, repo string, startedAt time.Time, overlap time.Duration, clock syncSourceClock, requested issueSyncMode) (syncIssuePlan, error) {
	started, ok := syncTime(startedAt)
	sourceDate, sourceOK := syncTime(clock.SourceDate)
	received, receivedOK := syncTime(clock.ReceivedAt)
	if !validIssueSyncMode(requested) || !ok || !sourceOK || !receivedOK || sourceDate.Nanosecond() != 0 || overlap <= 0 || overlap > 24*time.Hour || started.Before(received) || started.Sub(received) > 5*time.Minute {
		return syncIssuePlan{}, failure("SOURCE_INVALID")
	}
	// Subtract one second for the precision of the supplied source clock. This
	// cutoff is safe only when this one-second margin and the later overlap
	// cover a proven bound on source timestamp skew, precision and latency.
	// An HTTP Date header alone proves no such bound and cannot authorize wiring.
	cutoff := sourceDate.Add(-time.Second)
	if cutoff.Year() < 1 {
		return syncIssuePlan{}, failure("SOURCE_INVALID")
	}
	s, tx, err := openVerifiedIssueSyncWrite(ctx, opts)
	if err != nil {
		return syncIssuePlan{}, err
	}
	defer s.close()
	defer tx.Rollback()
	if !s.allowed(issues.Repository{Owner: s.scope.Owner, Name: repo}) {
		return syncIssuePlan{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	principal, err := sourcePrincipalTx(ctx, s, tx)
	if err != nil {
		return syncIssuePlan{}, err
	}
	repoID, err := selectedSyncRepository(ctx, tx, s.scope.Owner, repo)
	if err != nil {
		return syncIssuePlan{}, err
	}
	if opts.expectedRepositoryID != "" && repoID != opts.expectedRepositoryID {
		return syncIssuePlan{}, failure("SOURCE_INCONSISTENT")
	}
	seq, snapshotID, err := latestIssueObservation(ctx, tx, repoID)
	if err != nil {
		return syncIssuePlan{}, err
	}
	digest, err := issueSyncConfigDigest(s)
	if err != nil {
		return syncIssuePlan{}, err
	}
	cp, err := readSyncCheckpoint(ctx, tx, s.id, repoID, principal)
	if err != nil {
		return syncIssuePlan{}, err
	}
	mode, since := "full", ""
	if cp.exists {
		watermark, _ := parseSyncStamp(cp.watermark)
		if cutoff.Before(watermark) {
			return syncIssuePlan{}, failure("SYNC_CLOCK_SKEW")
		}
		if requested != issueSyncFull && cp.sequence == seq && cp.snapshot == snapshotID && cp.configDigest == digest {
			lower := watermark.Add(-overlap)
			if lower.Year() < 1 {
				return syncIssuePlan{}, failure("SOURCE_INVALID")
			}
			mode = "incremental"
			since = syncStamp(lower)
		}
	}
	if requested == issueSyncIncremental && mode != "incremental" {
		return syncIssuePlan{}, failure("SYNC_FULL_REQUIRED")
	}
	id, err := randomID()
	if err != nil {
		return syncIssuePlan{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO issue_sync_runs(id,workspace_id,repository_id,principal_id,config_digest,baseline_sequence,baseline_snapshot_id,previous_checkpoint_run_id,previous_watermark,previous_checkpoint_sequence,previous_checkpoint_snapshot_id,mode,started_at,source_date,clock_received_at,cutoff,overlap_ns,since_at,status) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,'running')`, id, s.id, repoID, principal, digest[:], seq, snapshotID, nullableSyncString(cp.run), nullableSyncString(cp.watermark), nullableSyncSequence(cp), nullableSyncString(cp.snapshot), mode, syncStamp(started), syncStamp(sourceDate), syncStamp(received), syncStamp(cutoff), int64(overlap), nullableSyncString(since))
	if err != nil {
		return syncIssuePlan{}, sqliteError(err)
	}
	if err = tx.Commit(); err != nil {
		return syncIssuePlan{}, sqliteError(err)
	}
	return syncIssuePlan{RunID: id, RepositoryID: repoID, Mode: mode, Since: since, workspaceID: s.id, principal: principal, owner: s.scope.Owner, repository: strings.ToLower(repo), baseline: snapshotID, started: syncStamp(started), sourceDate: syncStamp(sourceDate), clockReceived: syncStamp(received), cutoff: syncStamp(cutoff), baselineSequence: seq, overlap: overlap, checkpoint: cp, configDigest: digest}, nil
}

// commitIssueSync consumes only trusted in-process evidence bound by the caller
// to the same verified source principal and repository. It does not authenticate
// a collector or enforce disclosure policy by itself.
func commitIssueSync(ctx context.Context, opts Options, plan syncIssuePlan, evidence syncIssueEvidence, completedAt time.Time) (syncIssueResult, error) {
	completed, ok := syncTime(completedAt)
	if !syncID(plan.RunID) || !ok || (evidence.Full == nil) == (evidence.Delta == nil) {
		return syncIssueResult{}, failure("SOURCE_INVALID")
	}
	s, tx, err := openVerifiedIssueSyncWrite(ctx, opts)
	if err != nil {
		return syncIssueResult{}, err
	}
	defer s.close()
	defer tx.Rollback()
	principal, err := sourcePrincipalTx(ctx, s, tx)
	if err != nil {
		return syncIssueResult{}, err
	}
	var workspaceID, repoID, runPrincipal, baseline, mode, started, sourceDate, clockReceived, cutoff, status, owner, name string
	var baselineSeq int64
	var oldRun, oldWatermark, oldSnapshot, since sql.NullString
	var oldSequence sql.NullInt64
	var resultSnapshot, finished, errorCode sql.NullString
	var resultSequence, resultReused sql.NullInt64
	var digest []byte
	var overlap int64
	columns := []string{syncText("r.workspace_id", 32), syncText("r.repository_id", 19), syncText("r.principal_id", 19), "CASE WHEN typeof(r.config_digest)='blob' AND length(r.config_digest)=32 THEN r.config_digest END", syncInteger("r.baseline_sequence"), syncText("r.baseline_snapshot_id", 32), syncOptionalText("r.previous_checkpoint_run_id", 32), syncOptionalText("r.previous_watermark", 64), syncOptionalInteger("r.previous_checkpoint_sequence"), syncOptionalText("r.previous_checkpoint_snapshot_id", 32), syncText("r.mode", 16), syncText("r.started_at", 64), syncText("r.source_date", 64), syncText("r.clock_received_at", 64), syncText("r.cutoff", 64), syncInteger("r.overlap_ns"), syncOptionalText("r.since_at", 64), syncText("r.status", 16), syncText("p.owner", 39), syncText("p.name", 100), syncOptionalText("r.completed_at", 64), syncOptionalText("r.error_code", 64), syncOptionalText("r.result_snapshot_id", 32), syncOptionalInteger("r.result_observation_sequence"), syncOptionalInteger("r.result_reused")}
	err = tx.QueryRowContext(ctx, `SELECT `+strings.Join(columns, ",")+` FROM issue_sync_runs r JOIN issue_repositories p ON p.id=r.repository_id WHERE r.id=?`, plan.RunID).Scan(&workspaceID, &repoID, &runPrincipal, &digest, &baselineSeq, &baseline, &oldRun, &oldWatermark, &oldSequence, &oldSnapshot, &mode, &started, &sourceDate, &clockReceived, &cutoff, &overlap, &since, &status, &owner, &name, &finished, &errorCode, &resultSnapshot, &resultSequence, &resultReused)
	if errors.Is(err, sql.ErrNoRows) {
		return syncIssueResult{}, failure("SYNC_NOT_FOUND")
	}
	if err != nil {
		return syncIssueResult{}, sqliteError(err)
	}
	start, valid := parseSyncStamp(started)
	currentDigest, err := issueSyncConfigDigest(s)
	if err != nil {
		return syncIssueResult{}, err
	}
	if !valid || completed.Before(start) || workspaceID != s.id || workspaceID != plan.workspaceID || runPrincipal != principal || principal != plan.principal || repoID != plan.RepositoryID || !validIssueID(repoID) || baseline != plan.baseline || baselineSeq != plan.baselineSequence || !syncID(baseline) || baselineSeq <= 0 || mode != plan.Mode || started != plan.started || sourceDate != plan.sourceDate || clockReceived != plan.clockReceived || cutoff != plan.cutoff || overlap != int64(plan.overlap) || since.Valid != (plan.Since != "") || since.String != plan.Since || !bytes.Equal(digest, plan.configDigest[:]) || currentDigest != plan.configDigest || !strings.EqualFold(owner, plan.owner) || !strings.EqualFold(name, plan.repository) || !s.allowed(issues.Repository{Owner: owner, Name: name}) {
		return syncIssueResult{}, failure("SOURCE_INCONSISTENT")
	}
	if oldRun.Valid != oldWatermark.Valid || oldRun.Valid != oldSequence.Valid || oldRun.Valid != oldSnapshot.Valid || oldRun.Valid != plan.checkpoint.exists || oldRun.Valid && (oldRun.String != plan.checkpoint.run || oldWatermark.String != plan.checkpoint.watermark || oldSequence.Int64 != plan.checkpoint.sequence || oldSnapshot.String != plan.checkpoint.snapshot) {
		return syncIssueResult{}, failure("SOURCE_INCONSISTENT")
	}
	if status == "success" {
		finishedAt, validFinished := parseSyncStamp(finished.String)
		if errorCode.Valid || !finished.Valid || !validFinished || finishedAt.Before(start) || !resultSnapshot.Valid || !syncID(resultSnapshot.String) || !resultSequence.Valid || resultSequence.Int64 <= baselineSeq || !resultReused.Valid || resultReused.Int64 < 0 || resultReused.Int64 > 1 || mode == "full" && evidence.Full == nil || mode == "incremental" && evidence.Delta == nil {
			return syncIssueResult{}, failure("DATABASE_ERROR")
		}
		var observedSnapshot, observedRepo string
		if err = tx.QueryRowContext(ctx, `SELECT `+syncText("o.snapshot_id", 32)+`,`+syncText("s.repository_id", 19)+` FROM issue_observations o JOIN issue_snapshots s ON s.id=o.snapshot_id WHERE o.sequence=?`, resultSequence.Int64).Scan(&observedSnapshot, &observedRepo); err != nil || observedSnapshot != resultSnapshot.String || observedRepo != repoID {
			return syncIssueResult{}, failure("DATABASE_ERROR")
		}
		return syncIssueResult{SnapshotID: resultSnapshot.String, Reused: resultReused.Int64 == 1, Status: "already_completed"}, nil
	}
	if status != "running" || finished.Valid || errorCode.Valid || resultSnapshot.Valid || resultSequence.Valid || resultReused.Valid {
		return syncIssueResult{}, failure("SOURCE_INCONSISTENT")
	}
	selected, err := selectedSyncRepository(ctx, tx, owner, name)
	if err != nil {
		return syncIssueResult{}, err
	}
	if selected != repoID {
		return syncIssueResult{}, failure("SOURCE_INCONSISTENT")
	}
	currentSeq, currentSnapshot, err := latestIssueObservation(ctx, tx, repoID)
	if err != nil {
		return syncIssueResult{}, err
	}
	if currentSeq != baselineSeq || currentSnapshot != baseline {
		return syncIssueResult{}, failure("SYNC_CONFLICT")
	}
	cp, err := readSyncCheckpoint(ctx, tx, s.id, repoID, principal)
	if err != nil {
		return syncIssueResult{}, err
	}
	if cp != plan.checkpoint || cp.exists != oldRun.Valid || cp.exists && (cp.run != oldRun.String || cp.watermark != oldWatermark.String || cp.sequence != oldSequence.Int64 || cp.snapshot != oldSnapshot.String) {
		return syncIssueResult{}, failure("SYNC_CONFLICT")
	}
	prior, err := readIssueSnapshotTx(ctx, tx, baseline)
	if err != nil {
		return syncIssueResult{}, err
	}
	var result issues.Snapshot
	switch mode {
	case "full":
		if evidence.Full == nil || since.Valid {
			return syncIssueResult{}, failure("SOURCE_INCONSISTENT")
		}
		result, err = validateFullIssueObservation(prior, *evidence.Full, s.bodyAllowed)
		if err != nil {
			return syncIssueResult{}, err
		}
	case "incremental":
		if evidence.Delta == nil || !since.Valid || !cp.exists || cp.sequence != baselineSeq || cp.snapshot != baseline || evidence.Delta.Since != since.String {
			return syncIssueResult{}, failure("SOURCE_INCONSISTENT")
		}
		result, err = mergeIssueDelta(prior, *evidence.Delta, s.bodyAllowed)
		if err != nil {
			return syncIssueResult{}, err
		}
	default:
		return syncIssueResult{}, failure("DATABASE_ERROR")
	}
	if result.Repository.ID != repoID || !strings.EqualFold(result.Repository.Owner, owner) || !strings.EqualFold(result.Repository.Name, name) {
		return syncIssueResult{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	prepared, err := prepareIssueSnapshot(result)
	if err != nil {
		return syncIssueResult{}, err
	}
	saved, err := s.saveIssueSnapshotTx(ctx, tx, prepared, completed)
	if err != nil {
		return syncIssueResult{}, err
	}
	if saved.Reused {
		stored, readErr := readIssueSnapshotTx(ctx, tx, saved.SnapshotID)
		if readErr != nil {
			return syncIssueResult{}, readErr
		}
		_, encoded, readErr := canonicalIssues(stored)
		if readErr != nil || !bytes.Equal(encoded, prepared.encoded) {
			return syncIssueResult{}, failure("DATABASE_ERROR")
		}
	}
	seq, snapshotID, err := latestIssueObservation(ctx, tx, repoID)
	if err != nil {
		return syncIssueResult{}, err
	}
	if seq <= baselineSeq || snapshotID != saved.SnapshotID {
		return syncIssueResult{}, failure("DATABASE_ERROR")
	}
	if err = recordIssueSyncHistory(ctx, tx, plan.RunID, baseline, saved.SnapshotID, prior, result, completed); err != nil {
		return syncIssueResult{}, err
	}
	coverage := "baseline_comparison"
	if cp.exists && cp.sequence != baselineSeq {
		coverage = "intervening_observations"
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO issue_sync_history_coverage(run_id,baseline_sequence,previous_checkpoint_sequence,status) VALUES(?,?,?,?)`, plan.RunID, baselineSeq, nullableSyncSequence(cp), coverage); err != nil {
		return syncIssueResult{}, sqliteError(err)
	}
	update, err := tx.ExecContext(ctx, `UPDATE issue_sync_runs SET status='success',completed_at=?,result_snapshot_id=?,result_observation_sequence=?,result_reused=? WHERE id=? AND status='running'`, syncStamp(completed), saved.SnapshotID, seq, saved.Reused, plan.RunID)
	if err != nil {
		return syncIssueResult{}, sqliteError(err)
	}
	if count, e := update.RowsAffected(); e != nil || count != 1 {
		return syncIssueResult{}, failure("SYNC_CONFLICT")
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO issue_sync_checkpoints(workspace_id,repository_id,watermark,run_id,observation_sequence,snapshot_id) VALUES(?,?,?,?,?,?) ON CONFLICT(workspace_id,repository_id) DO UPDATE SET watermark=excluded.watermark,run_id=excluded.run_id,observation_sequence=excluded.observation_sequence,snapshot_id=excluded.snapshot_id`, s.id, repoID, cutoff, plan.RunID, seq, saved.SnapshotID)
	if err != nil {
		return syncIssueResult{}, sqliteError(err)
	}
	if err = tx.Commit(); err != nil {
		return syncIssueResult{}, sqliteError(err)
	}
	return syncIssueResult{SnapshotID: saved.SnapshotID, Reused: saved.Reused, Status: "committed"}, nil
}

// finishIssueSync records a known failed or cancelled run without touching its
// checkpoint. The caller must keep the original in-memory plan and use a live,
// bounded context even when its collection context has been cancelled. Orphaned
// runs require a future recovery protocol that excludes concurrently live runs.
func finishIssueSync(ctx context.Context, opts Options, plan syncIssuePlan, status, code string, finishedAt time.Time) error {
	finished, ok := syncTime(finishedAt)
	started, startOK := parseSyncStamp(plan.started)
	if !syncID(plan.RunID) || !ok || !startOK || finished.Before(started) || !(status == "cancelled" && code == "CANCELED" || status == "failed" && (code == "SOURCE_FAILED" || code == "RECONCILIATION_REQUIRED")) {
		return failure("SOURCE_INVALID")
	}
	writeOpts := opts
	// Termination is allowed when repository naming becomes ambiguous; the
	// original plan and source binding are checked inside the transaction.
	writeOpts.expectedRepositoryID = ""
	s, tx, err := openVerifiedIssueSyncWrite(ctx, writeOpts)
	if err != nil {
		return err
	}
	defer s.close()
	defer tx.Rollback()
	principal, err := sourcePrincipalTx(ctx, s, tx)
	if err != nil {
		return err
	}
	// Termination cannot publish or change data. The original plan and stored
	// source binding authorize closing this run even if collection settings or
	// repository-name uniqueness changed after it began.
	if s.id != plan.workspaceID || principal != plan.principal || !strings.EqualFold(s.scope.Owner, plan.owner) {
		return failure("SOURCE_INCONSISTENT")
	}
	result, err := tx.ExecContext(ctx, `UPDATE issue_sync_runs SET status=?,error_code=?,completed_at=? WHERE id=? AND workspace_id=? AND repository_id=? AND principal_id=? AND config_digest=? AND baseline_sequence=? AND baseline_snapshot_id=? AND previous_checkpoint_run_id IS ? AND previous_watermark IS ? AND previous_checkpoint_sequence IS ? AND previous_checkpoint_snapshot_id IS ? AND mode=? AND started_at=? AND source_date=? AND clock_received_at=? AND cutoff=? AND overlap_ns=? AND since_at IS ? AND status='running' AND error_code IS NULL AND completed_at IS NULL AND result_snapshot_id IS NULL AND result_observation_sequence IS NULL AND result_reused IS NULL`, status, code, syncStamp(finished), plan.RunID, plan.workspaceID, plan.RepositoryID, plan.principal, plan.configDigest[:], plan.baselineSequence, plan.baseline, nullableSyncString(plan.checkpoint.run), nullableSyncString(plan.checkpoint.watermark), nullableSyncSequence(plan.checkpoint), nullableSyncString(plan.checkpoint.snapshot), plan.Mode, plan.started, plan.sourceDate, plan.clockReceived, plan.cutoff, int64(plan.overlap), nullableSyncString(plan.Since))
	if err != nil {
		return sqliteError(err)
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return failure("SYNC_CONFLICT")
	}
	if err = tx.Commit(); err != nil {
		return sqliteError(err)
	}
	return nil
}
