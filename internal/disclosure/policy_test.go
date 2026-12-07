package disclosure

import (
	"strings"
	"testing"
)

func grants() Rules {
	audiencesMap := map[string]AudienceGrant{}
	for _, audience := range audiences {
		a := AudienceGrant{Operations: map[Operation]OperationGrant{}}
		for _, op := range operations {
			g := OperationGrant{Allowed: true, PrivateRepositories: true, FieldsByDetail: map[string]map[Field]bool{}}
			for _, detail := range details {
				g.FieldsByDetail[detail] = map[Field]bool{}
				for _, field := range fields {
					g.FieldsByDetail[detail][field] = true
				}
			}
			a.Operations[op] = g
		}
		audiencesMap[audience] = a
	}
	return Rules{Audiences: audiencesMap}
}
func scope() Scope {
	return Scope{WorkspaceID: strings.Repeat("a", 32), PrincipalID: "100", SourceScopeID: strings.Repeat("b", 64), RepositoryIDs: []string{"12", "10"}}
}
func request(op Operation, audience, detail string) Request {
	return Request{Operation: op, Audience: audience, Detail: detail, Destination: "local"}
}
func setField(r Rules, audience string, op Operation, detail string, field Field, value bool) {
	r.Audiences[audience].Operations[op].FieldsByDetail[detail][field] = value
}
func TestAudienceOperationDetailAndLayersRestrictGrants(t *testing.T) {
	a, b := grants(), grants()
	for _, detail := range details {
		setField(a, "client", AgentContext, detail, IssueBody, false)
		setField(b, "client", AgentContext, detail, IssueAssignees, false)
	}
	setField(b, "internal", AgentContext, "summary", IssueBody, false)
	for _, detail := range details {
		setField(b, "internal", AgentContext, detail, IssueTitle, false)
	}
	for _, tc := range []struct {
		audience, detail string
		op               Operation
		field            Field
		want             bool
	}{{"client", "full", AgentContext, IssueBody, false}, {"client", "full", AgentContext, IssueAssignees, false}, {"internal", "summary", AgentContext, IssueBody, false}, {"internal", "full", AgentContext, IssueBody, true}, {"internal", "full", AgentContext, IssueTitle, false}, {"internal", "full", Query, IssueTitle, true}, {"public", "full", AgentContext, IssueBody, true}} {
		p, err := Compile(a, b, scope(), request(tc.op, tc.audience, tc.detail))
		if err != nil {
			t.Fatal(err)
		}
		got, err := p.AllowsField(tc.field)
		if err != nil || got != tc.want {
			t.Fatal("incorrect policy intersection")
		}
	}
}
func TestMissingGrantsAndApprovalFailClosed(t *testing.T) {
	a, b := grants(), grants()
	aud := b.Audiences["public"]
	g := aud.Operations[Export]
	g.Allowed = false
	aud.Operations[Export] = g
	g = aud.Operations[Query]
	g.PrivateRepositories = false
	aud.Operations[Query] = g
	b.Audiences["public"] = aud
	b.RequireExternalApproval = true
	p, err := Compile(a, b, scope(), request(Export, "public", "full"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.AllowsField(IssueBody); err == nil {
		t.Fatal("denied operation granted")
	}
	p, err = Compile(a, b, scope(), request(Query, "public", "full"))
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := p.AllowsPrivateRepositories(); err != nil || ok {
		t.Fatal("private restriction bypassed")
	}
	req := request(ExternalPublication, "public", "full")
	req.Destination = "external"
	p, err = Compile(a, b, scope(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.AuthorizeOperation(); err == nil || err.Error() != "POLICY_APPROVAL_REQUIRED" {
		t.Fatal("approval bypassed")
	}
	req = request(Query, "public", "full")
	req.Destination = "external"
	p, err = Compile(a, b, scope(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.AuthorizeOperation(); err == nil || err.Error() != "POLICY_APPROVAL_REQUIRED" {
		t.Fatal("external operation bypassed approval")
	}
	if err = (Policy{}).AuthorizeOperation(); err == nil {
		t.Fatal("zero policy allowed")
	}
	p, err = Compile(Rules{}, b, scope(), request(Query, "internal", "full"))
	if err != nil {
		t.Fatal(err)
	}
	if err = p.AuthorizeOperation(); err == nil {
		t.Fatal("missing grant allowed")
	}
}
func TestCacheKeyBindsAllPolicyAndScope(t *testing.T) {
	a, b := grants(), grants()
	s := scope()
	r := request(Query, "internal", "summary")
	base, err := Compile(a, b, s, r)
	if err != nil {
		t.Fatal(err)
	}
	s.RepositoryIDs = []string{"10", "12"}
	same, _ := Compile(a, b, s, r)
	if base.CacheKey() != same.CacheKey() {
		t.Fatal("scope ordering changed fingerprint")
	}
	s.PrincipalID = "101"
	other, _ := Compile(a, b, s, r)
	if base.CacheKey() == other.CacheKey() {
		t.Fatal("principal not isolated")
	}
	s = scope()
	for _, d := range details {
		setField(b, "client", Export, d, IssueTitle, false)
	}
	other, _ = Compile(a, b, s, r)
	if base.CacheKey() == other.CacheKey() {
		t.Fatal("policy change not isolated")
	}
}
func TestUnknownInputsDenied(t *testing.T) {
	a, b := grants(), grants()
	r := request(Query, "internal", "full")
	bad := scope()
	bad.RepositoryIDs = []string{"10", "10"}
	if _, err := Compile(a, b, bad, r); err == nil {
		t.Fatal("duplicate scope accepted")
	}
	setField(b, "internal", Query, "full", Field("unknown"), true)
	if _, err := Compile(a, b, scope(), r); err == nil {
		t.Fatal("unknown field grant accepted")
	}
	p, err := Compile(a, grants(), scope(), r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.AllowsField(Field("unknown")); err == nil {
		t.Fatal("unknown field requested")
	}
	r.Destination = "remote"
	if _, err = Compile(a, grants(), scope(), r); err == nil {
		t.Fatal("unknown destination accepted")
	}
	r = request(ExternalPublication, "internal", "full")
	if _, err = Compile(a, grants(), scope(), r); err == nil {
		t.Fatal("external publication marked local")
	}
}
func TestDetailHierarchyAndURLDependencies(t *testing.T) {
	a, b := grants(), grants()
	setField(b, "internal", Query, "full", IssueBody, false)
	if _, err := Compile(a, b, scope(), request(Query, "internal", "summary")); err == nil {
		t.Fatal("summary grant exceeded full grant")
	}
	b = grants()
	for _, d := range details {
		setField(b, "internal", Query, d, RepositoryName, false)
	}
	p, err := Compile(a, b, scope(), request(Query, "internal", "full"))
	if err != nil {
		t.Fatal(err)
	}
	if allowed, err := p.AllowsField(RepositoryURL); err != nil || allowed {
		t.Fatal("URL leaked denied repository name")
	}
}

func TestExternalDestinationAppliesPublicationFields(t *testing.T) {
	a, b := grants(), grants()
	for _, detail := range details {
		setField(b, "client", ExternalPublication, detail, IssueBody, false)
	}
	r := request(Export, "client", "full")
	r.Destination = "external"
	p, err := Compile(a, b, scope(), r)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := p.AllowsField(IssueBody); err != nil || ok {
		t.Fatal("external publication field restriction bypassed")
	}
}
