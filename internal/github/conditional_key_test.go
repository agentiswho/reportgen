package github

import "testing"

func TestConditionalKeySeparatesSourceAndRequestScope(t *testing.T) {
	c, err := New(Config{Host: "github.com", Owner: "example", OwnerType: "organization", Include: []string{"app", "other"}})
	if err != nil {
		t.Fatal(err)
	}
	request := Request{Resource: Issues, Owner: "example", Repository: "app", Page: 2, After: "cursor-a"}
	base, err := c.conditionalKey("0123456789abcdef0123456789abcdef", "100", "101", request)
	if err != nil {
		t.Fatal(err)
	}
	if key, err := c.conditionalKey("1123456789abcdef0123456789abcdef", "100", "101", request); err != nil || key == base {
		t.Fatal("different workspace shared a key", err)
	}
	cases := []struct {
		principal, repository string
		request               Request
	}{
		{"102", "101", request},
		{"100", "102", request},
		{"100", "101", Request{Resource: Issues, Owner: "example", Repository: "other", Page: 2, After: "cursor-a"}},
		{"100", "101", Request{Resource: Issues, Owner: "example", Repository: "app", Page: 3, After: "cursor-a"}},
		{"100", "101", Request{Resource: Issues, Owner: "example", Repository: "app", Page: 2, After: "cursor-b"}},
		{"100", "101", Request{Resource: Pulls, Owner: "example", Repository: "app", Page: 2}},
	}
	for _, tc := range cases {
		key, err := c.conditionalKey("0123456789abcdef0123456789abcdef", tc.principal, tc.repository, tc.request)
		if err != nil || key == base {
			t.Fatal("different source or request shared a cache key", err)
		}
	}
	otherScope, err := New(Config{Host: "github.com", Owner: "example", OwnerType: "organization", Include: []string{"app"}})
	if err != nil {
		t.Fatal(err)
	}
	if key, err := otherScope.conditionalKey("0123456789abcdef0123456789abcdef", "100", "101", request); err != nil || key == base {
		t.Fatal("different workspace scope shared a key", err)
	}
	otherHost, err := New(Config{Host: "enterprise.invalid", Owner: "example", OwnerType: "organization", Include: []string{"app", "other"}})
	if err != nil {
		t.Fatal(err)
	}
	if key, err := otherHost.conditionalKey("0123456789abcdef0123456789abcdef", "100", "101", request); err != nil || key == base {
		t.Fatal("different host shared a key", err)
	}
	request.ETag = `"opaque"`
	if key, err := c.conditionalKey("0123456789abcdef0123456789abcdef", "100", "101", request); err != nil || key != base {
		t.Fatal("validator changed the representation key", err)
	}
	request.ModifiedSince = "Sun, 04 Jan 2026 00:00:00 GMT"
	if _, err := c.conditionalKey("0123456789abcdef0123456789abcdef", "100", "101", request); err == nil {
		t.Fatal("conflicting validators accepted before cache lookup")
	}
	request.ETag, request.ModifiedSince = "bad\r\nInjected: yes", ""
	if _, err := c.conditionalKey("0123456789abcdef0123456789abcdef", "100", "101", request); err == nil {
		t.Fatal("invalid validator accepted before cache lookup")
	}
}

func TestConditionalKeyRejectsInvalidScopeAndNormalizesFirstPage(t *testing.T) {
	c, err := New(Config{Host: "github.com", Owner: "example", Include: []string{"app"}})
	if err != nil {
		t.Fatal(err)
	}
	request := Request{Resource: Issues, Owner: "example", Repository: "app"}
	if _, err := c.conditionalKey("invalid", "100", "101", request); err == nil {
		t.Fatal("invalid workspace ID accepted")
	}
	zero, err := c.conditionalKey("0123456789abcdef0123456789abcdef", "100", "101", request)
	if err != nil {
		t.Fatal(err)
	}
	request.Page = 1
	one, err := c.conditionalKey("0123456789abcdef0123456789abcdef", "100", "101", request)
	if err != nil || zero != one {
		t.Fatal("equivalent first page did not share key", err)
	}
	for _, tc := range []struct {
		principal, repository string
		request               Request
	}{
		{"", "101", request},
		{"100", "0", request},
		{"100", "101", Request{Resource: Issues, Owner: "example", Repository: "secret", Page: 1}},
		{"100", "101", Request{Resource: Issues, Owner: "example", Repository: "app", Page: 1, After: "cursor"}},
		{"100", "101", Request{Resource: Project, Owner: "example", ProjectNumber: 7}},
		{"100", "101", Request{Resource: Repository, Owner: "example", Repository: "app", Page: 1}},
	} {
		if _, err := c.conditionalKey("0123456789abcdef0123456789abcdef", tc.principal, tc.repository, tc.request); err == nil {
			t.Fatal("invalid cache scope accepted")
		}
	}
}
