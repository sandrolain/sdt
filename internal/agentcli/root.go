//go:build unix

package agentcli

import (
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/sandrolain/sdt/internal/logging"
	"github.com/sandrolain/sdt/internal/progress"
	"github.com/sandrolain/sdt/internal/projectconfig"
	"github.com/sandrolain/sdt/internal/usage"
	"github.com/spf13/cobra"
)

const (
	formatText      = "text"
	formatJSON      = "json"
	formatYAML      = "yaml"
	taskCommandName = "task"
)

func NewRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "sdtagent",
		Short:         "SDT orchestration tools",
		SilenceErrors: true,
		SilenceUsage:  true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			command := strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ")
			if !projectconfig.IsExempt(command, "schema", "version", "contracts list") {
				if _, err := projectconfig.ResolveRoot(""); err != nil {
					return err
				}
			}
			if err := installLogger(cmd); err != nil {
				return err
			}
			mode, err := progress.ParseMode(flagString(cmd, "progress", "auto"))
			if err != nil {
				return err
			}
			progressReporter = progress.New(cmd.ErrOrStderr(), progress.Resolve(mode, cmd.ErrOrStderr(), flagBool(cmd, "quiet")))
			if root, err := projectconfig.FindRoot(""); err == nil {
				if options, enabled := usage.OptionsForProject(root, "sdtagent", usage.ArgsForCommand(invokedCommand(cmd), os.Args[1:])); enabled {
					usageProjectRoot = root
					usage.Begin(invokedCommand(cmd), options)
				}
			}
			counter := &countingWriter{root: cmd.Root()}
			cmd.SetOut(counter)
			return nil
		},
	}
	flags := root.PersistentFlags()
	flags.String("format", formatText, "Output format: text|json|yaml")
	flags.String("progress", "auto", "Progress narration on stderr: auto|human|json|none")
	flags.Bool("quiet", false, "Suppress informational messages, only output result")
	flags.Bool("no-color", false, "Disable ANSI color codes")
	flags.String("log-format", "text", "Log format: text|json")
	task := NewTaskCommand()
	root.AddCommand(task, NewCoordinatorCommand(), NewContractsCommand(), NewFixtureCommand(), newSchemaCommand(), NewVersionCommand())
	return root
}

// NewTaskCommand builds the first-release task command group.
func NewTaskCommand() *cobra.Command {
	task := &cobra.Command{Use: taskCommandName, Short: "Manage delegated task services"}
	task.AddCommand(NewTaskStartCommand(), NewTaskSetCommand(), NewTaskStatusCommand(), NewTaskListCommand(), NewTaskResultCommand(), NewTaskInspectCommand(), NewTaskCancelCommand(), NewTaskAcceptCommand(), NewTaskFailCommand(), NewTaskDiscardCommand(), NewTaskCorrectCommand(), NewTaskResumeCommand(), NewTaskPermissionsCommand(), NewTaskApplyCommand(), NewTaskCleanupCommand(), NewTaskInboxCommand(), NewTaskWaitCommand(), NewTaskAvailabilityCommand(), NewTaskMessageCommand(), NewTaskBrokerCommand(), NewTaskEventsCommand(), NewACPWorkerCommand(false))
	return task
}

func Execute() {
	root := NewRootCmd()
	progressReporter = progress.New(root.ErrOrStderr(), progress.Resolve(progress.ModeAuto, root.ErrOrStderr(), false))
	err := root.Execute()
	if err != nil {
		attrs := make([]any, 0, 2)
		attrs = append(attrs, "error", err.Error())
		slog.Error("command failed", attrs...)
		finish(false, 1, "error")
		os.Exit(1)
	}
	finish(true, 0, "done")
}

var progressReporter *progress.Reporter
var usageProjectRoot string

type countingWriter struct {
	root *cobra.Command
}

func (w *countingWriter) Write(data []byte) (int, error) {
	n, err := w.root.OutOrStdout().Write(data)
	usage.CountOut(int64(n))
	return n, err
}

func installLogger(cmd *cobra.Command) error {
	format := flagString(cmd, "log-format", "text")
	if format != "text" && format != "json" {
		return fmt.Errorf("invalid --log-format %q: use text or json", format)
	}
	level := slog.LevelInfo
	if flagBool(cmd, "quiet") {
		level = slog.LevelWarn
	}
	logging.Setup(logging.Options{Writer: cmd.ErrOrStderr(), Level: level, NoColor: flagBool(cmd, "no-color"), JSON: format == "json", Time: false})
	return nil
}

func finish(ok bool, code int, reason string) {
	if err := usage.Finish(usageProjectRoot, code); err != nil {
		slog.Debug("usage record not written", "error", err)
	}
	usageProjectRoot = ""
	progressReporter.Finish(ok, code, reason)
}

func invokedCommand(cmd *cobra.Command) string {
	path := cmd.CommandPath()
	return strings.TrimPrefix(path, cmd.Root().Name()+" ")
}

func flagString(cmd *cobra.Command, name, fallback string) string {
	if cmd != nil {
		if flags := cmd.Flags(); flags.Lookup(name) != nil {
			value, err := flags.GetString(name)
			if err == nil {
				return value
			}
		}
	}
	flags := cmd.Root().PersistentFlags()
	if flags.Lookup(name) == nil {
		return fallback
	}
	value, err := flags.GetString(name)
	if err != nil {
		return fallback
	}
	return value
}

func flagBool(cmd *cobra.Command, name string) bool {
	flags := cmd.Root().PersistentFlags()
	if flags.Lookup(name) == nil {
		return false
	}
	value, err := flags.GetBool(name)
	return err == nil && value
}

func flagInt(cmd *cobra.Command, name string, fallback int) int {
	if cmd == nil || cmd.Flags().Lookup(name) == nil {
		return fallback
	}
	value, err := cmd.Flags().GetInt(name)
	if err != nil {
		return fallback
	}
	return value
}
