package relationships

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Page is one already scope-verified page returned by a relationship source.
// Complete marks the final page; MissingTargets independently records whether
// identities on that page were unavailable. Unsupported capabilities contain
// no observations and no continuation.
type Page struct {
	Source     Reference
	Kind       Kind
	Capability string
	Targets    []Reference
	Next       string
	Complete   bool
	// MissingTargets indicates targets that could not be resolved from already
	// retained identities; their IDs are not included in this page.
	MissingTargets bool
}

// PageSource must authenticate and verify its source scope on every request.
// Implementations must not follow or fetch target repositories.
type PageSource interface {
	RelationshipPage(context.Context, Reference, Kind, string) (Page, error)
}

const maxPages = 10000

// CollectPages reads an entire connection, failing instead of silently
// truncating when a cursor is invalid, repeats or a configured bound is hit.
func CollectPages(ctx context.Context, source PageSource, ref Reference, kind Kind) ([]Observation, Coverage, error) {
	if err := ctx.Err(); err != nil {
		return nil, Coverage{}, err
	}
	if source == nil || !validRef(ref) || !validKind(kind) {
		return nil, Coverage{}, ErrInvalid
	}
	cursors := map[string]bool{"": true}
	observed := []Observation{}
	repositories := map[string]string{ref.IssueID: ref.RepositoryID}
	var parent *Reference
	missingTargets := false
	cursor := ""
	for pageNumber := 0; pageNumber < maxPages; pageNumber++ {
		if err := ctx.Err(); err != nil {
			return nil, Coverage{}, err
		}
		page, err := source.RelationshipPage(ctx, ref, kind, cursor)
		if canceled := ctx.Err(); canceled != nil {
			return nil, Coverage{}, canceled
		}
		if err != nil {
			return nil, Coverage{}, err
		}
		if page.Source != ref || page.Kind != kind || !validCapability(page.Capability) || !validCursor(page.Next) {
			return nil, Coverage{}, ErrInvalid
		}
		if page.Capability != "supported" {
			if pageNumber != 0 && page.Capability != "permission_denied" || len(page.Targets) != 0 || page.Next != "" || page.Complete || page.MissingTargets {
				return nil, Coverage{}, ErrInvalid
			}
			if err := ctx.Err(); err != nil {
				return nil, Coverage{}, err
			}
			return observed, Coverage{ref, kind, page.Capability, false}, nil
		}
		if page.Targets == nil {
			return nil, Coverage{}, ErrInvalid
		}
		missingTargets = missingTargets || page.MissingTargets
		if len(page.Targets) > maxObservations-len(observed) {
			return nil, Coverage{}, ErrInvalid
		}
		for _, target := range page.Targets {
			if err := ctx.Err(); err != nil {
				return nil, Coverage{}, err
			}
			if !validRef(target) || target.IssueID == ref.IssueID {
				return nil, Coverage{}, ErrInvalid
			}
			if previous, ok := repositories[target.IssueID]; ok && previous != target.RepositoryID {
				return nil, Coverage{}, ErrInvalid
			}
			repositories[target.IssueID] = target.RepositoryID
			if kind == Parent {
				if parent != nil && *parent != target {
					return nil, Coverage{}, ErrInvalid
				}
				copy := target
				parent = &copy
			}
			observed = append(observed, Observation{ref, target, kind})
		}
		if page.Complete {
			if page.Next != "" {
				return nil, Coverage{}, ErrInvalid
			}
			if err := ctx.Err(); err != nil {
				return nil, Coverage{}, err
			}
			return observed, Coverage{ref, kind, "supported", !missingTargets}, nil
		}
		if page.Next == "" {
			return nil, Coverage{}, ErrInvalid
		}
		if cursors[page.Next] {
			return nil, Coverage{}, ErrInvalid
		}
		cursors[page.Next] = true
		cursor = page.Next
	}
	if err := ctx.Err(); err != nil {
		return nil, Coverage{}, err
	}
	return nil, Coverage{}, ErrInvalid
}

func validCursor(s string) bool {
	return len(s) <= 2048 && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0
}
