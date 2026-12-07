package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/agentiswho/reportgen/internal/config"
	"github.com/spf13/cobra"
)

type configError struct{}

func (configError) Error() string { return "configuration is invalid" }

func configCommand(format *string) *cobra.Command {
	var globalPath, workspacePath, workspaceName, sourceHost string
	var allowExternal, allowRemote, includePrivate bool
	parent := &cobra.Command{
		Use: "config", Short: "Inspect and validate configuration", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	flags := parent.PersistentFlags()
	flags.StringVar(&globalPath, "global", "", "Global configuration file")
	flags.StringVar(&workspacePath, "file", "", "Workspace configuration file")
	flags.StringVar(&workspaceName, "workspace-name", "", "Override workspace name")
	flags.StringVar(&sourceHost, "source-host", "", "Override GitHub host")
	flags.BoolVar(&allowExternal, "allow-external-paths", false, "Allow external paths when policy permits")
	flags.BoolVar(&allowRemote, "allow-remote-assets", false, "Allow remote assets when policy permits")
	flags.BoolVar(&includePrivate, "include-private-comments", false, "Include private comments when policy permits")
	validFormat := func() bool { return *format == "text" || *format == "json" }
	write := func(cmd *cobra.Command, value any) error {
		enc := json.NewEncoder(cmd.OutOrStdout())
		if *format == "text" {
			enc.SetIndent("", "  ")
		}
		if err := enc.Encode(value); err != nil {
			return outputError{err}
		}
		return nil
	}
	load := func() config.Result {
		global := globalPath
		if !flags.Changed("global") {
			if dir, err := os.UserConfigDir(); err == nil {
				global = filepath.Join(dir, "reportgen", "reportgen.yaml")
			}
		}
		workspace := workspacePath
		if !flags.Changed("file") {
			if value, ok := os.LookupEnv("REPORTGEN_CONFIG"); ok {
				workspace = value
			} else {
				workspace = "reportgen.yaml"
			}
		}
		env := map[string]string{}
		for _, key := range []string{"REPORTGEN_WORKSPACE_NAME", "REPORTGEN_SOURCE_HOST", "REPORTGEN_ALLOW_EXTERNAL_PATHS", "REPORTGEN_ALLOW_REMOTE_ASSETS", "REPORTGEN_INCLUDE_PRIVATE_COMMENTS"} {
			if value, ok := os.LookupEnv(key); ok {
				env[key] = value
			}
		}
		overrides := map[string]any{}
		set := func(section, key string, value any) {
			m, _ := overrides[section].(map[string]any)
			if m == nil {
				m = map[string]any{}
				overrides[section] = m
			}
			m[key] = value
		}
		if flags.Changed("workspace-name") {
			set("workspace", "name", workspaceName)
		}
		if flags.Changed("source-host") {
			set("source", "host", sourceHost)
		}
		if flags.Changed("allow-external-paths") {
			set("security", "allow_external_paths", allowExternal)
		}
		if flags.Changed("allow-remote-assets") {
			set("security", "allow_remote_assets", allowRemote)
		}
		if flags.Changed("include-private-comments") {
			set("security", "include_private_comments", includePrivate)
		}
		_, envConfig := os.LookupEnv("REPORTGEN_CONFIG")
		return config.Load(config.Options{GlobalPath: global, WorkspacePath: workspace, GlobalRequired: flags.Changed("global"), WorkspaceRequired: flags.Changed("file") || envConfig, Environment: env, Overrides: overrides})
	}
	parent.AddCommand(&cobra.Command{Use: "schema", Short: "Show the supported JSON Schema", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if !validFormat() {
			return errors.New("unsupported format")
		}
		var value any
		if err := json.Unmarshal(config.Schema(), &value); err != nil {
			return configError{}
		}
		return write(cmd, value)
	}})
	parent.AddCommand(&cobra.Command{Use: "validate", Short: "Validate effective configuration", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if !validFormat() {
			return errors.New("unsupported format")
		}
		result := load()
		result.Config = nil
		if err := write(cmd, result); err != nil {
			return err
		}
		if !result.Valid {
			return configError{}
		}
		return nil
	}})
	parent.AddCommand(&cobra.Command{Use: "show", Short: "Show effective configuration", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if !validFormat() {
			return errors.New("unsupported format")
		}
		result := load()
		if !result.Valid {
			if err := write(cmd, result); err != nil {
				return err
			}
			return configError{}
		}
		return write(cmd, config.Redacted(result.Config))
	}})
	return parent
}
