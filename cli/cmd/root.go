package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/sandrolain/sdt/cli/utils"
	"github.com/sandrolain/sdt/internal/logging"
	"github.com/sandrolain/sdt/internal/progress"
	"github.com/sandrolain/sdt/internal/projectconfig"
	"github.com/sandrolain/sdt/internal/usage"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

// getFormat returns the value of the global --format flag (default "text").
func getFormat(cmd *cobra.Command) string {
	if cmd != nil {
		if f := cmd.Root().PersistentFlags().Lookup("format"); f != nil {
			v, err := cmd.Root().PersistentFlags().GetString("format")
			if err == nil {
				return v
			}
		}
	}
	return formatText
}

// getPersistentBool returns the value of a root persistent bool flag, or false
// when the flag is not defined on the root command.
func getPersistentBool(cmd *cobra.Command, name string) bool {
	if cmd == nil {
		return false
	}
	pf := cmd.Root().PersistentFlags()
	if f := pf.Lookup(name); f != nil {
		if v, err := pf.GetBool(name); err == nil {
			return v
		}
	}
	return false
}

// getPersistentString returns the value of a root persistent string flag, or
// def when the flag is not defined on the root command.
func getPersistentString(cmd *cobra.Command, name, def string) string {
	if cmd == nil {
		return def
	}
	pf := cmd.Root().PersistentFlags()
	if f := pf.Lookup(name); f != nil {
		if v, err := pf.GetString(name); err == nil {
			return v
		}
	}
	return def
}

const logo = `
                             dddddddd
                             d::::::d        tttt
                             d::::::d     ttt:::t
                             d::::::d     t:::::t
                             d:::::d      t:::::t
    ssssssssss       ddddddddd:::::dttttttt:::::ttttttt
  ss::::::::::s    dd::::::::::::::dt:::::::::::::::::t
ss:::::::::::::s  d::::::::::::::::dt:::::::::::::::::t
s::::::ssss:::::sd:::::::ddddd:::::dtttttt:::::::tttttt
 s:::::s  ssssss d::::::d    d:::::d      t:::::t
   s::::::s      d:::::d     d:::::d      t:::::t
      s::::::s   d:::::d     d:::::d      t:::::t
ssssss   s:::::s d:::::d     d:::::d      t:::::t    tttttt
s:::::ssss::::::sd::::::ddddd::::::dd     t::::::tttt:::::t
s::::::::::::::s  d:::::::::::::::::d     tt::::::::::::::t
 s:::::::::::ss    d:::::::::ddd::::d       tt:::::::::::tt
  sssssssssss       ddddddddd   ddddd         ttttttttttt

`

// rootCmd represents the base command when called without any subcommands
var rootCmd = &cobra.Command{
	Use:   "sdt",
	Short: "Smart Developer Tools",
	Long:  logo + `Smart Developer Tools is a collection of CLI utilities for developers` + exitVocabulary,
	// installLogger runs after flag parsing and before the command body, so
	// every command logs through the same handler. initProjectEnv then loads a
	// project-root .env so commands can read project credentials (never
	// overriding a value already present in the shell environment).
	// startProgress opens the one narration channel a command may write ticks
	// to, so a --progress value is rejected before any work runs.
	PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
		// Cobra retains command contexts between executions. Forget any saved
		// directory before a run that might not change directories at all.
		if cmdCtx := cmd.Context(); cmdCtx != nil && cmdCtx.Value(projectWorkingDirKey{}) != nil {
			cmd.SetContext(context.WithValue(cmdCtx, projectWorkingDirKey{}, nil))
		}
		command := invokedCommand(cmd)
		if !projectconfig.IsExempt(command, "init", "config init", "schema", "version", "manifest", "completion") {
			projectRoot, err := resolveProjectRoot(cmd)
			if err != nil {
				return err
			}
			if isKnowledgeProjectCommand(command) {
				cwd, cwdErr := os.Getwd()
				if cwdErr != nil {
					return cwdErr
				}
				if cwd != projectRoot {
					if chdirErr := os.Chdir(projectRoot); chdirErr != nil {
						return fmt.Errorf("enter project root %s: %w", projectRoot, chdirErr)
					}
					cmdCtx := cmd.Context()
					if cmdCtx == nil {
						cmdCtx = context.Background()
					}
					cmd.SetContext(context.WithValue(cmdCtx, projectWorkingDirKey{}, cwd))
				}
			}
		}
		installLogger(cmd)
		initProjectEnv(cmd)
		return startProgress(cmd)
	},
	PersistentPostRunE: func(cmd *cobra.Command, _ []string) error {
		cmdCtx := cmd.Context()
		if cmdCtx == nil {
			return nil
		}
		cwd, ok := cmdCtx.Value(projectWorkingDirKey{}).(string)
		if !ok || cwd == "" {
			return nil
		}
		if err := os.Chdir(cwd); err != nil {
			return fmt.Errorf("restore working directory %s: %w", cwd, err)
		}
		return nil
	},
}

type projectWorkingDirKey struct{}

func resolveProjectRoot(cmd *cobra.Command) (string, error) {
	if cmd != nil {
		if root := cmd.Root(); root != nil && root.Context() != nil {
			if deps, ok := root.Context().Value(knowledgeDependenciesKey{}).(KnowledgeDependencies); ok && deps.ResolveProjectRoot != nil {
				return deps.ResolveProjectRoot()
			}
		}
	}
	return projectconfig.ResolveRoot("")
}

func isKnowledgeProjectCommand(command string) bool {
	parts := strings.Fields(command)
	if len(parts) == 0 {
		return false
	}
	switch parts[0] {
	case commandLearn, "material", ctxTypeResearch, commandSearch:
		return true
	case gitIgnoreModeContext:
		return len(parts) > 1 && (parts[1] == ctxTypeWiki || parts[1] == "ingest" || parts[1] == commandSearch)
	default:
		return false
	}
}

func init() {
	rootCmd.SetHelpFunc(func(cmd *cobra.Command, _ []string) {
		configureCommandGroups(cmd.Root())
		cmd.Print(cmd.UsageString())
	})
	pf := rootCmd.PersistentFlags()
	pf.String("input", "", "Input String")
	pf.BytesBase64("inb64", []byte{}, "Input Base 64")
	pf.String("file", "", "Input File")
	pf.String("format", "text", "Output format: text|json|yaml")
	pf.String("progress", "auto", "Progress narration on stderr: auto|human|json|none")
	pf.Bool("quiet", false, "Suppress informational messages, only output result")
	pf.Bool("no-color", false, "Disable ANSI color codes")
	pf.Bool("no-env", false, "Do not load a project-root .env file")
	pf.String("log-format", "text", "Log format: text|json")
	// Install a plain logger up front so errors raised before flag parsing
	// (an unknown flag, for instance) render like every other log line.
	installLogger(rootCmd)
}

// exitVocabulary is the one place the exit codes are defined. A command whose
// outcome is not simply success or failure points here instead of restating it,
// so a caller has one text to read and the codes cannot drift per command.
const exitVocabulary = `

Exit codes:
  0  the command did its work
  1  the command failed; nothing usable was produced (a usage error reports 1 too,
     so a script keyed on 1 keeps working)
  2  a command with its own verdict scale reports 2 for its error case: the wiki
     lint and the wiki commands already do, and their warnings stay 1
  3  partial success: some items worked, some did not, and the result is usable
     (crawldown with at least one page written and at least one failed)
  4  a decision or a verdict is required from the caller, not a repair of the
     command: it prints what it needs (context close refused for unfinished work
     prints the open items and the two commands that resolve them; learn answer
     reports "cannot grade")`

// installLogger wires the shared logger to the command error stream, keeping
// stdout as the result channel. Colour is decided by internal/logging: only on
// a terminal, and never with --no-color or NO_COLOR set. --quiet raises the
// level to Warn.
func installLogger(cmd *cobra.Command) {
	format := getPersistentString(cmd, "log-format", "text")
	switch format {
	case "text", "json":
	default:
		exitWithError(cmd, fmt.Errorf("invalid --log-format %q: use text or json", format))
		return
	}

	level := slog.LevelInfo
	if getPersistentBool(cmd, "quiet") {
		level = slog.LevelWarn
	}

	logging.Setup(logging.Options{
		Writer:  cmd.ErrOrStderr(),
		Level:   level,
		NoColor: getPersistentBool(cmd, "no-color"),
		JSON:    format == "json",
		Time:    false,
	})
}

func Execute() {
	loadFileConfig()
	executeRoot(rootCmd)
}

// ExecuteKnowledge runs the standalone knowledge surface through the same
// configuration, diagnostics and progress protocol as the sdt root.
func ExecuteKnowledge() {
	loadFileConfig()
	executeRoot(NewKnowledgeRoot(KnowledgeDependencies{
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
		ResolveProjectRoot: func() (string, error) { return projectconfig.ResolveRoot("") },
	}))
}

func executeRoot(root *cobra.Command) {
	// Cobra prints its own error line and the usage block before returning; the
	// shared reporter prints it again. Silencing cobra keeps one report per
	// failure — the enriched unknown-command message below included.
	root.SilenceErrors = true
	root.SilenceUsage = true
	exitWithError(root, runAndFinish(root))
}

// runAndFinish executes cmd and closes the progress reporter, so a successful
// run and a failed one both end with exactly one sdt-done line. A failing
// command reaches exitWithError, which closes the same reporter itself; Finish
// is idempotent, so neither path can print the line twice.
func runAndFinish(root *cobra.Command) error {
	err := commandDiagnostic(root, root.Execute())
	if err == nil {
		finishProgress(true, 0, "done")
	}
	return err
}

// commandDiagnostic turns a raw execution error into the report a caller can act
// on. An unknown command is the failure an agent makes most often — a mistyped
// or half-remembered verb — so it names the executable that was actually
// invoked (a copied or renamed binary does not answer as `sdt`) and the nearest
// subcommands, instead of leaving the caller to guess which binary answered.
func commandDiagnostic(root *cobra.Command, err error) error {
	if err == nil {
		return nil
	}
	const unknownPrefix = "unknown command"
	if !strings.HasPrefix(err.Error(), unknownPrefix) {
		return err
	}
	name := invokedName(root)
	// Cobra reports `unknown command "<typed tokens>" for "<command path>"`,
	// where the typed tokens may span a subcommand path ("context lint --limit").
	// Walk the path: every token that resolves descends into its command, and the
	// first one that does not is what the caller got wrong — so the suggestion
	// list comes from the command whose subcommand was missing, not from the
	// root, where a subcommand near-miss is invisible.
	_, rest, _ := strings.Cut(err.Error(), unknownPrefix+" \"")
	quoted, afterArg, ok := strings.Cut(rest, "\"")
	if !ok {
		return err
	}
	target, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(afterArg), "for \""), "\"")
	cur := commandAt(root, target)
	for _, tok := range strings.Fields(quoted) {
		sub := findSubcommand(cur, tok)
		if sub == nil {
			return missingTokenReport(name, cur, tok)
		}
		cur = sub
	}
	return err
}

// missingTokenReport renders the diagnostic for a token no subcommand claims. A
// token that looks like a flag is a flag problem, not a command one: cobra folds
// both into "unknown command", and repeating that wording for `--limit` would
// send the caller looking for a verb that was never missing.
func missingTokenReport(exe string, parent *cobra.Command, tok string) error {
	if strings.HasPrefix(tok, "-") {
		return fmt.Errorf("unexpected flag %q for %s; run '%s --help' for its flags", tok, parent.CommandPath(), exe)
	}
	return unknownCommandError(exe, tok, suggestionsFor(parent, tok))
}

// findSubcommand returns the subcommand of parent matching name or one of its
// aliases, or nil.
func findSubcommand(parent *cobra.Command, name string) *cobra.Command {
	for _, sub := range parent.Commands() {
		if sub.Name() == name {
			return sub
		}
		for _, alias := range sub.Aliases {
			if alias == name {
				return sub
			}
		}
	}
	return nil
}

// commandAt resolves the last token of a command path (`sdt context` → the
// `context` command). The root is returned when nothing matches.
func commandAt(root *cobra.Command, path string) *cobra.Command {
	tokens := strings.Fields(path)
	if len(tokens) == 0 {
		return root
	}
	if sub := findSubcommand(root, tokens[len(tokens)-1]); sub != nil {
		return sub
	}
	return root
}

// defaultSuggestionDistance is the near-miss distance this CLI reports. Cobra
// defaults the field only on the command its ExecuteC ran — the root — so a
// subcommand's own value stays zero and reports nothing; the same default is
// applied here so `sdt context srch` suggests `search`.
const defaultSuggestionDistance = 2

// suggestionsFor returns the near-miss subcommands of cmd for a mistyped arg.
func suggestionsFor(cmd *cobra.Command, arg string) []string {
	if cmd.SuggestionsMinimumDistance <= 0 {
		cmd.SuggestionsMinimumDistance = defaultSuggestionDistance
	}
	return cmd.SuggestionsFor(arg)
}

// unknownCommandError renders the unknown-command report.
func unknownCommandError(exe, arg string, suggestions []string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "unknown command %q for %s", arg, exe)
	if len(suggestions) > 0 {
		b.WriteString("\ndid you mean: ")
		b.WriteString(strings.Join(suggestions, ", "))
	}
	fmt.Fprintf(&b, "\nrun '%s --help' for the command list", exe)
	return errors.New(b.String())
}

// invokedName is the executable the caller actually ran, which is not always the
// command's own name: a copied or renamed binary answers under its new name.
func invokedName(root *cobra.Command) string {
	if len(os.Args) > 0 {
		if base := filepath.Base(os.Args[0]); base != "" && base != "." && base != string(filepath.Separator) {
			return base
		}
	}
	return root.Name()
}

func getInputStringOrFlag(cmd *cobra.Command, args []string, flag string, required bool) string {
	val := getInputString(cmd, args)
	if len(val) == 0 {
		val = getStringFlag(cmd, flag, required)
	}
	return val
}

// func getInputStringRequired(cmd *cobra.Command, args []string) string {
// 	res := getInputString(cmd, args)
// 	if len(res) == 0 {
// 		exitWithError(cmd, fmt.Errorf("primary command input should not be empty"))
// 	}
// 	return res
// }

// exit is the process exit path. It is a variable so tests can observe the code
// without ending the test binary; production leaves it at exitProcess.
var exit func(code int) = exitProcess

// exitProcess is the single way out of the process. It closes the protocol's
// line with the code it is about to return, so a command that calls exit
// directly — instead of exitWithError, exitWithJunk or exitWithDecision — still
// reports itself instead of closing as a success.
func exitProcess(code int) {
	finishProgress(code == 0, code, exitReason(code))
	os.Exit(code)
}

// exitReason names a bare exit code in the protocol's vocabulary.
func exitReason(code int) string {
	switch code {
	case 0:
		return "done"
	case 3:
		return "partial"
	case 4:
		return "decision"
	default:
		return "error"
	}
}

// progressReporter is the invocation's narration channel, created once by
// startProgress in PersistentPreRun and closed by whichever exit path runs. It
// is nil when a usage error fired before the pre-run, which every method
// tolerates.
var progressReporter *progress.Reporter

// startProgress resolves the --progress mode and opens the reporter. Unknown
// values are rejected here, before the command does any work. The usage record
// opens with it, so both channels describe the same invocation.
func startProgress(cmd *cobra.Command) error {
	mode, err := progress.ParseMode(getPersistentString(cmd, "progress", string(progress.ModeAuto)))
	if err != nil {
		return err
	}
	resolved := progress.Resolve(mode, cmd.ErrOrStderr(), getPersistentBool(cmd, "quiet"))
	progressReporter = progress.New(cmd.ErrOrStderr(), resolved)
	usage.Begin(invokedCommand(cmd), usageOptions(cmd))
	return nil
}

func usageOptions(cmd *cobra.Command) usage.BeginOptions {
	root, err := projectconfig.FindRoot("")
	if err != nil {
		return usage.BeginOptions{}
	}
	options, _ := usage.OptionsForProject(root, "sdt", invocationArgs(cmd))
	return options
}

func invocationArgs(cmd *cobra.Command) []string {
	return usage.ArgsForCommand(invokedCommand(cmd), os.Args[1:])
}

// invokedCommand is the command path without the executable: "context search",
// never the arguments. Arguments are exactly what the usage log must not hold.
// It trims the command's own name, not the binary's: a copied or renamed binary
// must write the same stable key into the log.
func invokedCommand(cmd *cobra.Command) string {
	path := cmd.CommandPath()
	if trimmed, ok := strings.CutPrefix(path, cmd.Root().Name()+" "); ok {
		return trimmed
	}
	return path
}

// finishProgress closes the invocation: the usage record first, then the
// reporter. Finish is idempotent on both, so exactly one sdt-done line and one
// entry leave the process.
func finishProgress(ok bool, code int, reason string) {
	if err := usage.Finish(usageRoot(), code); err != nil {
		// The log is a measurement, not the command: a directory it cannot write
		// must never change the exit status or the result on stdout.
		slog.Debug("usage record not written", "error", err)
	}
	if progressReporter == nil {
		progressReporter = progress.New(os.Stderr, progress.ModeAuto)
	}
	progressReporter.Finish(ok, code, reason)
}

// exitWithError reports err through the shared logger and exits with code 1.
// The logger writes to the command error stream, so stdout keeps carrying
// results only. cmd is accepted so call sites stay uniform; the installed
// logger already knows where to write.
func exitWithError(cmd *cobra.Command, err error) {
	if err == nil {
		return
	}
	attrs := cliDiagnosticAttrs(cmd, err)
	slog.Error(err.Error(), attrs...)
	finishProgress(false, 1, "error")
	exit(1)
}

func cliDiagnosticAttrs(cmd *cobra.Command, err error) []any {
	attrs := []any{}
	var diagnostic *cliDiagnosticError
	if errors.As(err, &diagnostic) {
		attrs = append(attrs, "cause", diagnostic.cause)
		if diagnostic.remedy != "" {
			attrs = append(attrs, "remedy", diagnostic.remedy)
		}
		var root *cobra.Command
		if cmd != nil {
			root = cmd.Root()
		}
		if diagnostic.command != "" && commandReferenceExists(root, diagnostic.command) {
			attrs = append(attrs, "remedy_command", diagnostic.command)
		}
	}
	return attrs
}

type cliDiagnosticError struct {
	err     error
	cause   string
	remedy  string
	command string
}

func (e *cliDiagnosticError) Error() string { return e.err.Error() }
func (e *cliDiagnosticError) Unwrap() error { return e.err }

func withCLIDiagnostic(err error, cause, remedy, command string) error {
	if err == nil {
		return nil
	}
	return &cliDiagnosticError{err: err, cause: cause, remedy: remedy, command: command}
}

func commandReferenceExists(root *cobra.Command, reference string) bool {
	parts := strings.Fields(reference)
	if root == nil || len(parts) == 0 {
		return false
	}
	if parts[0] == root.Name() {
		parts = parts[1:]
	}
	if len(parts) == 0 {
		return false
	}
	current := root
	for _, part := range parts {
		var next *cobra.Command
		for _, child := range current.Commands() {
			if child.Name() == part {
				next = child
				break
			}
			for _, alias := range child.Aliases {
				if alias == part {
					next = child
					break
				}
			}
			if next != nil {
				break
			}
		}
		if next == nil {
			return false
		}
		current = next
	}
	return true
}

// exitWithJunk ends an invocation that did its work only partially — some items
// succeeded, some did not — with code 3. A caller can then keep the partial
// result instead of discarding it as a failure.
func exitWithJunk(_ *cobra.Command, reason string) {
	finishProgress(false, 3, reason)
	exit(3)
}

// exitWithDecision ends an invocation that needs a choice from the caller with
// code 4, printing the options that resolve it so the caller has something to
// act on rather than a bare exit status.
func exitWithDecision(cmd *cobra.Command, reason string, options []string) {
	lines := make([]string, 0, len(options)+1)
	lines = append(lines, "sdt-decision reason="+progress.Slug(reason))
	for _, opt := range options {
		lines = append(lines, "  "+opt)
	}
	writeStderr(cmd, strings.Join(lines, "\n")+"\n")
	finishProgress(false, 4, reason)
	exit(4)
}

// writeStderr writes narration to the command's error stream and ignores a
// write failure: the exit status is the contract, the explanation is not, and a
// closed stderr must not change either.
func writeStderr(cmd *cobra.Command, s string) {
	if _, err := io.WriteString(cmd.ErrOrStderr(), s); err != nil {
		return
	}
}

func getFlag[T any](cmd *cobra.Command, name string, required bool, fFlags func(flags *pflag.FlagSet) (T, error), fFile func() T) T {
	var val T
	var err error
	found := false
	flags := cmd.Flags()
	if flags.Changed(name) {
		val, err = fFlags(flags)
		exitWithError(cmd, err)
		found = true
	} else {
		key := getUsePath(cmd, name)
		if viper.IsSet(key) {
			val = fFile()
			found = true
		}
	}

	if !found {
		if required {
			exitWithError(cmd, fmt.Errorf("the flag \"%s\" is required", name))
		} else {
			val, err = fFlags(flags)
			exitWithError(cmd, err)
		}
	}
	return val
}

func getIntFlag(cmd *cobra.Command, name string, required bool) int {
	return getFlag(cmd, name, required, func(flags *pflag.FlagSet) (int, error) {
		return flags.GetInt(name)
	}, func() int {
		return viper.GetInt(name)
	})
}

func getBoolFlag(cmd *cobra.Command, name string, required bool) bool {
	return getFlag(cmd, name, required, func(flags *pflag.FlagSet) (bool, error) {
		return flags.GetBool(name)
	}, func() bool {
		return viper.GetBool(name)
	})
}

func getStringFlag(cmd *cobra.Command, name string, required bool) string {
	return getFlag(cmd, name, required, func(flags *pflag.FlagSet) (string, error) {
		return flags.GetString(name)
	}, func() string {
		return viper.GetString(name)
	})
}

func getBytesBase64Flag(cmd *cobra.Command, name string, required bool) []byte {
	return getFlag(cmd, name, required, func(flags *pflag.FlagSet) ([]byte, error) {
		return flags.GetBytesBase64(name)
	}, func() []byte {
		byt, err := utils.Base64Decode(viper.GetString(name))
		exitWithError(cmd, err)
		return byt
	})
}

func getStringArrayFlag(cmd *cobra.Command, name string, required bool) []string {
	return getFlag(cmd, name, required, func(flags *pflag.FlagSet) ([]string, error) {
		return flags.GetStringArray(name)
	}, func() []string {
		return viper.GetStringSlice(name)
	})
}

func getUsePath(cmd *cobra.Command, name string) string {
	uses := getUseArray(cmd)
	uses = append(uses, name)
	return strings.Join(uses, ".")
}

func getUseArray(cmd *cobra.Command) []string {
	uses := []string{}
	for {
		uses = append([]string{cmd.Name()}, uses...)
		cmd = cmd.Parent()
		if cmd == nil || cmd.Use == "sdt" {
			break
		}
	}
	return uses
}

func outputBytes(cmd *cobra.Command, byt []byte) {
	n, e := cmd.OutOrStdout().Write(byt)
	usage.CountOut(int64(n))
	exitWithError(cmd, e)
}

func outputString(cmd *cobra.Command, str string) {
	n, e := cmd.OutOrStdout().Write([]byte(str))
	usage.CountOut(int64(n))
	exitWithError(cmd, e)
}
