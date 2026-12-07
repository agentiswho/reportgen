package catalogs

import (
	"context"
	"testing"

	"github.com/agentiswho/reportgen/internal/github"
)

func TestNormalizeDetachesAndRejectsInvalidEvidence(t *testing.T) {
	source, err := Collect(context.Background(), &fakeSource{pages: []github.Response{pageFixture(labelA+","+labelB, false, "")}}, scope(), "100", github.CatalogLabels)
	if err != nil {
		t.Fatal(err)
	}
	clone, err := Normalize(source, scope())
	if err != nil {
		t.Fatal(err)
	}
	*clone.Labels[1].Description = "changed"
	if *source.Labels[1].Description != "Description" {
		t.Fatal("normalization retained alias")
	}
	for _, mutate := range []func(*Snapshot){
		func(s *Snapshot) { s.Repository.ID = "102" },
		func(s *Snapshot) { s.Status = "complete" },
		func(s *Snapshot) { s.Consistency = "atomic" },
		func(s *Snapshot) { s.Labels[0].ID = "other" },
		func(s *Snapshot) { s.Labels[0].Name = string([]byte{0xff}) },
		func(s *Snapshot) { s.Labels = append(s.Labels, s.Labels[0]) },
		func(s *Snapshot) { s.IssueTypes = []IssueType{} },
	} {
		value, err := Normalize(source, scope())
		if err != nil {
			t.Fatal(err)
		}
		mutate(&value)
		if _, err = Normalize(value, scope()); err == nil {
			t.Fatal("invalid catalog accepted")
		}
	}
}
