package relationships

import (
	"sort"
	"time"
)

// Coverage describes one source issue and relation direction. Complete is true
// only when all pages were observed; capability and completeness are distinct.
type Coverage struct {
	Source     Reference `json:"source"`
	Kind       Kind      `json:"kind"`
	Capability string    `json:"capability"`
	Complete   bool      `json:"complete"`
}

// CoveredSnapshot combines canonical edges with the evidence needed to tell
// an empty complete result from a missing or partially observed result.
type CoveredSnapshot struct {
	Snapshot
	Coverage     []Coverage    `json:"coverage"`
	Observations []Observation `json:"observations"`
}

type coverageKey struct {
	Source Reference
	Kind   Kind
}

// NormalizeCovered validates per-source evidence and binds it to the supplied
// observations. Incomplete pages may contain valid partial edges.
func NormalizeCovered(source string, observedAt time.Time, observations []Observation, evidence []Coverage) (CoveredSnapshot, error) {
	if len(evidence) > 4*maxObservations {
		return CoveredSnapshot{}, ErrInvalid
	}
	snapshot, err := Normalize(source, observedAt, observations)
	if err != nil {
		return CoveredSnapshot{}, err
	}
	indexed := make(map[coverageKey]Coverage, len(evidence))
	repositories := make(map[string]string)
	for _, o := range observations {
		repositories[o.Source.IssueID] = o.Source.RepositoryID
		repositories[o.Target.IssueID] = o.Target.RepositoryID
	}
	for _, c := range evidence {
		if !validRef(c.Source) || !validKind(c.Kind) || !validCapability(c.Capability) || c.Complete && c.Capability != "supported" {
			return CoveredSnapshot{}, ErrInvalid
		}
		if prior, ok := repositories[c.Source.IssueID]; ok && prior != c.Source.RepositoryID {
			return CoveredSnapshot{}, ErrInvalid
		}
		repositories[c.Source.IssueID] = c.Source.RepositoryID
		key := coverageKey{c.Source, c.Kind}
		if _, exists := indexed[key]; exists {
			return CoveredSnapshot{}, ErrInvalid
		}
		indexed[key] = c
	}
	seenObservations := make(map[Observation]struct{}, len(observations))
	for _, o := range observations {
		c, ok := indexed[coverageKey{o.Source, o.Kind}]
		if !ok || c.Capability != "supported" && c.Capability != "permission_denied" {
			return CoveredSnapshot{}, ErrInvalid
		}
		seenObservations[o] = struct{}{}
	}
	for _, o := range observations {
		reverse := Observation{Source: o.Target, Target: o.Source, Kind: reverseKind(o.Kind)}
		if inverse, ok := indexed[coverageKey{reverse.Source, reverse.Kind}]; ok && inverse.Complete {
			if _, present := seenObservations[reverse]; !present {
				return CoveredSnapshot{}, ErrInvalid
			}
		}
	}
	coverage := append([]Coverage{}, evidence...)
	sort.Slice(coverage, func(i, j int) bool {
		a, b := coverage[i], coverage[j]
		if a.Source.RepositoryID != b.Source.RepositoryID {
			return a.Source.RepositoryID < b.Source.RepositoryID
		}
		if a.Source.IssueID != b.Source.IssueID {
			return a.Source.IssueID < b.Source.IssueID
		}
		return a.Kind < b.Kind
	})
	provenance := make([]Observation, 0, len(seenObservations))
	for observation := range seenObservations {
		provenance = append(provenance, observation)
	}
	sort.Slice(provenance, func(i, j int) bool {
		a, b := provenance[i], provenance[j]
		if a.Source.RepositoryID != b.Source.RepositoryID {
			return a.Source.RepositoryID < b.Source.RepositoryID
		}
		if a.Source.IssueID != b.Source.IssueID {
			return a.Source.IssueID < b.Source.IssueID
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		if a.Target.RepositoryID != b.Target.RepositoryID {
			return a.Target.RepositoryID < b.Target.RepositoryID
		}
		return a.Target.IssueID < b.Target.IssueID
	})
	return CoveredSnapshot{Snapshot: snapshot, Coverage: coverage, Observations: provenance}, nil
}

func reverseKind(k Kind) Kind {
	switch k {
	case Parent:
		return Child
	case Child:
		return Parent
	case BlockedBy:
		return Blocking
	case Blocking:
		return BlockedBy
	default:
		return ""
	}
}

func validKind(k Kind) bool {
	return k == Parent || k == Child || k == BlockedBy || k == Blocking
}

func validCapability(s string) bool {
	return s == "supported" || s == "unsupported" || s == "permission_denied" || s == "disabled" || s == "unknown"
}
