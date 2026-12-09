// Package cli contains the command-line adapter. Future product operations
// delegate to shared application services used by CLI and MCP.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/agentiswho/reportgen/internal/components"
	"github.com/agentiswho/reportgen/internal/version"
	"github.com/spf13/cobra"
)

type outputError struct{ err error }

func (e outputError) Error() string { return "could not write output" }
func (e outputError) Unwrap() error { return e.err }

// trackedWriter catches failures that generated Cobra help may otherwise discard.
type trackedWriter struct {
	writer io.Writer
	err    error
}

func (w *trackedWriter) Write(p []byte) (int, error) {
	n, err := w.writer.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	if err != nil && w.err == nil {
		w.err = err
	}
	return n, err
}

// Execute runs the CLI. Errors use fixed messages so untrusted arguments and
// underlying errors cannot leak secrets to logs.
func Execute(ctx context.Context, args []string, out, errout io.Writer) int {
	var format string
	root := &cobra.Command{
		Use: "reportgen", Short: "GitHub-native project intelligence and reporting",
		SilenceErrors: true, SilenceUsage: true,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := cmd.Help(); err != nil {
				return outputError{err}
			}
			return nil
		},
	}
	output := &trackedWriter{writer: out}
	root.SetOut(output)
	root.SetErr(errout)
	root.SetArgs(args)
	root.PersistentFlags().StringVar(&format, "format", "text", "Output format: text or json")
	root.AddCommand(completionCommandTree(root))
	root.AddCommand(configCommand(&format))
	root.AddCommand(componentCommand(&format))
	root.AddCommand(initCommand(&format), workspaceCommand(&format), collectCommand(&format), queryCommand(&format))
	root.AddCommand(&cobra.Command{
		Use: "version", Short: "Show build and runtime information", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			info := version.Current()
			switch format {
			case "json":
				if err := json.NewEncoder(cmd.OutOrStdout()).Encode(info); err != nil {
					return outputError{err}
				}
			case "text":
				commit := "unavailable"
				if info.Commit != nil {
					commit = *info.Commit
				}
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Version: %s\nCommit: %s\nGo: %s\nDatabase schema: not supported\nTemplate schemas: not supported\n", info.Version, commit, info.GoVersion); err != nil {
					return outputError{err}
				}
			default:
				return errors.New("unsupported format")
			}
			return nil
		},
	})
	err := ctx.Err()
	if err == nil {
		completionIndex := -1
		for i, arg := range args {
			if arg == cobra.ShellCompRequestCmd || arg == cobra.ShellCompNoDescRequestCmd {
				completionIndex = i
				break
			}
		}
		switch completionIndex {
		case 0:
			if writeErr := complete(root, args[1:], output); writeErr != nil {
				err = outputError{writeErr}
			}
		case -1:
			err = root.ExecuteContext(ctx)
		default:
			// Cobra recognizes completion after global flags, but its debug
			// logger can disclose those arguments. Generated shell scripts
			// invoke the completion command first, so reject this variant.
			err = errors.New("invalid completion request")
		}
	}
	if output.err != nil {
		err = outputError{output.err}
	}
	if err == nil {
		return 0
	}
	logger := slog.New(slog.NewJSONHandler(errout, nil))
	var writeErr outputError
	if errors.As(err, &writeErr) {
		logger.Error("could not write output", "code", "OUTPUT_ERROR")
		return 1
	}
	if errors.Is(err, context.Canceled) {
		logger.Error("operation canceled", "code", "CANCELED")
		return 130
	}
	if errors.Is(err, components.ErrUnknownComponent) {
		logger.Error("component is unavailable", "code", "COMPONENT_NOT_FOUND")
		return 2
	}
	if errors.Is(err, components.ErrSchemaUnavailable) {
		logger.Error("component schema is unavailable", "code", "COMPONENT_SCHEMA_ERROR")
		return 1
	}
	if errors.Is(err, context.DeadlineExceeded) {
		logger.Error("operation deadline exceeded", "code", "DEADLINE_EXCEEDED")
		return 1
	}
	var invalid configError
	if errors.As(err, &invalid) {
		logger.Error("configuration is invalid", "code", "CONFIG_INVALID")
		return 2
	}
	var collectErr collectionError
	var partial partialCollectionError
	if errors.As(err, &partial) {
		logger.Error("collection may be incomplete", "code", "SOURCE_PARTIAL")
		return 7
	}
	if errors.As(err, &collectErr) {
		logger.Error("issue collection failed", "code", collectErr.code)
		return 1
	}
	var workspaceErr workspaceError
	if errors.As(err, &workspaceErr) {
		code, message, exit := workspaceErr.details()
		logger.Error(message, "code", code)
		return exit
	}
	logger.Error("invalid command or arguments; see help", "code", "INVALID_ARGUMENT")
	return 2
}
