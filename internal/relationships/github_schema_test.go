package relationships

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/agentiswho/reportgen/internal/github"
)

type schemaGraphFixture struct {
	response       github.Response
	schemaCalls    int
	err            error
	cancel         context.CancelFunc
	relationErrors []github.GraphQLError
}

func (s *schemaGraphFixture) Host() string { return "github.com" }
func (s *schemaGraphFixture) IssueRelationshipGraphQL(context.Context, github.IssueRelationshipRequest) (github.Response, error) {
	problems := s.relationErrors
	if problems == nil {
		problems = []github.GraphQLError{{Type: "RELATIONSHIP_FIELD_UNSUPPORTED:subIssues"}}
	}
	return github.Response{Status: 200, GraphQLErrors: problems}, &github.Error{Code: "GH_REQUEST_FAILED"}
}
func (s *schemaGraphFixture) IssueRelationshipSchemaGraphQL(_ context.Context, req github.IssueRelationshipRequest) (github.Response, error) {
	s.schemaCalls++
	if s.cancel != nil {
		s.cancel()
	}
	if req.Owner != "owner" || req.Repository != "repo" || req.Number != 4 || req.Kind != "child" || req.After != "" {
		return github.Response{}, ErrInvalid
	}
	return s.response, s.err
}

func schemaFixture(fields string) string {
	return strings.TrimSuffix(graphFixture(`"ignored":null`), "}") + `,"__type":{"name":"Issue","fields":` + fields + `}}`
}

func TestSchemaCapabilityRequiresIdentityAndCompleteFields(t *testing.T) {
	base := schemaFixture(`[{"name":"databaseId"},{"name":"number"},{"name":"parent"}]`)
	for _, tc := range []struct {
		name, body string
		partial    bool
		want       bool
	}{
		{"verified absence", base, false, true},
		{"field present", schemaFixture(`[{"name":"databaseId"},{"name":"number"},{"name":"subIssues"}]`), false, false},
		{"wrong principal", strings.Replace(base, `"databaseId":10`, `"databaseId":99`, 1), false, false},
		{"wrong repository", strings.Replace(base, `"databaseId":20`, `"databaseId":99`, 1), false, false},
		{"wrong issue", strings.Replace(base, `"databaseId":30`, `"databaseId":99`, 1), false, false},
		{"missing issue", strings.Replace(base, `"databaseId":30`, `"databaseId":null`, 1), false, false},
		{"missing baseline", schemaFixture(`[{"name":"number"}]`), false, false},
		{"null schema", strings.Replace(base, `"__type":{"name":"Issue","fields":[{"name":"databaseId"},{"name":"number"},{"name":"parent"}]}`, `"__type":null`, 1), false, false},
		{"missing field name", schemaFixture(`[{"name":"databaseId"},{"name":"number"},{}]`), false, false},
		{"duplicate field", schemaFixture(`[{"name":"databaseId"},{"name":"number"},{"name":"number"}]`), false, false},
		{"invalid field", schemaFixture(`[{"name":"databaseId"},{"name":"number"},{"name":"invalid-name"}]`), false, false},
		{"partial response", base, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &schemaGraphFixture{response: github.Response{Status: 200, Partial: tc.partial, Body: []byte(tc.body)}}
			s := sourceFixture(&relationGraphFake{})
			s.Client = f
			page, err := s.RelationshipPage(context.Background(), s.Source, Child, "")
			if tc.want {
				if err != nil || page.Capability != "unsupported" || page.Complete || len(page.Targets) != 0 {
					t.Fatal("verified unsupported result lost")
				}
			} else if err == nil {
				t.Fatal("unverified capability accepted")
			}
		})
	}
}

func TestSchemaCapabilityRejectsErrorsAndHonorsCancellation(t *testing.T) {
	base := github.Response{Status: 200, Body: []byte(schemaFixture(`[{"name":"databaseId"},{"name":"number"}]`))}
	f := &schemaGraphFixture{response: base, err: errors.New("synthetic private detail")}
	s := sourceFixture(&relationGraphFake{})
	s.Client = f
	if _, err := s.RelationshipPage(context.Background(), s.Source, Child, ""); err != ErrInvalid {
		t.Fatal("raw schema error escaped")
	}
	for _, code := range []string{"GH_AUTH_REQUIRED", "GH_PERMISSION_DENIED", "GH_RATE_LIMITED", "GH_DISABLED"} {
		f.err = &github.Error{Code: code}
		_, err := s.RelationshipPage(context.Background(), s.Source, Child, "")
		var got *github.Error
		if !errors.As(err, &got) || got.Code != code {
			t.Fatal("transport classification lost")
		}
	}
	f.err = nil
	f.response.GraphQLErrors = []github.GraphQLError{{Type: "FORBIDDEN"}}
	if _, err := s.RelationshipPage(context.Background(), s.Source, Child, ""); err != ErrInvalid {
		t.Fatal("schema error accepted")
	}
	f.response = base
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	if _, err := s.RelationshipPage(ctx, s.Source, Child, ""); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation ignored")
	}
}

func TestSchemaCapabilityRejectsMixedInitialErrors(t *testing.T) {
	f := &schemaGraphFixture{relationErrors: []github.GraphQLError{{Type: "RELATIONSHIP_FIELD_UNSUPPORTED:subIssues"}, {Type: "FORBIDDEN"}}}
	s := sourceFixture(&relationGraphFake{})
	s.Client = f
	if _, err := s.RelationshipPage(context.Background(), s.Source, Child, ""); err != ErrInvalid || f.schemaCalls != 0 {
		t.Fatal("mixed error triggered capability claim")
	}
}

func TestSchemaCapabilityDoesNotReclassifyLaterPage(t *testing.T) {
	f := &schemaGraphFixture{response: github.Response{Status: 200, Body: []byte(schemaFixture(`[{"name":"databaseId"},{"name":"number"}]`))}}
	s := sourceFixture(&relationGraphFake{})
	s.Client = f
	if _, err := s.RelationshipPage(context.Background(), s.Source, Child, "next"); err != ErrRelationshipUnsupported || f.schemaCalls != 0 {
		t.Fatal("later page was marked unsupported")
	}
}

type mixedSchemaFixture struct{ schemaGraphFixture }

func (s *mixedSchemaFixture) IssueRelationshipGraphQL(_ context.Context, req github.IssueRelationshipRequest) (github.Response, error) {
	if req.Owner != "owner" || req.Repository != "repo" || req.Number != 4 {
		return github.Response{}, ErrInvalid
	}
	switch req.Kind {
	case "child":
		return s.schemaGraphFixture.IssueRelationshipGraphQL(context.Background(), req)
	case "parent":
		return github.Response{Status: 200, Body: []byte(graphFixture(`"parent":{"databaseId":31}`))}, nil
	case "blocked_by", "blocking":
		field := "blockedBy"
		if req.Kind == "blocking" {
			field = "blocking"
		}
		return github.Response{Status: 200, Body: []byte(graphFixture(`"` + field + `":{"pageInfo":{"hasNextPage":false,"endCursor":null},"nodes":[]}`))}, nil
	default:
		return github.Response{}, ErrInvalid
	}
}

func TestCollectIssueSnapshotOmitsSchemaFieldNames(t *testing.T) {
	f := &mixedSchemaFixture{schemaGraphFixture: schemaGraphFixture{response: github.Response{Status: 200, Body: []byte(schemaFixture(`[{"name":"databaseId"},{"name":"number"},{"name":"synthetic_schema_canary"}]`))}}}
	s := sourceFixture(&relationGraphFake{})
	s.Client = f
	result, err := CollectIssue(context.Background(), s, s.Source, time.Now())
	if err != nil || len(result.Edges) != 1 || len(result.Coverage) != 4 || f.schemaCalls != 1 {
		t.Fatal("unsupported coverage or verified edge lost")
	}
	for _, c := range result.Coverage {
		if c.Kind == Child && (c.Capability != "unsupported" || c.Complete) {
			t.Fatal("verified unsupported coverage lost")
		}
	}
	encoded, err := json.Marshal(result)
	if err != nil || strings.Contains(string(encoded), "synthetic_schema_canary") {
		t.Fatal("schema names escaped snapshot")
	}
}
