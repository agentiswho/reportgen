//go:build !linux

package github

import (
	"context"
	"os/exec"
)

type pinnedGH struct{}

func pinGH(string) (*pinnedGH, error)                          { return nil, &Error{Code: "GH_ISOLATION_UNAVAILABLE"} }
func (*pinnedGH) command(context.Context, ...string) *exec.Cmd { return nil }
func (*pinnedGH) close()                                       {}
