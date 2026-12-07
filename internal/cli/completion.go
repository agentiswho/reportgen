package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// complete handles Cobra's shell protocol without passing untrusted command
// lines to Cobra's completion logger, which can print or persist argument values.
// Candidates come from registered commands and flags; unsupported inputs result
// in no suggestions rather than echoing the input.
func complete(root *cobra.Command, args []string, out io.Writer) error {
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	if len(args) == 0 {
		_, err := fmt.Fprintln(out, ":4")
		return err
	}
	current := root
	var awaiting *pflag.Flag
	for _, word := range args[:len(args)-1] {
		if awaiting != nil {
			awaiting = nil
			continue
		}
		if strings.HasPrefix(word, "-") {
			name, _, hasValue := strings.Cut(word, "=")
			flag := completionFlag(current, name)
			if flag == nil {
				_, err := fmt.Fprintln(out, ":4")
				return err
			}
			if !hasValue && flag.NoOptDefVal == "" {
				awaiting = flag
			}
			continue
		}
		next := completionCommand(current, word)
		if next == nil {
			_, err := fmt.Fprintln(out, ":4")
			return err
		}
		current = next
	}
	prefix := args[len(args)-1]
	var candidates []string
	if awaiting != nil {
		candidates = completionValues(awaiting)
	} else if strings.HasPrefix(prefix, "-") {
		if name, value, ok := strings.Cut(prefix, "="); ok {
			if flag := completionFlag(current, name); flag != nil {
				for _, candidate := range completionValues(flag) {
					if strings.HasPrefix(candidate, value) {
						candidates = append(candidates, name+"="+candidate)
					}
				}
			}
			prefix = ""
		} else {
			current.InitDefaultHelpFlag()
			flags := func(flag *pflag.Flag) {
				if !flag.Hidden {
					candidates = append(candidates, "--"+flag.Name)
					if flag.Shorthand != "" {
						candidates = append(candidates, "-"+flag.Shorthand)
					}
				}
			}
			current.LocalNonPersistentFlags().VisitAll(flags)
			current.InheritedFlags().VisitAll(flags)
			current.PersistentFlags().VisitAll(flags)
		}
	} else {
		for _, cmd := range current.Commands() {
			if cmd.IsAvailableCommand() || cmd.Name() == "help" {
				candidates = append(candidates, cmd.Name())
			}
		}
	}
	for _, candidate := range candidates {
		if strings.HasPrefix(candidate, prefix) {
			if _, err := fmt.Fprintln(out, candidate); err != nil {
				return err
			}
		}
	}
	_, err := fmt.Fprintln(out, ":4") // ShellCompDirectiveNoFileComp.
	return err
}

func completionFlag(cmd *cobra.Command, name string) *pflag.Flag {
	cmd.InitDefaultHelpFlag()
	switch {
	case strings.HasPrefix(name, "--"):
		return cmd.Flags().Lookup(strings.TrimPrefix(name, "--"))
	case strings.HasPrefix(name, "-") && len(name) == 2:
		return cmd.Flags().ShorthandLookup(name[1:])
	default:
		return nil
	}
}

func completionCommand(cmd *cobra.Command, name string) *cobra.Command {
	for _, child := range cmd.Commands() {
		if child.Name() == name && (child.IsAvailableCommand() || name == "help") {
			return child
		}
	}
	return nil
}

func completionValues(flag *pflag.Flag) []string {
	if flag.Name == "format" {
		return []string{"text", "json"}
	}
	return nil
}

// completionCommandTree emits Cobra's shell integration with its optional
// command-line debug logger removed. Fail closed if a dependency update changes
// the expected template, so input values cannot silently enter a debug file.
func completionCommandTree(root *cobra.Command) *cobra.Command {
	command := &cobra.Command{
		Use: "completion", Short: "Generate shell completion scripts", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	for _, shell := range []string{"bash"} {
		shell := shell
		command.AddCommand(&cobra.Command{
			Use: shell, Short: "Generate the " + shell + " completion script", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				var buf strings.Builder
				var err error
				err = root.GenBashCompletionV2(&buf, true)
				if err != nil {
					return outputError{err}
				}
				script, err := removeCompletionDebug(shell, buf.String())
				if err != nil {
					return outputError{err}
				}
				script, err = secureBashCompletion(script)
				if err != nil {
					return outputError{err}
				}
				if _, err = io.WriteString(cmd.OutOrStdout(), script); err != nil {
					return outputError{err}
				}
				return nil
			},
		})
	}
	return command
}

// Cobra's Bash template constructs a shell command from completion words and
// evaluates it. Preserve the words as arguments instead, and reject template
// changes until the substitution has been reviewed again.
func secureBashCompletion(script string) (string, error) {
	replacements := [][2]string{
		{`requestComp="${words[0]} __complete ${args[*]}"`, `requestComp=("${words[0]}" __complete "${args[@]}")`},
		{`requestComp="${requestComp} ''"`, `requestComp+=("")`},
		{`# Use eval to handle any environment variables and such`, `# Pass completion words as data without shell evaluation.`},
		{`out=$(eval "${requestComp}" 2>/dev/null)`, `out=$("${requestComp[@]}" 2>/dev/null)`},
	}
	for _, replacement := range replacements {
		if strings.Count(script, replacement[0]) != 1 {
			return "", fmt.Errorf("unexpected bash completion template")
		}
		script = strings.Replace(script, replacement[0], replacement[1], 1)
	}
	return script, nil
}

func removeCompletionDebug(shell, script string) (string, error) {
	var start, end, replacement string
	switch shell {
	case "bash", "zsh":
		start, end, replacement = "__reportgen_debug()\n{\n", "\n}\n", "__reportgen_debug()\n{\n    :\n}\n"
	case "fish":
		start, end, replacement = "function __reportgen_debug\n", "\nend\n", "function __reportgen_debug\n    true\nend\n"
	case "powershell":
		start, end, replacement = "function __reportgen_debug {\n", "\n}\n", "function __reportgen_debug {\n}\n"
	default:
		return "", fmt.Errorf("unsupported completion shell")
	}
	begin := strings.Index(script, start)
	if begin < 0 {
		return "", fmt.Errorf("completion debug function missing")
	}
	suffix := script[begin+len(start):]
	finish := strings.Index(suffix, end)
	if finish < 0 {
		return "", fmt.Errorf("completion debug function incomplete")
	}
	script = script[:begin] + replacement + suffix[finish+len(end):]
	if strings.Contains(script, "BASH_COMP_DEBUG_FILE") || strings.Count(script, start) != 1 {
		return "", fmt.Errorf("unexpected completion debug template")
	}
	return script, nil
}
