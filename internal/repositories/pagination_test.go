package repositories

import "testing"

func TestRepositoryPaginationMatchesVerifiedOwner(t *testing.T) {
	scope := Scope{Host: "github.com", Owner: "example", OwnerType: "user", OwnerID: "101"}
	header := `<https://api.github.com/user/101/repos?type=owner&sort=full_name&direction=asc&per_page=100&page=2>; rel="next", <https://api.github.com/user/101/repos?type=owner&sort=full_name&direction=asc&per_page=100&page=4>; rel="last"`
	next, err := nextPage(header, scope, 1)
	if err != nil || next != 2 {
		t.Fatalf("valid numeric owner pagination failed: %v", err)
	}
}
func TestRepositoryPaginationRejectsIncompleteOrUntrustedLinks(t *testing.T) {
	scope := Scope{Host: "github.com", Owner: "example", OwnerType: "user", OwnerID: "101"}
	for _, header := range []string{
		`<https://evil.example/user/101/repos?type=owner&sort=full_name&direction=asc&per_page=100&page=2>; rel="next"`,
		`<https://api.github.com/user/102/repos?type=owner&sort=full_name&direction=asc&per_page=100&page=2>; rel="next"`,
		`<https://api.github.com/users/other/repos?type=owner&sort=full_name&direction=asc&per_page=100&page=2>; rel="next"`,
		`<https://api.github.com/user/101/repos?type=owner&sort=full_name&direction=asc&per_page=100&page=3>; rel="next"`,
		`<https://api.github.com/user/101/repos?type=owner&sort=full_name&direction=asc&per_page=100&page=4>; rel="last"`,
		`<https://api.github.com/user/101/repos?type=owner&sort=full_name&direction=asc&per_page=100&page=2&extra=1>; rel="next"`,
	} {
		if _, err := nextPage(header, scope, 1); err == nil {
			t.Fatal("untrusted or incomplete pagination accepted")
		}
	}
}
func TestOrganizationPaginationSupportsNumericAndNamedPaths(t *testing.T) {
	scope := Scope{Host: "github.com", Owner: "example", OwnerType: "organization", OwnerID: "101"}
	for _, path := range []string{"/orgs/example/repos", "/organizations/101/repos"} {
		header := `<https://api.github.com` + path + `?type=public&sort=full_name&direction=asc&per_page=100&page=2>; rel="next"`
		if next, err := nextPage(header, scope, 1); err != nil || next != 2 {
			t.Fatalf("organization pagination failed: %v", err)
		}
	}
}
