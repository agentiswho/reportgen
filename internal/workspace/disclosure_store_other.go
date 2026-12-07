//go:build !linux

package workspace

import "context"

func QueryPolicyIssues(context.Context, Options, string, string, int) (PolicyIssueDataset, error) {
	return PolicyIssueDataset{}, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
