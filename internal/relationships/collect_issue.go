package relationships

import (
	"context"
	"time"
)

// CollectIssue collects each direction for one source issue and returns a
// normalized in-memory snapshot. observedAt is the caller's observation time;
// multiple requests are not an atomic view of the remote service. A failure
// returns no snapshot, and this function does not persist or disclose data.
func CollectIssue(ctx context.Context, source PageSource, ref Reference, observedAt time.Time) (CoveredSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return CoveredSnapshot{}, err
	}
	utc := observedAt.UTC()
	if source == nil || !validRef(ref) || observedAt.IsZero() || utc.Year() < 1 || utc.Year() > 9999 {
		return CoveredSnapshot{}, ErrInvalid
	}
	observations := []Observation{}
	evidence := make([]Coverage, 0, 4)
	for _, kind := range []Kind{Parent, Child, BlockedBy, Blocking} {
		pageObservations, coverage, err := CollectPages(ctx, source, ref, kind)
		if err != nil {
			return CoveredSnapshot{}, err
		}
		if len(pageObservations) > maxObservations-len(observations) {
			return CoveredSnapshot{}, ErrInvalid
		}
		observations = append(observations, pageObservations...)
		evidence = append(evidence, coverage)
	}
	if err := ctx.Err(); err != nil {
		return CoveredSnapshot{}, err
	}
	result, err := NormalizeCovered("github", observedAt, observations, evidence)
	if cancel := ctx.Err(); cancel != nil {
		return CoveredSnapshot{}, cancel
	}
	if err != nil {
		return CoveredSnapshot{}, err
	}
	return result, nil
}
