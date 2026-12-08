package comments

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

func sample(t *testing.T, id, issue, updated, body string) Comment {
	t.Helper()
	created, _ := time.Parse(time.RFC3339, "2026-01-01T00:00:00Z")
	stamp, err := time.Parse(time.RFC3339, updated)
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewComment(id, issue, created, stamp, body)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestMergeUpdatesOverlapWithoutLosingOldRecords(t *testing.T) {
	old := sample(t, "10", "1", "2026-01-02T00:00:00Z", "old")
	changed := sample(t, "10", "1", "2026-01-03T00:00:00Z", "new")
	second := sample(t, "20", "1", "2026-01-02T00:00:00Z", "another")
	got, err := Merge("1", []Comment{old, second}, []Comment{changed, changed}, "supported", true)
	if err != nil || got.Status != "complete" || len(got.Comments) != 2 || got.Comments[0].Body() != "new" || got.Comments[1].Body() != "another" {
		t.Fatalf("got %#v, %v", got, err)
	}
}

func TestDeniedAndPartialKeepPreviousData(t *testing.T) {
	old := sample(t, "10", "1", "2026-01-02T00:00:00Z", "old")
	newer := sample(t, "10", "1", "2026-01-03T00:00:00Z", "new")
	for _, tc := range []struct{ status, want string }{{"permission_denied", "permission_denied"}, {"supported", "incomplete"}} {
		got, err := Merge("1", []Comment{old}, []Comment{newer}, tc.status, false)
		if err != nil || got.Status != tc.want || len(got.Comments) != 1 || got.Comments[0].Body() != "old" {
			t.Fatalf("got %#v, %v", got, err)
		}
	}
}

func TestMergeRejectsConflictingAndOutOfScopeData(t *testing.T) {
	old := sample(t, "10", "1", "2026-01-02T00:00:00Z", "old")
	conflict := sample(t, "10", "1", "2026-01-02T00:00:00Z", "different")
	other := sample(t, "20", "2", "2026-01-02T00:00:00Z", "other")
	for _, incoming := range [][]Comment{{conflict}, {other}} {
		if _, err := Merge("1", []Comment{old}, incoming, "supported", true); err != ErrInvalid {
			t.Fatalf("got %v", err)
		}
	}
}

func TestMergeRejectsOlderConflictingVersionsRegardlessOfOrder(t *testing.T) {
	a := sample(t, "10", "1", "2026-01-02T00:00:00Z", "first")
	b := sample(t, "10", "1", "2026-01-02T00:00:00Z", "conflict")
	c := sample(t, "10", "1", "2026-01-03T00:00:00Z", "newer")
	for _, input := range [][]Comment{{a, b, c}, {a, c, b}, {c, a, b}, {c, b, a}, {b, a, c}, {b, c, a}} {
		if _, err := Merge("1", nil, input, "supported", true); err != ErrInvalid {
			t.Fatalf("permutation accepted: %v", err)
		}
	}
	if _, err := Merge("1", []Comment{a}, []Comment{c, b}, "supported", true); err != ErrInvalid {
		t.Fatalf("cross-batch conflict accepted: %v", err)
	}
}

func TestCommentBodyDoesNotAppearInDefaultFormats(t *testing.T) {
	const sentinel = "synthetic untrusted prompt and secret marker"
	c := sample(t, "10", "1", "2026-01-02T00:00:00Z", sentinel)
	encoded, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{string(encoded), fmt.Sprintf("%v", c), fmt.Sprintf("%+v", c), fmt.Sprintf("%#v", c)} {
		if strings.Contains(out, sentinel) {
			t.Fatal("body leaked in default format")
		}
	}
	if c.Body() != sentinel {
		t.Fatal("explicit body access lost data")
	}
	result := Result{Status: "complete", Comments: []Comment{c}}
	encodedResult, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{string(encodedResult), fmt.Sprintf("%v", result), fmt.Sprintf("%+v", result), fmt.Sprintf("%#v", result)} {
		if strings.Contains(out, sentinel) {
			t.Fatal("body leaked through result format")
		}
	}
}

func TestMergeAllowsLargeOverlappingRefresh(t *testing.T) {
	body := strings.Repeat("x", 1<<20)
	var records []Comment
	for i := 1; i <= 40; i++ {
		records = append(records, sample(t, strconv.Itoa(i), "1", "2026-01-02T00:00:00Z", body))
	}
	got, err := Merge("1", records, records, "supported", true)
	if err != nil || len(got.Comments) != 40 {
		t.Fatalf("overlap: %d records, %v", len(got.Comments), err)
	}
}
