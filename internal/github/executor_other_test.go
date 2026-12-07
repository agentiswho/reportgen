//go:build !linux

package github

import (
	"context"
	"errors"
	"testing"
)

func TestNetworkTransportFailsClosedOnUnsupportedPlatform(t *testing.T) {
	c, err := New(Config{Host: "github.com", Owner: "example", Include: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Fetch(context.Background(), Request{Resource: Repository, Owner: "example", Repository: "app"})
	var result *Error
	if !errors.As(err, &result) || result.Code != "GH_ISOLATION_UNAVAILABLE" {
		t.Fatalf("unsupported platform returned %v", err)
	}
}
