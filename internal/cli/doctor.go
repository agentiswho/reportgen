package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/agentiswho/reportgen/internal/doctor"
	"github.com/spf13/cobra"
)

type doctorNotReady struct{}

func (doctorNotReady) Error() string { return "requested feature is not ready" }

func doctorCommand(format *string) *cobra.Command {
	var path, feature string
	cmd := &cobra.Command{Use: "doctor", Short: "Diagnose feature prerequisites", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if *format != "text" && *format != "json" {
			return errors.New("unsupported format")
		}
		result, err := doctor.Run(cmd.Context(), doctor.Options{Path: path, Feature: feature})
		if err != nil {
			return err
		}
		if *format == "json" {
			if err := json.NewEncoder(cmd.OutOrStdout()).Encode(result); err != nil {
				return outputError{err}
			}
		} else {
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Feature: %s\n", result.Feature); err != nil {
				return outputError{err}
			}
			for _, check := range result.Checks {
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "[%s] [%s] %s: %s\n", strings.ToUpper(check.Status), strings.ToUpper(check.Severity), check.ID, check.Message); err != nil {
					return outputError{err}
				}
				if check.Suggestion != "" {
					if _, err := fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", check.Suggestion); err != nil {
						return outputError{err}
					}
				}
			}
			if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Status: %s\n", result.Status); err != nil {
				return outputError{err}
			}
		}
		if result.Status == "not_ready" {
			return doctorNotReady{}
		}
		return nil
	}}
	cmd.Flags().StringVar(&path, "workspace", ".", "Workspace directory")
	cmd.Flags().StringVar(&feature, "feature", "all", "Feature: all, collect, query, mcp or pdf")
	return cmd
}
