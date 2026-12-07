//go:build linux

package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentiswho/reportgen/internal/disclosure"
)

func filePolicy(t *testing.T, op disclosure.Operation, allowed bool) disclosure.Policy {
	t.Helper()
	rules := disclosure.Rules{Audiences: map[string]disclosure.AudienceGrant{"internal": {Operations: map[disclosure.Operation]disclosure.OperationGrant{op: {Allowed: allowed}}}}}
	scope := disclosure.Scope{WorkspaceID: strings.Repeat("a", 32), PrincipalID: "100", SourceScopeID: strings.Repeat("b", 64)}
	p, err := disclosure.Compile(rules, rules, scope, disclosure.Request{Operation: op, Audience: "internal", Detail: "full", Destination: "local"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLocalFileOperationsEnforcePolicyAndConfinePaths(t *testing.T) {
	dir := privateDir(t)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err = os.WriteFile(filepath.Join(dir, "asset.txt"), []byte("public asset"), 0o600); err != nil {
		t.Fatal(err)
	}
	asset := filePolicy(t, disclosure.AgentContext, true)
	export := filePolicy(t, disclosure.Export, true)
	data, err := readLocalAsset(asset, root, "asset.txt")
	if err != nil || string(data) != "public asset" {
		t.Fatal("allowed local asset not read", err)
	}
	if _, err = readLocalAsset(filePolicy(t, disclosure.AgentContext, false), root, "asset.txt"); Code(err) != "POLICY_DENIED" {
		t.Fatal("denied asset read", err)
	}
	if _, err = createLocalOutput(asset, root, "denied.txt"); Code(err) != "POLICY_DENIED" {
		t.Fatal("context grant allowed output", err)
	}
	if _, err = os.Stat(filepath.Join(dir, "denied.txt")); !os.IsNotExist(err) {
		t.Fatal("denied output had a filesystem side effect")
	}
	for _, policy := range []disclosure.Policy{filePolicy(t, disclosure.Export, false), filePolicy(t, disclosure.Query, true), externalFilePolicy(t)} {
		if _, err = readLocalAsset(policy, root, "asset.txt"); Code(err) != "POLICY_DENIED" {
			t.Fatal("unrelated or denied policy read an asset", err)
		}
		if _, err = createLocalOutput(policy, root, "denied.txt"); Code(err) != "POLICY_DENIED" {
			t.Fatal("unrelated or denied policy created output", err)
		}
		if _, err = os.Stat(filepath.Join(dir, "denied.txt")); !os.IsNotExist(err) {
			t.Fatal("denied output had a filesystem side effect")
		}
	}
	for _, name := range []string{"", ".", "..", "../outside", "/absolute", `folder\file`, "file:stream", "https://example.invalid/a", "bad\nname"} {
		if _, err = readLocalAsset(asset, root, name); Code(err) != "PATH_NOT_ALLOWED" {
			t.Fatal("unsafe asset path accepted", err)
		}
		if _, err = createLocalOutput(export, root, name); Code(err) != "PATH_NOT_ALLOWED" {
			t.Fatal("unsafe output path accepted", err)
		}
	}
	f, err := createLocalOutput(export, root, "result.txt")
	if err != nil {
		t.Fatal("permitted output rejected", err)
	}
	if _, err = f.WriteString("filtered result"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err = createLocalOutput(export, root, "result.txt"); Code(err) != "PATH_NOT_ALLOWED" {
		t.Fatal("existing output overwritten", err)
	}
	info, err := os.Stat(filepath.Join(dir, "result.txt"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("output permissions incorrect", err)
	}
}

func externalFilePolicy(t *testing.T) disclosure.Policy {
	t.Helper()
	rules := disclosure.Rules{Audiences: map[string]disclosure.AudienceGrant{"internal": {Operations: map[disclosure.Operation]disclosure.OperationGrant{disclosure.Export: {Allowed: true}, disclosure.ExternalPublication: {Allowed: true}}}}}
	scope := disclosure.Scope{WorkspaceID: strings.Repeat("a", 32), PrincipalID: "100", SourceScopeID: strings.Repeat("b", 64)}
	p, err := disclosure.Compile(rules, rules, scope, disclosure.Request{Operation: disclosure.Export, Audience: "internal", Detail: "full", Destination: "external"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLocalAssetRejectsSymlinksHardlinksAndOversize(t *testing.T) {
	dir := privateDir(t)
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	policy := filePolicy(t, disclosure.Export, true)
	outside := filepath.Join(privateDir(t), "sentinel")
	if err = os.WriteFile(outside, []byte("confidential sentinel"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, filepath.Join(dir, "symlink")); err != nil {
		t.Fatal(err)
	}
	if err = os.Link(outside, filepath.Join(dir, "hardlink")); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "oversize"), make([]byte, localAssetLimit+1), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"symlink", "hardlink", "oversize"} {
		data, err := readLocalAsset(policy, root, name)
		if err == nil || len(data) != 0 {
			t.Fatal("unsafe asset exposed data", err)
		}
	}
	if _, err = createLocalOutput(policy, root, "symlink"); Code(err) != "PATH_NOT_ALLOWED" {
		t.Fatal("output followed symlink", err)
	}
	contents, err := os.ReadFile(outside)
	if err != nil || string(contents) != "confidential sentinel" {
		t.Fatal("outside data changed", err)
	}
}
