//go:build linux

package workspace

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/agentiswho/reportgen/internal/projects"
)

// SaveProjectSchema stores a normalized, immutable schema observation for an
// explicitly configured project. The caller must collect it through the trusted
// GitHub adapter with the same verified source principal.
func SaveProjectSchema(ctx context.Context, opts Options, selected projects.Scope, source projects.Snapshot, observedAt time.Time) (ProjectCollectionInfo, error) {
	return saveProjectSchema(ctx, opts, selected, source, observedAt, nil)
}

// SaveProjectSchemaWithMappings binds the effective selectors used for this
// observation to the schema without changing the source snapshot identity.
func SaveProjectSchemaWithMappings(ctx context.Context, opts Options, settings ProjectSettings, source projects.Snapshot, observedAt time.Time) (ProjectCollectionInfo, error) {
	return saveProjectSchema(ctx, opts, settings.Scope, source, observedAt, &settings)
}

func saveProjectSchema(ctx context.Context, opts Options, selected projects.Scope, source projects.Snapshot, observedAt time.Time, settings *ProjectSettings) (ProjectCollectionInfo, error) {
	if observedAt.IsZero() {
		return ProjectCollectionInfo{}, failure("SOURCE_INVALID")
	}
	s, err := openIssueStore(ctx, opts, true)
	if err != nil {
		return ProjectCollectionInfo{}, err
	}
	defer s.close()
	var selectors, mappings []byte
	if settings != nil {
		if settings.WorkspaceID != s.id || settings.selectors == "" {
			return ProjectCollectionInfo{}, failure("WORKSPACE_CONFIG_CONFLICT")
		}
		selectors, err = json.Marshal(projects.Selectors(s.mappingConfig, selected.Owner, selected.Number))
		if err != nil || string(selectors) != settings.selectors {
			return ProjectCollectionInfo{}, failure("WORKSPACE_CONFIG_CONFLICT")
		}
	}
	allowed := strings.EqualFold(selected.Host, s.scope.Host)
	found := false
	for _, p := range s.scope.Projects {
		if strings.EqualFold(selected.Owner, p.Owner) && selected.OwnerType == p.OwnerType && strconv.Itoa(selected.Number) == p.Number {
			found = true
			break
		}
	}
	if !allowed || !found {
		return ProjectCollectionInfo{}, failure("WORKSPACE_SCOPE_MISMATCH")
	}
	canonical, err := projects.Normalize(source, selected)
	if err != nil {
		return ProjectCollectionInfo{}, failure("SOURCE_INVALID")
	}
	if settings != nil {
		mappings, err = json.Marshal(projects.ResolveMappings(s.mappingConfig, canonical))
		if err != nil {
			return ProjectCollectionInfo{}, failure("SOURCE_INVALID")
		}
	}
	encoded, err := json.Marshal(canonical)
	if err != nil {
		return ProjectCollectionInfo{}, failure("SOURCE_INVALID")
	}
	tx, err := s.db.db.BeginTx(ctx, nil)
	if err != nil {
		return ProjectCollectionInfo{}, sqliteError(err)
	}
	defer tx.Rollback()
	if err = s.checkScope(ctx, tx); err != nil {
		return ProjectCollectionInfo{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE source_scope SET principal_id=? WHERE workspace_id=? AND principal_id IS NULL`, *s.observed, s.id); err != nil {
		return ProjectCollectionInfo{}, sqliteError(err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO project_entities(id,workspace_id,owner,owner_type,number) VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING`, canonical.ID, s.id, canonical.Owner, canonical.OwnerType, canonical.Number); err != nil {
		return ProjectCollectionInfo{}, sqliteError(err)
	}
	var id, workspaceID, owner, ownerType string
	var number int
	if err = tx.QueryRowContext(ctx, `SELECT id,workspace_id,owner,owner_type,number FROM project_entities WHERE id=?`, canonical.ID).Scan(&id, &workspaceID, &owner, &ownerType, &number); errors.Is(err, sql.ErrNoRows) {
		return ProjectCollectionInfo{}, failure("SOURCE_INCONSISTENT")
	} else if err != nil {
		return ProjectCollectionInfo{}, sqliteError(err)
	}
	if workspaceID != s.id || owner != canonical.Owner || ownerType != canonical.OwnerType || number != canonical.Number {
		return ProjectCollectionInfo{}, failure("SOURCE_INCONSISTENT")
	}
	digest := sha256.Sum256(encoded)
	var snapshot string
	err = tx.QueryRowContext(ctx, `SELECT id FROM project_snapshots WHERE project_id=? AND content_digest=?`, canonical.ID, digest[:]).Scan(&snapshot)
	reused := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return ProjectCollectionInfo{}, sqliteError(err)
	}
	stamp := observedAt.UTC().Format(time.RFC3339Nano)
	if !reused {
		snapshot, err = randomID()
		if err != nil {
			return ProjectCollectionInfo{}, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO project_snapshots(id,project_id,content_digest,content_json,created_at) VALUES(?,?,?,?,?)`, snapshot, canonical.ID, digest[:], encoded, stamp); err != nil {
			return ProjectCollectionInfo{}, sqliteError(err)
		}
	}
	observation, err := tx.ExecContext(ctx, `INSERT INTO project_observations(snapshot_id,observed_at) VALUES(?,?)`, snapshot, stamp)
	if err != nil {
		return ProjectCollectionInfo{}, sqliteError(err)
	}
	if settings != nil {
		sequence, err := observation.LastInsertId()
		if err != nil {
			return ProjectCollectionInfo{}, sqliteError(err)
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO project_observation_mappings(observation_sequence,selectors_json,mappings_json) VALUES(?,?,?)`, sequence, selectors, mappings); err != nil {
			return ProjectCollectionInfo{}, sqliteError(err)
		}
	}
	if err = tx.Commit(); err != nil {
		return ProjectCollectionInfo{}, sqliteError(err)
	}
	consistency := canonical.ObservationConsistency
	if consistency == "" {
		consistency = "unknown"
	}
	return ProjectCollectionInfo{SnapshotID: snapshot, Reused: reused, Status: canonical.Status, ObservationConsistency: consistency}, nil
}

// ProjectCollectionSettings checks the configured source before a GitHub call.
func ProjectCollectionSettings(ctx context.Context, opts Options, owner, ownerType string, number int) (ProjectSettings, error) {
	s, err := openIssueStore(ctx, opts, false)
	if err != nil {
		return ProjectSettings{}, err
	}
	defer s.close()
	if err = s.checkScope(ctx, s.db.db); err != nil {
		return ProjectSettings{}, err
	}
	for _, p := range s.scope.Projects {
		if strings.EqualFold(owner, p.Owner) && ownerType == p.OwnerType && strconv.Itoa(number) == p.Number {
			selectors, err := json.Marshal(projects.Selectors(s.mappingConfig, p.Owner, number))
			if err != nil {
				return ProjectSettings{}, failure("WORKSPACE_CONFIG_CONFLICT")
			}
			return ProjectSettings{WorkspaceID: s.id, Scope: projects.Scope{Host: s.scope.Host, Owner: p.Owner, OwnerType: p.OwnerType, Number: number}, selectors: string(selectors)}, nil
		}
	}
	return ProjectSettings{}, failure("WORKSPACE_SCOPE_MISMATCH")
}
