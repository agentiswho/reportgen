package relationships

import (
	"reflect"
	"testing"
	"time"
)

func TestNormalizeDirectionsAndDuplicates(t *testing.T) {
	a := Reference{RepositoryID: "1", IssueID: "100"}
	b := Reference{RepositoryID: "2", IssueID: "200"}
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("example", 3600))
	in := []Observation{{a, b, Child}, {b, a, Parent}, {a, b, Blocking}, {b, a, BlockedBy}}
	got, err := Normalize("github", now, in)
	if err != nil {
		t.Fatal(err)
	}
	want := Snapshot{Source: "github", ObservedAt: "2026-01-02T02:04:05Z", Edges: []Edge{{a, b, "blocks"}, {a, b, "parent_child"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
	for i, j := 0, len(in)-1; i < j; i, j = i+1, j-1 {
		in[i], in[j] = in[j], in[i]
	}
	again, err := Normalize("github", now, in)
	if err != nil || !reflect.DeepEqual(got, again) {
		t.Fatalf("ordering changed: %#v %v", again, err)
	}
}

func TestNormalizeRejectsInvalidInput(t *testing.T) {
	valid := Observation{Reference{"1", "2"}, Reference{"1", "3"}, Child}
	for _, tc := range []struct {
		name        string
		source      string
		when        time.Time
		observation Observation
	}{
		{"unknown source", "other", time.Now(), valid},
		{"missing time", "github", time.Time{}, valid},
		{"invalid id", "github", time.Now(), Observation{Reference{"+1", "2"}, valid.Target, Child}},
		{"overflow id", "github", time.Now(), Observation{Reference{"1", "9223372036854775808"}, valid.Target, Child}},
		{"self edge", "github", time.Now(), Observation{valid.Source, valid.Source, Child}},
		{"unknown kind", "github", time.Now(), Observation{valid.Source, valid.Target, "related"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Normalize(tc.source, tc.when, []Observation{tc.observation}); err != ErrInvalid {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestNormalizeEmptyIsExplicit(t *testing.T) {
	got, err := Normalize("github", time.Now(), nil)
	if err != nil || got.Edges == nil || len(got.Edges) != 0 {
		t.Fatalf("got %#v, %v", got, err)
	}
}

func TestNormalizeRejectsConflictingIssueIdentity(t *testing.T) {
	observations := []Observation{
		{Reference{"1", "10"}, Reference{"1", "20"}, Child},
		{Reference{"2", "10"}, Reference{"2", "30"}, Blocking},
	}
	if _, err := Normalize("github", time.Now(), observations); err != ErrInvalid {
		t.Fatalf("got %v", err)
	}
}

func TestNormalizeRejectsMultipleParents(t *testing.T) {
	parent1, parent2, child := Reference{"1", "10"}, Reference{"2", "20"}, Reference{"1", "30"}
	observations := []Observation{{parent1, child, Child}, {child, parent2, Parent}}
	if _, err := Normalize("github", time.Now(), observations); err != ErrInvalid {
		t.Fatalf("got %v", err)
	}
}

func TestNormalizeRejectsHierarchyCycles(t *testing.T) {
	a, b, c := Reference{"1", "10"}, Reference{"1", "20"}, Reference{"1", "30"}
	chain := []Observation{{a, b, Child}, {b, c, Child}}
	if _, err := Normalize("github", time.Now(), chain); err != nil {
		t.Fatalf("valid chain: %v", err)
	}
	for _, observations := range [][]Observation{
		{{a, b, Child}, {b, a, Child}},
		{{a, b, Child}, {b, c, Child}, {c, a, Child}},
	} {
		if _, err := Normalize("github", time.Now(), observations); err != ErrInvalid {
			t.Fatalf("cycle: %v", err)
		}
	}
}

func TestNormalizeRejectsOutOfRangeUTCTime(t *testing.T) {
	for _, value := range []time.Time{
		time.Date(0, 12, 31, 0, 0, 0, 0, time.UTC),
		time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(1, 1, 1, 0, 0, 0, 0, time.FixedZone("offset", 3600)),
		time.Date(9999, 12, 31, 23, 30, 0, 0, time.FixedZone("offset", -3600)),
	} {
		if _, err := Normalize("github", value, nil); err != ErrInvalid {
			t.Errorf("time %v: got %v", value, err)
		}
	}
}
