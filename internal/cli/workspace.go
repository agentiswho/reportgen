package cli

import (
	"encoding/json"
	"errors"

	"github.com/agentiswho/reportgen/internal/workspace"
	"github.com/spf13/cobra"
)

type workspaceError struct{ err error }

func (e workspaceError) Error() string { return "workspace operation failed" }

func (e workspaceError) details() (string, string, int) {
	code := workspace.Code(e.err)
	switch code {
	case "WORKSPACE_BUSY":
		return code, "workspace is busy; retry after the current writer finishes", 10
	case "CANCELED":
		return code, "workspace operation canceled", 130
	case "CONFIG_INVALID", "PATH_NOT_ALLOWED", "WORKSPACE_CONFIG_CONFLICT":
		return code, "workspace configuration or path is invalid", 2
	case "WORKSPACE_EXISTS":
		return code, "workspace already exists and was not changed", 1
	case "QUERY_LIMIT":
		return code, "query result exceeds the size limit; reduce the requested limit", 1
	case "POLICY_DENIED":
		return code, "configured disclosure policy denies this operation", 1
	case "POLICY_VISIBILITY_UNKNOWN":
		return code, "repository visibility is unavailable for this retained snapshot", 1
	case "DISCLOSURE_ENFORCEMENT_UNAVAILABLE":
		return code, "configured disclosure policy cannot yet be enforced for data operations", 1
	case "WORKSPACE_PLATFORM_UNSUPPORTED":
		return code, "secure workspace storage is unavailable on this platform", 1
	default:
		return code, "workspace operation failed; existing data was not reset", 1
	}
}

func writeWorkspace(cmd *cobra.Command, format string, value workspace.Info) error {
	enc := json.NewEncoder(cmd.OutOrStdout())
	if format == "text" {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(value); err != nil {
		return outputError{err}
	}
	return nil
}

func initCommand(format *string) *cobra.Command {
	var opts workspace.Options
	cmd := &cobra.Command{Use: "init", Short: "Initialize a local workspace", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if *format != "text" && *format != "json" {
			return errors.New("unsupported format")
		}
		result, err := workspace.Initialize(cmd.Context(), opts)
		if err != nil {
			return workspaceError{err}
		}
		return writeWorkspace(cmd, *format, result)
	}}
	cmd.Flags().StringVar(&opts.Path, "workspace", ".", "Workspace directory")
	cmd.Flags().StringVar(&opts.Owner, "owner", "", "GitHub owner")
	cmd.Flags().StringVar(&opts.OwnerType, "owner-type", "", "Owner type: user or organization")
	cmd.Flags().StringVar(&opts.Host, "host", "", "GitHub hostname")
	cmd.Flags().StringArrayVar(&opts.Repositories, "repo", nil, "Included repository or pattern (repeatable)")
	cmd.Flags().IntSliceVar(&opts.Projects, "project", nil, "Project number (repeatable)")
	return cmd
}

func workspaceCommand(format *string) *cobra.Command {
	var path string
	parent := &cobra.Command{Use: "workspace", Short: "Inspect the local workspace", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	parent.PersistentFlags().StringVar(&path, "workspace", ".", "Workspace directory")
	parent.AddCommand(&cobra.Command{Use: "show", Short: "Show workspace identity", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if *format != "text" && *format != "json" {
			return errors.New("unsupported format")
		}
		result, err := workspace.Show(cmd.Context(), workspace.Options{Path: path})
		if err != nil {
			return workspaceError{err}
		}
		return writeWorkspace(cmd, *format, result)
	}})
	parent.AddCommand(&cobra.Command{Use: "upgrade", Short: "Upgrade a local workspace", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if *format != "text" && *format != "json" {
			return errors.New("unsupported format")
		}
		result, err := workspace.Upgrade(cmd.Context(), workspace.Options{Path: path})
		if err != nil {
			return workspaceError{err}
		}
		return writeWorkspace(cmd, *format, result)
	}})
	return parent
}
