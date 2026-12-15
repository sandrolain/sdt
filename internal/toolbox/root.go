package toolbox

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/sandrolain/sdt/internal/logging"
	"github.com/sandrolain/sdt/internal/progress"
	"github.com/sandrolain/sdt/internal/projectconfig"
	"github.com/sandrolain/sdt/internal/usage"
	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "sdtx",
	Short: "Standalone developer utilities",
	Long:  "Standalone developer utilities for use inside an SDT project; they do not load corpus data.",
	PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
		command := strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ")
		usageProjectRoot = ""
		if !projectconfig.IsExempt(command, "schema", "version") {
			root, err := projectconfig.ResolveRoot("")
			if err != nil {
				return err
			}
			usageProjectRoot = root
		}
		format := getStringFlag(cmd, "log-format", false)
		if format != "text" && format != "json" {
			return fmt.Errorf("invalid --log-format %q: use text or json", format)
		}
		level := slog.LevelInfo
		quiet := getBoolFlag(cmd, "quiet", false)
		if quiet {
			level = slog.LevelWarn
		}
		noColor := getBoolFlag(cmd, "no-color", false)
		logging.Setup(logging.Options{Writer: cmd.ErrOrStderr(), Level: level, NoColor: noColor, JSON: format == "json"})
		initScopedEnv(cmd)
		modeValue := getStringFlag(cmd, "progress", false)
		mode, err := progress.ParseMode(modeValue)
		if err != nil {
			return err
		}
		progressReporter = progress.New(cmd.ErrOrStderr(), progress.Resolve(mode, cmd.ErrOrStderr(), quiet))
		if usageProjectRoot == "" {
			if root, err := projectconfig.FindRoot(""); err == nil {
				usageProjectRoot = root
			}
		}
		if options, enabled := usage.OptionsForProject(usageProjectRoot, "sdtx", usage.ArgsForCommand(command, os.Args[1:])); enabled {
			usage.Begin(command, options)
			cmd.SetOut(&countingWriter{root: cmd.Root()})
		}
		return nil
	},
}

// NewRootCmd returns the standalone utility command tree for discovery checks.
func NewRootCmd() *cobra.Command { return rootCmd }

var progressReporter *progress.Reporter
var usageProjectRoot string

func init() {
	flags := rootCmd.PersistentFlags()
	flags.String("input", "", "Input String")
	flags.BytesBase64("inb64", []byte{}, "Input Base 64")
	flags.String("file", "", "Input File")
	flags.String("format", "text", "Output format: text|json|yaml")
	flags.String("progress", "auto", "Progress narration on stderr: auto|human|json|none")
	flags.Bool("quiet", false, "Suppress informational messages, only output result")
	flags.Bool("no-color", false, "Disable ANSI color codes")
	flags.Bool("no-env", false, "Do not load a project-root .env file")
	flags.String("log-format", "text", "Log format: text|json")
}

// Execute runs the standalone command tree without reading project config.
func Execute() {
	rootCmd.SilenceErrors = true
	rootCmd.SilenceUsage = true
	if err := rootCmd.Execute(); err != nil {
		slog.Error(err.Error())
		finish(false, 1, "error")
		os.Exit(1)
	}
	finish(true, 0, "done")
}

func finish(ok bool, code int, reason string) {
	if err := usage.Finish(usageProjectRoot, code); err != nil {
		slog.Debug("usage record not written", "error", err)
	}
	usageProjectRoot = ""
	if progressReporter != nil {
		progressReporter.Finish(ok, code, reason)
	}
}

type countingWriter struct {
	root *cobra.Command
}

func (w *countingWriter) Write(data []byte) (int, error) {
	n, err := w.root.OutOrStdout().Write(data)
	usage.CountOut(int64(n))
	return n, err
}

var exitProcess = os.Exit

func exit(code int) {
	reason := "error"
	switch code {
	case 0:
		reason = "done"
	case 3:
		reason = "partial"
	case 4:
		reason = "decision"
	}
	finish(code == 0, code, reason)
	exitProcess(code)
}

func exitWithError(_ *cobra.Command, err error) {
	if err != nil {
		slog.Error(err.Error())
		exit(1)
	}
}

func exitWithJunk(_ *cobra.Command, _ string) {
	exit(3)
}

func getInputBytes(cmd *cobra.Command, args []string) []byte {
	flags := cmd.Flags()
	if flag := flags.Lookup("file"); flag != nil && flag.Changed {
		path := getStringFlag(cmd, "file", false)
		// #nosec G304 -- this generic utility reads the path supplied by its caller.
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			exitWithError(cmd, fmt.Errorf("file %q not exist", path))
			return nil
		}
		exitWithError(cmd, err)
		return data
	}
	if flag := flags.Lookup("input"); flag != nil && flag.Changed {
		value := getStringFlag(cmd, "input", false)
		return []byte(value)
	}
	if flag := flags.Lookup("inb64"); flag != nil && flag.Changed {
		data, err := flags.GetBytesBase64("inb64")
		exitWithError(cmd, err)
		return data
	}
	if len(args) > 0 {
		return []byte(strings.Join(args, ""))
	}
	data, err := io.ReadAll(cmd.InOrStdin())
	exitWithError(cmd, err)
	return data
}

func getInputString(cmd *cobra.Command, args []string) string {
	return string(getInputBytes(cmd, args))
}

func getInputBytesRequired(cmd *cobra.Command, args []string) []byte {
	data := getInputBytes(cmd, args)
	if len(data) == 0 {
		exitWithError(cmd, fmt.Errorf("primary command input should not be empty"))
	}
	return data
}

func getBoolFlag(cmd *cobra.Command, name string, required bool) bool {
	if required {
		requireFlag(cmd, name)
	}
	value, err := cmd.Flags().GetBool(name)
	if err != nil && required {
		exitWithError(cmd, err)
	}
	return value
}

func getStringFlag(cmd *cobra.Command, name string, required bool) string {
	if required {
		requireFlag(cmd, name)
	}
	value, err := cmd.Flags().GetString(name)
	if err != nil && required {
		exitWithError(cmd, err)
	}
	return value
}

func getIntFlag(cmd *cobra.Command, name string, required bool) int {
	if required {
		requireFlag(cmd, name)
	}
	value, err := cmd.Flags().GetInt(name)
	if err != nil && required {
		exitWithError(cmd, err)
	}
	return value
}

func getUintFlag(cmd *cobra.Command, name string, required bool) uint {
	if required {
		requireFlag(cmd, name)
	}
	value, err := cmd.Flags().GetUint(name)
	if err != nil && required {
		exitWithError(cmd, err)
	}
	return value
}

func getBytesBase64Flag(cmd *cobra.Command, name string, required bool) []byte {
	if required {
		requireFlag(cmd, name)
	}
	value, err := cmd.Flags().GetBytesBase64(name)
	if err != nil && required {
		exitWithError(cmd, err)
	}
	return value
}

func requireFlag(cmd *cobra.Command, name string) {
	if !cmd.Flags().Changed(name) {
		exitWithError(cmd, fmt.Errorf("the flag %q is required", name))
	}
}

func getInt64Flag(cmd *cobra.Command, name string, required bool) int64 {
	value, err := cmd.Flags().GetInt64(name)
	if err != nil && required {
		exitWithError(cmd, err)
	}
	return value
}

func getStringArrayFlag(cmd *cobra.Command, name string, required bool) []string {
	value, err := cmd.Flags().GetStringArray(name)
	if err != nil && required {
		exitWithError(cmd, err)
	}
	return value
}

func getFormat(cmd *cobra.Command) string {
	value := getStringFlag(cmd, "format", false)
	if value == "" {
		return "text"
	}
	return value
}

func getUseArray(cmd *cobra.Command) []string {
	var names []string
	for cmd != nil && cmd != rootCmd {
		names = append([]string{cmd.Name()}, names...)
		cmd = cmd.Parent()
	}
	return names
}

func outputBytes(cmd *cobra.Command, data []byte) {
	_, err := cmd.OutOrStdout().Write(data)
	if err != nil {
		exitWithError(cmd, err)
	}
}

func outputString(cmd *cobra.Command, value string) {
	outputBytes(cmd, []byte(value))
}
