// Package doctor reports feature prerequisites without collecting data.
package doctor

import (
	"context"
	"errors"
	"runtime"

	"github.com/agentiswho/reportgen/internal/github"
	"github.com/agentiswho/reportgen/internal/workspace"
)

type Options struct {
	Path, Feature string
	probeVersion  func(context.Context) (github.Health, error)
	platform      string
}
type Check struct {
	ID         string `json:"id"`
	Status     string `json:"status"`
	Severity   string `json:"severity"`
	Message    string `json:"message"`
	Suggestion string `json:"suggestion,omitempty"`
}
type Report struct {
	Feature string  `json:"feature"`
	Status  string  `json:"status"`
	Checks  []Check `json:"checks"`
}

// Run keeps each check separate; unsupported product capabilities never become
// successful readiness. It does not initialize or recover workspace storage.
func Run(ctx context.Context, opts Options) (Report, error) {
	feature := opts.Feature
	if feature == "" {
		feature = "all"
	}
	switch feature {
	case "all", "collect", "query", "mcp", "pdf":
	default:
		return Report{}, errors.New("invalid feature")
	}
	r := Report{Feature: feature, Status: "ready", Checks: []Check{}}
	platform := runtime.GOOS
	if opts.platform != "" {
		platform = opts.platform
	}
	add := func(id, status, severity, message, suggestion string) {
		r.Checks = append(r.Checks, Check{ID: id, Status: status, Severity: severity, Message: message, Suggestion: suggestion})
		if status == "fail" || status == "unknown" && severity == "error" {
			r.Status = "not_ready"
		} else if (status == "warn" || status == "unknown" && severity == "warning") && r.Status == "ready" {
			r.Status = "ready_with_warnings"
		}
	}
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	cfg, cfgErr := workspace.Configuration(workspace.Options{Path: opts.Path})
	if cfgErr != nil {
		add("workspace_config", "fail", "error", "Workspace configuration is unavailable or invalid.", "Initialize the workspace or correct its configuration.")
		add("workspace_database", "unknown", "error", "Workspace database could not be checked.", "Resolve the configuration check first.")
	} else {
		add("workspace_config", "pass", "error", "Workspace configuration is valid.", "")
		_, err := workspace.Inspect(ctx, workspace.Options{Path: opts.Path})
		if err != nil {
			msg, hint := "Workspace database is unavailable or invalid.", "Check workspace storage and permissions."
			switch workspace.Code(err) {
			case "WORKSPACE_BUSY":
				msg, hint = "Workspace database is busy.", "Retry after the writer finishes."
			case "DATABASE_RECOVERY_REQUIRED":
				msg, hint = "A database journal is present and may require recovery.", "Open the workspace normally to let SQLite inspect the journal."
			case "MIGRATION_REQUIRED":
				msg, hint = "Workspace migration is required.", "Run workspace upgrade."
			case "MIGRATION_UNSUPPORTED":
				msg, hint = "Workspace schema is newer than this application.", "Use a compatible ReportGen version."
			case "WORKSPACE_PLATFORM_UNSUPPORTED":
				msg, hint = "Secure workspace storage is unavailable on this platform.", "Use a supported Linux environment."
			}
			add("workspace_database", "fail", "error", msg, hint)
		} else {
			add("workspace_database", "pass", "error", "Workspace database and identity are valid.", "")
		}
	}
	if feature == "all" || feature == "collect" {
		probe := github.ProbeVersion
		if opts.probeVersion != nil {
			probe = opts.probeVersion
		}
		health, probeErr := probe(ctx)
		if health.Capabilities["gh"] == github.Supported {
			add("github_cli", "pass", "error", "GitHub CLI version is supported.", "")
		} else {
			var ghErr *github.Error
			if health.Capabilities["gh"] == github.Unsupported || errors.As(probeErr, &ghErr) && ghErr.Code == "GH_NOT_FOUND" {
				add("github_cli", "fail", "error", "GitHub CLI is unavailable or unsupported.", "Install a supported gh version using its official instructions.")
			} else {
				add("github_cli", "unknown", "error", "GitHub CLI version could not be checked.", "Check the GitHub CLI installation and retry.")
			}
		}
		add("github_auth", "unknown", "error", "GitHub authentication was not checked.", "A non-mutating authentication check is not available.")
		add("github_scope", "unknown", "warning", "Repository and Project access have not been checked.", "Verify access when collection is available.")
		if platform == "linux" {
			add("collect_service", "pass", "error", "Issue and repository collection services are available.", "")
		} else {
			add("collect_service", "fail", "error", "Issue and repository collection services are unavailable on this platform.", "Use a supported Linux environment.")
		}
	}
	if feature == "all" || feature == "query" {
		if platform == "linux" {
			add("query_service", "pass", "error", "Issue and repository query services are available.", "")
		} else {
			add("query_service", "fail", "error", "Issue and repository query services are unavailable on this platform.", "Use a supported Linux environment.")
		}
		if cfgErr != nil {
			add("issue_query_scope", "unknown", "warning", "Issue query scope could not be checked.", "Resolve the configuration check first.")
		} else {
			source, _ := cfg.Config["source"].(map[string]any)
			repos, _ := source["repositories"].(map[string]any)
			include, _ := repos["include"].([]any)
			if len(include) == 0 {
				add("issue_query_scope", "warn", "warning", "No repository inclusion patterns are configured for issue queries.", "Configure source.repositories.include for the repositories to query.")
			} else {
				add("issue_query_scope", "pass", "warning", "Repository inclusion patterns are configured; exclusions still apply.", "")
			}
		}
	}
	if feature == "all" || feature == "mcp" {
		add("mcp_service", "fail", "error", "The MCP server is not implemented.", "Complete the MCP feature before running it.")
	}
	if feature == "all" {
		add("pdf_backend", "warn", "warning", "No PDF backend is configured.", "Install and configure the selected backend when available.")
	} else if feature == "pdf" {
		add("pdf_backend", "fail", "error", "No PDF backend is configured.", "Install and configure the selected backend when available.")
	}
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	return r, nil
}
