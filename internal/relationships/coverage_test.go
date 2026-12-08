package relationships

import (
	"reflect"
	"testing"
	"time"
)

func TestCoverageDistinguishesEmptyMissingAndPartial(t *testing.T) {
	a, b := Reference{"1", "10"}, Reference{"1", "20"}
	observed := []Observation{{a, b, Blocking}}
	evidence := []Coverage{
		{a, Blocking, "supported", false},
		{a, Child, "supported", true},
		{a, Parent, "permission_denied", false},
	}
	got, err := NormalizeCovered("github", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), observed, evidence)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Edges) != 1 || len(got.Coverage) != 3 {
		t.Fatalf("got %#v", got)
	}
	if got.Coverage[0].Kind != Blocking || got.Coverage[0].Complete || got.Coverage[1].Kind != Child || !got.Coverage[1].Complete || got.Coverage[2].Capability != "permission_denied" {
		t.Fatalf("coverage lost: %#v", got.Coverage)
	}
	evidence[0], evidence[2] = evidence[2], evidence[0]
	again, err := NormalizeCovered("github", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), observed, evidence)
	if err != nil || !reflect.DeepEqual(got, again) {
		t.Fatalf("unstable: %#v %v", again, err)
	}
}

func TestCoverageRejectsUnsupportedEdgesAndContradictions(t *testing.T) {
	a, b := Reference{"1", "10"}, Reference{"1", "20"}
	obs := []Observation{{a, b, Child}}
	for _, evidence := range [][]Coverage{
		nil,
		{{a, Child, "unsupported", false}},
		{{a, Child, "permission_denied", true}},
		{{a, Child, "supported", true}, {a, Child, "supported", true}},
		{{a, Child, "supported", true}, {Reference{"2", "10"}, Parent, "unknown", false}},
		{{a, Child, "invented", false}},
	} {
		if _, err := NormalizeCovered("github", time.Now(), obs, evidence); err != ErrInvalid {
			t.Fatalf("evidence %#v returned %v", evidence, err)
		}
	}
}

func TestCoverageRequiresConsistentCompleteInverse(t *testing.T) {
	a, b := Reference{"1", "10"}, Reference{"2", "20"}
	for _, pair := range [][2]Kind{{Child, Parent}, {Blocking, BlockedBy}} {
		observations := []Observation{{a, b, pair[0]}}
		evidence := []Coverage{{a, pair[0], "supported", true}, {b, pair[1], "supported", true}}
		if _, err := NormalizeCovered("github", time.Now(), observations, evidence); err != ErrInvalid {
			t.Fatalf("complete inverse %s: got %v", pair[1], err)
		}
		evidence[1].Complete = false
		if _, err := NormalizeCovered("github", time.Now(), observations, evidence); err != nil {
			t.Fatalf("partial inverse %s: %v", pair[1], err)
		}
		evidence[1].Complete = true
		observations = append(observations, Observation{b, a, pair[1]})
		if _, err := NormalizeCovered("github", time.Now(), observations, evidence); err != nil {
			t.Fatalf("matching inverse %s: %v", pair[1], err)
		}
	}
}

func TestCoverageRetainsDirectionalProvenance(t *testing.T) {
	a, b := Reference{"1", "10"}, Reference{"2", "20"}
	observed := []Observation{{a, b, Child}, {b, a, Parent}, {a, b, Child}}
	evidence := []Coverage{{a, Child, "supported", true}, {b, Parent, "supported", true}}
	got, err := NormalizeCovered("github", time.Now(), observed, evidence)
	if err != nil || len(got.Edges) != 1 || len(got.Observations) != 2 {
		t.Fatalf("got %#v, %v", got, err)
	}
	observed[0].Source = Reference{"5", "50"}
	if got.Observations[0].Source != a {
		t.Fatal("provenance aliases caller input")
	}
}
