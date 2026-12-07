package cli

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/agentiswho/reportgen/internal/github"
	"github.com/agentiswho/reportgen/internal/issues"
	"github.com/agentiswho/reportgen/internal/pullrequests"
	"github.com/agentiswho/reportgen/internal/repositories"
	"github.com/agentiswho/reportgen/internal/workspace"
	"github.com/spf13/cobra"
)

type collectionError struct{ code string }
type partialCollectionError struct{}

func (partialCollectionError) Error() string { return "collection is partial" }

func (e collectionError) Error() string { return "collection failed" }
func writeIssueResult(cmd *cobra.Command, format string, value any) error {
	if format != "text" && format != "json" {
		return errors.New("unsupported format")
	}
	enc := json.NewEncoder(cmd.OutOrStdout())
	if format == "text" {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(value); err != nil {
		return outputError{err}
	}
	return nil
}
func collectCommand(format *string) *cobra.Command {
	var dir, repo, resource string
	var dryRun bool
	cmd := &cobra.Command{Use: "collect", Short: "Collect issues from one configured repository", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if *format != "text" && *format != "json" {
			return errors.New("unsupported format")
		}
		opts := workspace.Options{Path: dir}
		if resource == "repositories" {
			if repo != "" {
				return errors.New("repository selection is not used for discovery")
			}
			return collectRepositories(cmd, opts, dryRun, *format)
		}
		if resource == "pull_requests" && !dryRun {
			return collectPullRequests(cmd, opts, repo, *format)
		}
		if resource != "issues" || dryRun {
			return errors.New("unsupported collection selection")
		}
		settings, err := workspace.IssueCollectionSettings(cmd.Context(), opts, repo)
		if err != nil {
			return workspaceError{err}
		}
		client, err := github.New(github.Config{Host: settings.Host, Owner: settings.Owner, OwnerType: settings.OwnerType, Include: settings.Include, Exclude: settings.Exclude})
		if err != nil {
			return collectionError{"GH_SCOPE_INVALID"}
		}
		opts.ExpectedWorkspaceID = settings.WorkspaceID
		health, err := client.Check(cmd.Context())
		if err != nil {
			return collectionError{githubCode(err)}
		}
		opts.Principal = &workspace.Principal{Host: settings.Host, ID: health.PrincipalID}
		settings, err = workspace.IssueCollectionSettings(cmd.Context(), opts, repo)
		if err != nil {
			return workspaceError{err}
		}
		observed := time.Now().UTC()
		snapshot, err := issues.CollectVerified(cmd.Context(), client, issues.Scope{Host: settings.Host, Owner: settings.Owner, Repository: repo, IncludeBodies: settings.IncludeBodies, TypeFallback: settings.TypeFallback}, health.PrincipalID)
		if err != nil {
			var sourceErr *issues.Error
			if errors.As(err, &sourceErr) {
				return collectionError{sourceErr.Code}
			}
			return collectionError{githubCode(err)}
		}
		result, err := workspace.SaveIssues(cmd.Context(), opts, snapshot, observed)
		if err != nil {
			return workspaceError{err}
		}
		return writeIssueResult(cmd, *format, result)
	}}
	cmd.Flags().StringVar(&dir, "workspace", ".", "Workspace directory")
	cmd.Flags().StringVar(&repo, "repo", "", "Configured repository name")
	cmd.Flags().StringVar(&resource, "resource", "issues", "Resource to collect: issues, repositories or pull_requests")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview repository discovery without changing the workspace database")
	return cmd
}
func collectRepositories(cmd *cobra.Command, opts workspace.Options, dryRun bool, format string) error {
	settings, err := workspace.RepositoryCollectionSettings(cmd.Context(), opts, dryRun)
	if err != nil {
		return workspaceError{err}
	}
	client, err := github.New(github.Config{Host: settings.Host, Owner: settings.Owner, OwnerType: settings.OwnerType, Include: settings.Include, Exclude: settings.Exclude})
	if err != nil {
		return collectionError{"GH_SCOPE_INVALID"}
	}
	opts.ExpectedWorkspaceID = settings.WorkspaceID
	health, err := client.Check(cmd.Context())
	if err != nil {
		return collectionError{githubCode(err)}
	}
	opts.Principal = &workspace.Principal{Host: settings.Host, ID: health.PrincipalID}
	settings, err = workspace.RepositoryCollectionSettings(cmd.Context(), opts, dryRun)
	if err != nil {
		return workspaceError{err}
	}
	observed := time.Now().UTC()
	snapshot, err := repositories.Collect(cmd.Context(), client, repositories.Scope{Host: settings.Host, Owner: settings.Owner, OwnerType: settings.OwnerType, OwnerID: settings.OwnerID, Include: settings.Include, Exclude: settings.Exclude}, health.PrincipalID)
	if err != nil {
		var sourceErr *repositories.Error
		if errors.As(err, &sourceErr) {
			return collectionError{sourceErr.Code}
		}
		return collectionError{githubCode(err)}
	}
	if dryRun {
		err = workspace.WithRepositoryPreviewScope(cmd.Context(), opts, snapshot.OwnerID, func() error {
			return writeIssueResult(cmd, format, struct {
				DryRun      bool                  `json:"dry_run"`
				Status      string                `json:"status"`
				WorkspaceID string                `json:"workspace_id"`
				Data        repositories.Snapshot `json:"data"`
			}{true, "complete", settings.WorkspaceID, snapshot})
		})
		if err != nil {
			var output outputError
			if errors.As(err, &output) {
				return err
			}
			return workspaceError{err}
		}
		return nil
	}
	result, err := workspace.SaveRepositories(cmd.Context(), opts, snapshot, observed)
	if err != nil {
		return workspaceError{err}
	}
	return writeIssueResult(cmd, format, result)
}
func collectPullRequests(cmd *cobra.Command, opts workspace.Options, repo, format string) error {
	settings, err := workspace.IssueCollectionSettings(cmd.Context(), opts, repo)
	if err != nil {
		return workspaceError{err}
	}
	client, err := github.New(github.Config{Host: settings.Host, Owner: settings.Owner, OwnerType: settings.OwnerType, Include: settings.Include, Exclude: settings.Exclude})
	if err != nil {
		return collectionError{"GH_SCOPE_INVALID"}
	}
	opts.ExpectedWorkspaceID = settings.WorkspaceID
	health, err := client.Check(cmd.Context())
	if err != nil {
		return collectionError{githubCode(err)}
	}
	opts.Principal = &workspace.Principal{Host: settings.Host, ID: health.PrincipalID}
	settings, err = workspace.IssueCollectionSettings(cmd.Context(), opts, repo)
	if err != nil {
		return workspaceError{err}
	}
	observed := time.Now().UTC()
	snapshot, err := pullrequests.Collect(cmd.Context(), client, pullrequests.Scope{Host: settings.Host, Owner: settings.Owner, Repository: repo, Include: settings.Include, Exclude: settings.Exclude}, health.PrincipalID)
	if err != nil {
		var sourceErr *pullrequests.Error
		if errors.As(err, &sourceErr) {
			return collectionError{sourceErr.Code}
		}
		return collectionError{githubCode(err)}
	}
	result, err := workspace.SavePullRequests(cmd.Context(), opts, snapshot, observed)
	if err != nil {
		return workspaceError{err}
	}
	if err = writeIssueResult(cmd, format, result); err != nil {
		return err
	}
	if result.Status == "partial" {
		return partialCollectionError{}
	}
	return nil
}
func queryCommand(format *string) *cobra.Command {
	var dir, repo, snapshot string
	var limit int
	parent := &cobra.Command{Use: "query", Short: "Query locally collected data"}
	cmd := &cobra.Command{Use: "issues", Short: "Query an issue snapshot", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if *format != "json" && *format != "text" {
			return errors.New("unsupported format")
		}
		result, err := workspace.QueryIssues(cmd.Context(), workspace.Options{Path: dir}, repo, snapshot, limit)
		if err != nil {
			return workspaceError{err}
		}
		return writeIssueResult(cmd, *format, result)
	}}
	cmd.Flags().StringVar(&dir, "workspace", ".", "Workspace directory")
	cmd.Flags().StringVar(&repo, "repo", "", "Configured repository name")
	cmd.Flags().StringVar(&snapshot, "snapshot", "", "Snapshot identifier (defaults to latest)")
	cmd.Flags().IntVar(&limit, "limit", 100, "Maximum issues (1–500)")
	parent.AddCommand(cmd)
	var repoDir, runID string
	var repoLimit int
	repoCmd := &cobra.Command{Use: "repositories", Short: "Query a local repository discovery", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if *format != "json" && *format != "text" {
			return errors.New("unsupported format")
		}
		result, err := workspace.QueryRepositories(cmd.Context(), workspace.Options{Path: repoDir}, runID, repoLimit)
		if err != nil {
			return workspaceError{err}
		}
		return writeIssueResult(cmd, *format, result)
	}}
	repoCmd.Flags().StringVar(&repoDir, "workspace", ".", "Workspace directory")
	repoCmd.Flags().StringVar(&runID, "run", "", "Retained discovery run (defaults to latest)")
	repoCmd.Flags().IntVar(&repoLimit, "limit", 100, "Maximum repositories (1–500)")
	parent.AddCommand(repoCmd)
	var prDir, prRepo, prSnapshot string
	var prLimit int
	prCmd := &cobra.Command{Use: "pull-requests", Short: "Query a local pull-request snapshot", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if *format != "json" && *format != "text" {
			return errors.New("unsupported format")
		}
		result, err := workspace.QueryPullRequests(cmd.Context(), workspace.Options{Path: prDir}, prRepo, prSnapshot, prLimit)
		if err != nil {
			return workspaceError{err}
		}
		return writeIssueResult(cmd, *format, result)
	}}
	prCmd.Flags().StringVar(&prDir, "workspace", ".", "Workspace directory")
	prCmd.Flags().StringVar(&prRepo, "repo", "", "Configured repository name")
	prCmd.Flags().StringVar(&prSnapshot, "snapshot", "", "Retained snapshot (defaults to latest)")
	prCmd.Flags().IntVar(&prLimit, "limit", 100, "Maximum pull requests (1–500)")
	parent.AddCommand(prCmd)
	return parent
}
func githubCode(err error) string {
	var e *github.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return "GH_REQUEST_FAILED"
}
