package catalogs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/github"
	"github.com/agentiswho/reportgen/internal/issues"
)

type cancelAtNormalizationCheck struct {
	context.Context
	cancel     context.CancelFunc
	checks, at int
}

func (c *cancelAtNormalizationCheck) Err() error {
	c.checks++
	if c.checks == c.at {
		c.cancel()
	}
	return c.Context.Err()
}

func TestNormalizeContextCancelsDuringRecordProcessing(t *testing.T) {
	for _, tc := range []struct {
		kind  github.CatalogKind
		nodes string
	}{
		{github.CatalogLabels, labelA + "," + labelB},
		{github.CatalogIssueTypes, typeA + "," + typeB},
		{github.CatalogMilestones, milestoneA + "," + milestoneB},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			input, err := Collect(context.Background(), &fakeSource{pages: []github.Response{pageFixture(tc.nodes, false, "")}}, scope(), "100", tc.kind)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			instrumented := &cancelAtNormalizationCheck{Context: ctx, cancel: cancel, at: 3}
			got, err := NormalizeContext(instrumented, input, scope())
			if !errors.Is(err, context.Canceled) || got.Status != "" || instrumented.checks != 3 {
				t.Fatal("cancellation did not stop normalization", err)
			}
		})
	}
}

func TestNormalizeContextPreservesDeadline(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), time.Unix(1, 0))
	defer cancel()
	got, err := NormalizeContext(ctx, Snapshot{}, scope())
	if !errors.Is(err, context.DeadlineExceeded) || got.Status != "" {
		t.Fatal("deadline hidden", err)
	}
}

func TestNormalizeUsesActualJSONSize(t *testing.T) {
	for _, tc := range []struct {
		name, description string
		count             int
		wantOK            bool
	}{
		{"valid ASCII", strings.Repeat("a", 4096), 3000, true},
		{"escaped oversized", strings.Repeat("\x01", 4096), 2731, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Snapshot{Kind: github.CatalogLabels, Repository: issues.Repository{ID: "101", Owner: "example", Name: "app"}, Status: "pages_complete", Consistency: "non_atomic", Labels: make([]Label, tc.count)}
			for i := range s.Labels {
				s.Labels[i] = Label{ID: fmt.Sprintf("node:id%d", i), Name: fmt.Sprintf("label%d", i), Color: "ffffff", Description: &tc.description}
			}
			if tc.wantOK {
				raw, err := json.Marshal(s)
				if err != nil || len(raw) > 64<<20 {
					t.Fatal("test fixture exceeds actual limit", err)
				}
			}
			got, err := Normalize(s, scope())
			if tc.wantOK && (err != nil || len(got.Labels) != tc.count) {
				t.Fatal("valid catalog rejected", err)
			}
			if !tc.wantOK {
				problem, ok := err.(*Error)
				if !ok || problem.Code != "SOURCE_LIMIT" {
					t.Fatal("oversized catalog accepted", err)
				}
			}
		})
	}
}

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
