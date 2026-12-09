package cli

import (
	"encoding/json"
	"errors"

	"github.com/agentiswho/reportgen/internal/components"
	"github.com/spf13/cobra"
)

func writeComponent(cmd *cobra.Command, format string, value any) error {
	if format != "json" && format != "text" {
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

func componentCommand(format *string) *cobra.Command {
	parent := &cobra.Command{Use: "component", Short: "Discover report component contracts", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() }}
	parent.AddCommand(&cobra.Command{Use: "list", Short: "List concise component summaries", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return writeComponent(cmd, *format, struct {
			Components []components.Summary `json:"components"`
		}{components.List()})
	}})
	parent.AddCommand(&cobra.Command{Use: "describe ID", Short: "Describe a component contract", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		d, err := components.Describe(args[0])
		if err != nil {
			return err
		}
		return writeComponent(cmd, *format, d)
	}})
	parent.AddCommand(&cobra.Command{Use: "schema ID", Short: "Show the properties JSON Schema", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		d, err := components.Describe(args[0])
		if err != nil {
			return err
		}
		return writeComponent(cmd, *format, d.PropertiesSchema)
	}})
	return parent
}
