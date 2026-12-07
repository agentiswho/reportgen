//go:build linux

package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/agentiswho/reportgen/internal/disclosure"
)

// authorizeLocalCollection is an internal preflight for trusted local CLI
// collection. The observed source principal, when available, is separately
// checked against the stored binding before a write. It is not caller identity.
func (s *issueStore) authorizeLocalCollection(requirePrincipal bool) error {
	if !s.disclosureConfigured {
		return nil
	}
	grant := s.disclosureRules.Audiences["internal"].Operations[disclosure.Collect]
	if !grant.Allowed {
		return failure("POLICY_DENIED")
	}
	// Source visibility is not bound before collection. A grant covering private
	// repositories is needed rather than assuming the selected source is public.
	if !grant.PrivateRepositories {
		return failure("POLICY_VISIBILITY_UNKNOWN")
	}
	if s.observed == nil {
		if requirePrincipal {
			return failure("WORKSPACE_PRINCIPAL_UNBOUND")
		}
		return nil
	}
	encoded, err := json.Marshal(s.scope)
	if err != nil {
		return failure("CONFIG_INVALID")
	}
	digest := sha256.Sum256(encoded)
	p, err := disclosure.Compile(s.disclosureRules, s.disclosureRules, disclosure.Scope{WorkspaceID: s.id, PrincipalID: *s.observed, SourceScopeID: hex.EncodeToString(digest[:])}, disclosure.Request{Operation: disclosure.Collect, Audience: "internal", Detail: "full", Destination: "local"})
	if err != nil {
		return failure("POLICY_INVALID")
	}
	if err = p.AuthorizeOperation(); err != nil {
		return failure("POLICY_DENIED")
	}
	allowed, err := p.AllowsPrivateRepositories()
	if err != nil || !allowed {
		return failure("POLICY_DENIED")
	}
	return nil
}
