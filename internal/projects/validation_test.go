package projects

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/agentiswho/reportgen/internal/github"
)

func TestNormalizeObservationConsistency(t *testing.T) {
	scope := Scope{Host: "github.com", Owner: "example", OwnerType: "user", Number: 7}
	snapshot, err := Collect(context.Background(), &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "[]", false, "")}}, scope, "100")
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"", "unknown", ObservationNonAtomic} {
		snapshot.ObservationConsistency = value
		got, err := Normalize(snapshot, scope)
		if err != nil || got.ObservationConsistency != value {
			t.Fatalf("consistency %q lost: %v", value, err)
		}
		encoded, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if value == "" && bytes.Contains(encoded, []byte("observation_consistency")) {
			t.Fatal("legacy snapshot changed shape")
		}
	}
	snapshot.ObservationConsistency = "atomic"
	if _, err := Normalize(snapshot, scope); err == nil {
		t.Fatal("unsubstantiated atomic observation accepted")
	}
}

func TestNormalizeRejectsScopeAndContradictoryIterations(t *testing.T) {
	f := &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "["+iterationField+"]", false, "")}}
	scope := Scope{Host: "github.com", Owner: "example", OwnerType: "user", Number: 7}
	snapshot, err := Collect(context.Background(), f, scope, "100")
	if err != nil {
		t.Fatal(err)
	}
	got, err := Normalize(snapshot, scope)
	if err != nil || got.Fields[0].Configuration.Iterations[0].EndExclusive != "2026-01-15" {
		t.Fatal("valid source not accepted")
	}
	snapshot.Fields[0].Configuration.Iterations[0].EndExclusive = "2026-01-14"
	if _, err = Normalize(snapshot, scope); err == nil {
		t.Fatal("contradictory end date accepted")
	}
	snapshot = got
	snapshot.Owner = "other"
	if _, err = Normalize(snapshot, scope); err == nil {
		t.Fatal("wrong workspace scope accepted")
	}
}

func TestNormalizeRejectsInvalidUTF8AndDateOverflow(t *testing.T) {
	scope := Scope{Host: "github.com", Owner: "example", OwnerType: "user", Number: 7}
	for _, node := range []string{iterationField, selectField} {
		f := &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "["+node+"]", false, "")}}
		original, err := Collect(context.Background(), f, scope, "100")
		if err != nil {
			t.Fatal(err)
		}
		for _, mutate := range []func(*Snapshot){
			func(s *Snapshot) { s.Fields[0].Name = string([]byte{0xff}) },
			func(s *Snapshot) {
				if len(s.Fields[0].Options) > 0 {
					s.Fields[0].Options[0].Description = string([]byte{0xff})
				} else {
					s.Fields[0].Configuration.Iterations[0].Title = string([]byte{0xff})
				}
			},
		} {
			copy, err := Normalize(original, scope)
			if err != nil {
				t.Fatal(err)
			}
			mutate(&copy)
			if _, err = Normalize(copy, scope); err == nil {
				t.Fatal("invalid UTF-8 accepted")
			}
		}
		if original.Fields[0].Configuration != nil {
			item := &original.Fields[0].Configuration.Iterations[0]
			item.Start = "9999-12-31"
			item.Duration = 1
			item.EndExclusive = "10000-01-01"
			if _, err = Normalize(original, scope); err == nil {
				t.Fatal("date overflow accepted")
			}
		}
	}
}
func TestNormalizePreservesDetachedCanonicalOrder(t *testing.T) {
	scope := Scope{Host: "github.com", Owner: "example", OwnerType: "user", Number: 7}
	f := &fakeSource{pages: []github.Response{page("user", "example", "100", "projectA", "["+iterationField+","+selectField+"]", false, "")}}
	snapshot, err := Collect(context.Background(), f, scope, "100")
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Fields[0], snapshot.Fields[1] = snapshot.Fields[1], snapshot.Fields[0]
	normalized, err := Normalize(snapshot, scope)
	if err != nil || normalized.Fields[0].ID != "fieldA" {
		t.Fatal("field order not normalized")
	}
	normalized.Fields[0].Name = "changed"
	if snapshot.Fields[1].Name == "changed" {
		t.Fatal("normalization aliases source")
	}
	snapshot.Status = "partial"
	if _, err = Normalize(snapshot, scope); err == nil {
		t.Fatal("invalid completeness status accepted")
	}
	snapshot.Status = "complete"
	snapshot.Fields = append(snapshot.Fields, snapshot.Fields[0])
	if _, err = Normalize(snapshot, scope); err == nil {
		t.Fatal("duplicate identity accepted")
	}
}
