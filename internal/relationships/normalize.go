// Package relationships normalizes observed issue hierarchy and dependency edges.
package relationships

import (
	"errors"
	"sort"
	"strconv"
	"time"
)

// Kind describes an edge as reported from the source issue's perspective.
type Kind string

const (
	Parent    Kind = "parent"
	Child     Kind = "child"
	BlockedBy Kind = "blocked_by"
	Blocking  Kind = "blocking"
)

// Reference is the stable identity of an issue and its repository.
type Reference struct {
	RepositoryID string `json:"repository_id"`
	IssueID      string `json:"issue_id"`
}

// Observation holds only identities: it never causes an external repository fetch.
type Observation struct {
	Source Reference
	Target Reference
	Kind   Kind
}

// Edge uses the canonical directions parent -> child and blocker -> blocked.
type Edge struct {
	Source Reference `json:"source"`
	Target Reference `json:"target"`
	Kind   string    `json:"kind"`
}

// Snapshot records when and how the supplied observations were obtained.
type Snapshot struct {
	Source     string `json:"source"`
	ObservedAt string `json:"observed_at"`
	Edges      []Edge `json:"edges"`
}

var ErrInvalid = errors.New("RELATIONSHIP_INVALID")

func validID(s string) bool {
	if s == "" || len(s) > 19 || s[0] == '0' {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	_, err := strconv.ParseUint(s, 10, 63)
	return err == nil
}

func validRef(r Reference) bool { return validID(r.RepositoryID) && validID(r.IssueID) }

// Normalize validates and deduplicates observations and produces stable ordering.
// A snapshot represents one observation instant, including when no edges exist.
func Normalize(source string, observedAt time.Time, observations []Observation) (Snapshot, error) {
	utc := observedAt.UTC()
	if source != "github" || observedAt.IsZero() || utc.Year() < 1 || utc.Year() > 9999 || len(observations) > 1000000 {
		return Snapshot{}, ErrInvalid
	}
	seen := make(map[Edge]struct{}, len(observations))
	repositories := make(map[string]string)
	for _, o := range observations {
		if !validRef(o.Source) || !validRef(o.Target) || o.Source.IssueID == o.Target.IssueID {
			return Snapshot{}, ErrInvalid
		}
		for _, ref := range []Reference{o.Source, o.Target} {
			if prior, ok := repositories[ref.IssueID]; ok && prior != ref.RepositoryID {
				return Snapshot{}, ErrInvalid
			}
			repositories[ref.IssueID] = ref.RepositoryID
		}
		e := Edge{Source: o.Source, Target: o.Target}
		switch o.Kind {
		case Parent:
			e.Source, e.Target, e.Kind = o.Target, o.Source, "parent_child"
		case Child:
			e.Kind = "parent_child"
		case BlockedBy:
			e.Source, e.Target, e.Kind = o.Target, o.Source, "blocks"
		case Blocking:
			e.Kind = "blocks"
		default:
			return Snapshot{}, ErrInvalid
		}
		seen[e] = struct{}{}
	}
	edges := make([]Edge, 0, len(seen))
	for e := range seen {
		edges = append(edges, e)
	}
	sort.Slice(edges, func(i, j int) bool {
		a, b := edges[i], edges[j]
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Source.RepositoryID != b.Source.RepositoryID {
			return a.Source.RepositoryID < b.Source.RepositoryID
		}
		if a.Source.IssueID != b.Source.IssueID {
			return a.Source.IssueID < b.Source.IssueID
		}
		if a.Target.RepositoryID != b.Target.RepositoryID {
			return a.Target.RepositoryID < b.Target.RepositoryID
		}
		return a.Target.IssueID < b.Target.IssueID
	})
	return Snapshot{Source: source, ObservedAt: utc.Format(time.RFC3339Nano), Edges: edges}, nil
}
