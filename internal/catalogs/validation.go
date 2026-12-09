package catalogs

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/agentiswho/reportgen/internal/github"
)

func nodeID(id string) bool {
	return strings.HasPrefix(id, "node:") && opaque(strings.TrimPrefix(id, "node:"))
}

// Normalize validates and detaches one source catalog before persistence.
// A pages-complete observation is non-atomic and cannot prove a deletion.
func Normalize(input Snapshot, scope Scope) (Snapshot, error) {
	return NormalizeContext(context.Background(), input, scope)
}

// NormalizeContext checks cancellation between records and around encoding,
// decoding and sorting. Those individual operations cannot be interrupted.
func NormalizeContext(ctx context.Context, input Snapshot, scope Scope) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	client, err := github.New(github.Config{Host: scope.Host, Owner: scope.Owner, Include: []string{scope.Repository}})
	if err != nil || !client.AllowsRepository(scope.Owner, scope.Repository) || !numeric(scope.RepositoryID) {
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	if input.Repository.ID != scope.RepositoryID || !strings.EqualFold(input.Repository.Owner, scope.Owner) || !strings.EqualFold(input.Repository.Name, scope.Repository) {
		return Snapshot{}, fail("SOURCE_SCOPE_MISMATCH")
	}
	if input.Status != "pages_complete" || input.Consistency != "non_atomic" {
		return Snapshot{}, fail("SOURCE_INCONSISTENT")
	}
	switch input.Kind {
	case github.CatalogLabels:
		if input.Labels == nil || input.IssueTypes != nil || input.Milestones != nil {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
	case github.CatalogIssueTypes:
		if input.IssueTypes == nil || input.Labels != nil || input.Milestones != nil {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
	case github.CatalogMilestones:
		if input.Milestones == nil || input.Labels != nil || input.IssueTypes != nil {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
	default:
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	if len(input.Labels)+len(input.IssueTypes)+len(input.Milestones) > 100000 {
		return Snapshot{}, fail("SOURCE_LIMIT")
	}
	seen := map[string]bool{}
	names := map[string]bool{}
	numbers := map[int]bool{}
	// Start with the exact envelope (including nil versus empty slices), then
	// count each independently encoded item and separator before ever encoding
	// the full catalog. Each item has already-bounded fields.
	empty := input
	if empty.Labels != nil {
		empty.Labels = []Label{}
	}
	if empty.IssueTypes != nil {
		empty.IssueTypes = []IssueType{}
	}
	if empty.Milestones != nil {
		empty.Milestones = []Milestone{}
	}
	envelope, err := json.Marshal(empty)
	if err != nil || len(envelope) > 64<<20 {
		return Snapshot{}, fail("SOURCE_LIMIT")
	}
	size, items := len(envelope), 0
	account := func(item any) bool {
		encoded, err := json.Marshal(item)
		if err != nil {
			return false
		}
		separator := 0
		if items != 0 {
			separator = 1
		}
		if size > 64<<20-separator || len(encoded) > (64<<20)-size-separator {
			return false
		}
		size += len(encoded) + separator
		items++
		return true
	}
	for _, v := range input.Labels {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		if !nodeID(v.ID) || seen[v.ID] || !textOK(v.Name, 512, false) || names[strings.ToLower(v.Name)] || !textOK(v.Color, 32, true) || !optionalText(v.Description, 4096) {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		seen[v.ID] = true
		names[strings.ToLower(v.Name)] = true
		created, ok := optionalTime(v.CreatedAt)
		if !ok {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		updated, ok := optionalTime(v.UpdatedAt)
		if !ok {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		if created != nil && updated != nil {
			a, _ := time.Parse(time.RFC3339Nano, *created)
			b, _ := time.Parse(time.RFC3339Nano, *updated)
			if b.Before(a) {
				return Snapshot{}, fail("SOURCE_INCONSISTENT")
			}
		}
		valid := account(v)
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		if !valid {
			return Snapshot{}, fail("SOURCE_LIMIT")
		}
	}
	for _, v := range input.IssueTypes {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		if !nodeID(v.ID) || seen[v.ID] || !textOK(v.Name, 512, false) || !textOK(v.Color, 64, false) || !optionalText(v.Description, 4096) {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		seen[v.ID] = true
		valid := account(v)
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		if !valid {
			return Snapshot{}, fail("SOURCE_LIMIT")
		}
	}
	for _, v := range input.Milestones {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		if !nodeID(v.ID) || seen[v.ID] || v.Number < 1 || int64(v.Number) > 2147483647 || numbers[v.Number] || !textOK(v.Title, 1024, false) || !optionalText(v.Description, 1<<20) || v.State != "open" && v.State != "closed" || v.OpenIssues < 0 || int64(v.OpenIssues) > 2147483647 || v.ClosedIssues < 0 || int64(v.ClosedIssues) > 2147483647 {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		seen[v.ID] = true
		numbers[v.Number] = true
		a, ok := normalizedTime(v.CreatedAt)
		if !ok {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		b, ok := normalizedTime(v.UpdatedAt)
		if !ok {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		ta, _ := time.Parse(time.RFC3339Nano, a)
		tb, _ := time.Parse(time.RFC3339Nano, b)
		if tb.Before(ta) {
			return Snapshot{}, fail("SOURCE_INCONSISTENT")
		}
		if _, ok = optionalTime(v.ClosedAt); !ok {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		if _, ok = optionalTime(v.DueOn); !ok {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		valid := account(v)
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		if !valid {
			return Snapshot{}, fail("SOURCE_LIMIT")
		}
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	data, err := json.Marshal(input)
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if err != nil || len(data) > 64<<20 {
		return Snapshot{}, fail("SOURCE_LIMIT")
	}
	var out Snapshot
	unmarshalErr := json.Unmarshal(data, &out)
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if unmarshalErr != nil {
		return Snapshot{}, fail("SOURCE_INVALID")
	}
	out.Repository.Owner = strings.ToLower(out.Repository.Owner)
	out.Repository.Name = strings.ToLower(out.Repository.Name)
	for i := range out.Labels {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		out.Labels[i].CreatedAt, _ = optionalTime(out.Labels[i].CreatedAt)
		out.Labels[i].UpdatedAt, _ = optionalTime(out.Labels[i].UpdatedAt)
	}
	for i := range out.Milestones {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		m := &out.Milestones[i]
		m.CreatedAt, _ = normalizedTime(m.CreatedAt)
		m.UpdatedAt, _ = normalizedTime(m.UpdatedAt)
		m.ClosedAt, _ = optionalTime(m.ClosedAt)
		m.DueOn, _ = optionalTime(m.DueOn)
	}
	sort.Slice(out.Labels, func(i, j int) bool { return out.Labels[i].ID < out.Labels[j].ID })
	sort.Slice(out.IssueTypes, func(i, j int) bool { return out.IssueTypes[i].ID < out.IssueTypes[j].ID })
	sort.Slice(out.Milestones, func(i, j int) bool { return out.Milestones[i].ID < out.Milestones[j].ID })
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	canonical, err := json.Marshal(out)
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if err != nil || len(canonical) > 64<<20 {
		return Snapshot{}, fail("SOURCE_LIMIT")
	}
	return out, nil
}
