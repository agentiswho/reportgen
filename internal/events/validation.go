package events

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/agentiswho/reportgen/internal/github"
)

// Normalize validates and detaches a collector result before persistence. The
// scope must come from the trusted workspace, not from the source response.
func Normalize(input Snapshot, scope Scope) (Snapshot, error) {
	return NormalizeContext(context.Background(), input, scope)
}

// NormalizeContext checks cancellation between events and around encoding and
// sorting. Individual JSON operations and sorting cannot be interrupted.
func NormalizeContext(ctx context.Context, input Snapshot, scope Scope) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	client, err := github.New(github.Config{Host: scope.Host, Owner: scope.Owner, Include: []string{scope.Repository}})
	if err != nil || !client.AllowsRepository(scope.Owner, scope.Repository) || !numeric(scope.RepositoryID) || !numeric(scope.IssueID) || scope.IssueNumber < 1 || int64(scope.IssueNumber) > 2147483647 {
		return Snapshot{}, fail("SCOPE_INVALID")
	}
	if input.RepositoryID != scope.RepositoryID || input.IssueID != scope.IssueID || input.IssueNumber != scope.IssueNumber {
		return Snapshot{}, fail("SOURCE_SCOPE_MISMATCH")
	}
	if input.Coverage != "selected_types_only" || input.Events == nil || len(input.Events) > 100000 {
		return Snapshot{}, fail("SOURCE_INVALID")
	}
	if scope.Since == nil && input.Since != nil || scope.Since != nil && input.Since == nil {
		return Snapshot{}, fail("SOURCE_INCONSISTENT")
	}
	if scope.Since != nil {
		if scope.Since.IsZero() || scope.Since.UTC().Year() < 1 || scope.Since.UTC().Year() > 9999 {
			return Snapshot{}, fail("SCOPE_INVALID")
		}
		if *input.Since != scope.Since.UTC().Format(time.RFC3339Nano) {
			return Snapshot{}, fail("SOURCE_INCONSISTENT")
		}
	}
	seen := map[string]bool{}
	total := 0
	for _, event := range input.Events {
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		canonical, ok := timestamp(event.OccurredAt)
		observed, observedOK := timestamp(event.ObservedAt)
		exact := event.Origin == "github_timeline" && event.Precision == "exact" && ok && canonical == event.OccurredAt && event.ObservedAt == ""
		observedOnly := event.Origin == "snapshot_diff" && event.Precision == "observed_only" && event.OccurredAt == "" && observedOK && observed == event.ObservedAt
		if !opaque(event.ID) || seen[event.ID] || !exact && !observedOnly {
			return Snapshot{}, fail("SOURCE_INVALID")
		}
		seen[event.ID] = true
		switch event.Type {
		case "closed", "reopened":
			if event.SubjectStatus != "not_applicable" || event.Subject != nil {
				return Snapshot{}, fail("SOURCE_INCONSISTENT")
			}
		case "assigned", "unassigned":
			switch event.SubjectStatus {
			case "unavailable", "unsupported":
				if event.Subject != nil {
					return Snapshot{}, fail("SOURCE_INCONSISTENT")
				}
			case "available":
				p := event.Subject
				if p == nil || p.Type != "user" && p.Type != "bot" && p.Type != "mannequin" && p.Type != "organization" || !opaque(p.ID) || !textOK(p.Name, 256, false) || p.Color != "" {
					return Snapshot{}, fail("SOURCE_INVALID")
				}
			default:
				return Snapshot{}, fail("SOURCE_INVALID")
			}
		case "labeled", "unlabeled":
			p := event.Subject
			if event.SubjectStatus != "available" || p == nil || p.Type != "label" || !opaque(p.ID) || !textOK(p.Name, 512, false) || !textOK(p.Color, 32, true) {
				return Snapshot{}, fail("SOURCE_INVALID")
			}
		case "milestoned", "demilestoned":
			p := event.Subject
			if event.SubjectStatus != "name_only" || p == nil || p.Type != "milestone" || p.ID != "" || p.Color != "" || !textOK(p.Name, 1024, false) {
				return Snapshot{}, fail("SOURCE_INVALID")
			}
		default:
			return Snapshot{}, fail("SOURCE_UNSUPPORTED")
		}
		total += len(event.ID) + len(event.Type) + len(event.OccurredAt) + len(event.Origin) + len(event.Precision) + len(event.SubjectStatus) + 256
		if event.Subject != nil {
			total += len(event.Subject.Type) + len(event.Subject.ID) + len(event.Subject.Name) + len(event.Subject.Color)
		}
		if total > 64<<20 {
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
	err = json.Unmarshal(data, &out)
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if err != nil {
		return Snapshot{}, fail("SOURCE_INVALID")
	}
	sort.Slice(out.Events, func(i, j int) bool {
		at, bt := out.Events[i].OccurredAt, out.Events[j].OccurredAt
		if at == "" {
			at = out.Events[i].ObservedAt
		}
		if bt == "" {
			bt = out.Events[j].ObservedAt
		}
		a, _ := time.Parse(time.RFC3339Nano, at)
		b, _ := time.Parse(time.RFC3339Nano, bt)
		if a.Equal(b) {
			return strings.Compare(out.Events[i].ID, out.Events[j].ID) < 0
		}
		return a.Before(b)
	})
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	return out, nil
}
