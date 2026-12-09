// Package disclosure evaluates configured grants. It does not read, filter,
// authorize or expose workspace data; service integration must bind records to
// verified storage identities before enforcing these decisions.
package disclosure

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strconv"
)

type Operation string

const (
	Query               Operation = "query"
	Collect             Operation = "collect"
	AgentContext        Operation = "agent_context"
	Export              Operation = "export"
	ExternalPublication Operation = "external_publication"
)

type Field string

const (
	IssueID              Field = "issue.id"
	IssueNumber          Field = "issue.number"
	IssueState           Field = "issue.state"
	IssueCreatedAt       Field = "issue.created_at"
	IssueUpdatedAt       Field = "issue.updated_at"
	IssueTitle           Field = "issue.title"
	IssueLabels          Field = "issue.labels"
	IssueAssignees       Field = "issue.assignees"
	IssueBody            Field = "issue.body"
	RepositoryID         Field = "repository.id"
	RepositoryName       Field = "repository.name"
	RepositoryOwner      Field = "repository.owner"
	RepositoryURL        Field = "repository.url"
	RepositoryVisibility Field = "repository.visibility"
	RepositoryArchived   Field = "repository.archived"
)

var operations = []Operation{Query, Collect, AgentContext, Export, ExternalPublication}
var audiences = []string{"internal", "client", "public"}
var details = []string{"summary", "standard", "full"}
var fields = []Field{IssueID, IssueNumber, IssueState, IssueCreatedAt, IssueUpdatedAt, IssueTitle, IssueLabels, IssueAssignees, IssueBody, RepositoryID, RepositoryName, RepositoryOwner, RepositoryURL, RepositoryVisibility, RepositoryArchived}

// AudienceGrant contains only explicit grants. Missing entries always deny.
// Presentation detail can reduce field volume but cannot create permission.
type OperationGrant struct {
	Allowed             bool
	FieldsByDetail      map[string]map[Field]bool
	PrivateRepositories bool
}
type AudienceGrant struct{ Operations map[Operation]OperationGrant }
type Rules struct {
	Audiences               map[string]AudienceGrant
	RequireExternalApproval bool
}
type Scope struct {
	WorkspaceID, PrincipalID, SourceScopeID string
	RepositoryIDs                           []string
}
type Request struct {
	Operation   Operation
	Audience    string
	Detail      string
	Destination string
}
type Error struct{ Code string }

func (e *Error) Error() string { return e.Code }
func fail(code string) error   { return &Error{Code: code} }

type Policy struct {
	grants          map[Operation]OperationGrant
	request         Request
	requireApproval bool
	cacheKey        string
}

func validOperation(op Operation) bool {
	for _, v := range operations {
		if v == op {
			return true
		}
	}
	return false
}
func validField(field Field) bool {
	for _, v := range fields {
		if v == field {
			return true
		}
	}
	return false
}
func has(values []string, s string) bool {
	for _, v := range values {
		if v == s {
			return true
		}
	}
	return false
}
func validID(s string) bool {
	n, e := strconv.ParseUint(s, 10, 63)
	return e == nil && n > 0 && strconv.FormatUint(n, 10) == s
}
func validHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func validate(r Rules) bool {
	for audience, audienceGrant := range r.Audiences {
		if !has(audiences, audience) {
			return false
		}
		for op, grant := range audienceGrant.Operations {
			if !validOperation(op) {
				return false
			}
			for detail, allowed := range grant.FieldsByDetail {
				if !has(details, detail) {
					return false
				}
				for field := range allowed {
					if !validField(field) {
						return false
					}
				}
			}
			for _, field := range fields {
				if grant.FieldsByDetail["summary"][field] && !grant.FieldsByDetail["standard"][field] || grant.FieldsByDetail["standard"][field] && !grant.FieldsByDetail["full"][field] {
					return false
				}
			}
		}
	}
	return true
}

// ValidateRules rejects unknown grants and non-monotonic detail profiles.
func ValidateRules(r Rules) error {
	if !validate(r) {
		return fail("POLICY_INVALID")
	}
	return nil
}

// Intersect preserves only grants shared by both policy layers. Each input
// must be a complete closed-world layer; absence of a layer is handled by its caller.
func Intersect(global, workspace Rules) (Rules, error) {
	if !validate(global) || !validate(workspace) {
		return Rules{}, fail("POLICY_INVALID")
	}
	combined := Rules{Audiences: map[string]AudienceGrant{}, RequireExternalApproval: global.RequireExternalApproval || workspace.RequireExternalApproval}
	for _, audience := range audiences {
		a, b := global.Audiences[audience], workspace.Audiences[audience]
		ag := AudienceGrant{Operations: map[Operation]OperationGrant{}}
		for _, op := range operations {
			ga, gb := a.Operations[op], b.Operations[op]
			grant := OperationGrant{Allowed: ga.Allowed && gb.Allowed, PrivateRepositories: ga.PrivateRepositories && gb.PrivateRepositories, FieldsByDetail: map[string]map[Field]bool{}}
			for _, detail := range details {
				allowed := map[Field]bool{}
				for _, field := range fields {
					allowed[field] = ga.FieldsByDetail[detail][field] && gb.FieldsByDetail[detail][field]
				}
				allowed[RepositoryURL] = allowed[RepositoryURL] && allowed[RepositoryName] && allowed[RepositoryOwner]
				grant.FieldsByDetail[detail] = allowed
			}
			ag.Operations[op] = grant
		}
		combined.Audiences[audience] = ag
	}

	return combined, nil
}

// Compile intersects trusted global/workspace rules independently for every
// audience, operation, detail and field. It binds a fingerprint to the full
// effective policy and scope; callers cannot use it as an authorization token.
func Compile(global, workspace Rules, scope Scope, request Request) (Policy, error) {
	if !validate(global) || !validate(workspace) || !validOperation(request.Operation) || !has(audiences, request.Audience) || !has(details, request.Detail) || request.Destination != "local" && request.Destination != "external" || request.Operation == ExternalPublication && request.Destination != "external" || !validHex(scope.WorkspaceID, 32) || !validID(scope.PrincipalID) || !validHex(scope.SourceScopeID, 64) || len(scope.RepositoryIDs) > 100000 {
		return Policy{}, fail("POLICY_INVALID")
	}
	seen := map[string]bool{}
	ids := append([]string(nil), scope.RepositoryIDs...)
	for _, id := range ids {
		if !validID(id) || seen[id] {
			return Policy{}, fail("POLICY_INVALID")
		}
		seen[id] = true
	}
	sort.Strings(ids)
	scope.RepositoryIDs = ids
	combined, err := Intersect(global, workspace)
	if err != nil {
		return Policy{}, err
	}

	payload, err := json.Marshal(struct {
		Version int
		Rules   Rules
		Scope   Scope
		Request Request
	}{1, combined, scope, request})
	if err != nil {
		return Policy{}, fail("POLICY_INVALID")
	}
	digest := sha256.Sum256(payload)
	return Policy{grants: combined.Audiences[request.Audience].Operations, request: request, requireApproval: combined.RequireExternalApproval, cacheKey: hex.EncodeToString(digest[:])}, nil
}
func (p Policy) CacheKey() string { return p.cacheKey }

// AuthorizeOperation evaluates grants only. It cannot validate a record,
// repository membership, visibility, a principal's identity or a real approval.
func (p Policy) AuthorizeOperation() error {
	if p.cacheKey == "" || !p.grants[p.request.Operation].Allowed {
		return fail("POLICY_DENIED")
	}
	if p.request.Destination == "external" {
		if !p.grants[ExternalPublication].Allowed {
			return fail("POLICY_DENIED")
		}
		if p.requireApproval {
			return fail("POLICY_APPROVAL_REQUIRED")
		}
	}
	return nil
}

// AuthorizeLocalAsset grants only a local asset operation. The service must
// separately bind its root to the authenticated workspace and validate files.
func (p Policy) AuthorizeLocalAsset() error {
	if p.request.Destination != "local" || p.request.Operation != AgentContext && p.request.Operation != Export {
		return fail("POLICY_DENIED")
	}
	return p.AuthorizeOperation()
}

// AuthorizeLocalOutput does not authorize the output's content or its path.
// The service must filter the content and confine the destination separately.
func (p Policy) AuthorizeLocalOutput() error {
	if p.request.Destination != "local" || p.request.Operation != Export {
		return fail("POLICY_DENIED")
	}
	return p.AuthorizeOperation()
}

func (p Policy) AllowsField(field Field) (bool, error) {
	if err := p.AuthorizeOperation(); err != nil {
		return false, err
	}
	if !validField(field) {
		return false, fail("POLICY_INVALID")
	}
	allowed := p.grants[p.request.Operation].FieldsByDetail[p.request.Detail][field]
	if p.request.Destination == "external" {
		allowed = allowed && p.grants[ExternalPublication].FieldsByDetail[p.request.Detail][field]
	}
	return allowed, nil
}
func (p Policy) AllowsPrivateRepositories() (bool, error) {
	if err := p.AuthorizeOperation(); err != nil {
		return false, err
	}
	allowed := p.grants[p.request.Operation].PrivateRepositories
	if p.request.Destination == "external" {
		allowed = allowed && p.grants[ExternalPublication].PrivateRepositories
	}
	return allowed, nil
}
