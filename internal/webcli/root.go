package webcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/sandrolain/sdt/internal/progress"
	"github.com/spf13/cobra"
)

const schemaVersion = 1
const formatJSON = "json"

var version = "dev"
var buildCommit = "none"
var buildDate = "unknown"

func SetBuildMetadata(value, commit, date string) {
	version, buildCommit, buildDate = value, commit, date
}

func NewRoot(stdin io.Reader, stdout, stderr io.Writer) *cobra.Command {
	if stdin == nil {
		stdin = os.Stdin
	}
	if stdout == nil {
		stdout = os.Stdout
	}
	if stderr == nil {
		stderr = os.Stderr
	}
	root := &cobra.Command{
		Use:           "sdtweb",
		Short:         "Standalone web search and Markdown capture",
		Version:       version,
		Annotations:   map[string]string{"commit": buildCommit, "date": buildDate},
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetIn(stdin)
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.PersistentFlags().String("config", "", "Explicit YAML configuration file (or SDTWEB_CONFIG)")
	root.PersistentFlags().String("format", "text", "Output format: text|json|yaml")
	root.PersistentFlags().String("progress", "auto", "Progress narration: auto|human|json|none")
	root.PersistentFlags().Bool("quiet", false, "Suppress progress messages")
	root.AddCommand(newSearchCommand())
	root.AddCommand(newCrawldownCommand())
	return root
}

func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if stderr == nil {
		stderr = os.Stderr
	}
	root := NewRoot(stdin, stdout, stderr)
	root.SetArgs(args)
	if ctx == nil {
		ctx = context.Background()
	}
	var reporter *progress.Reporter
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		modeValue, err := root.PersistentFlags().GetString("progress")
		if err != nil {
			return err
		}
		mode, err := progress.ParseMode(modeValue)
		if err != nil {
			return err
		}
		quiet, err := root.PersistentFlags().GetBool("quiet")
		if err != nil {
			return err
		}
		reporter = progress.New(stderr, progress.Resolve(mode, stderr, quiet))
		cmd.SetContext(context.WithValue(cmd.Context(), reporterContextKey{}, reporter))
		return nil
	}
	if err := root.ExecuteContext(ctx); err != nil {
		var partial partialError
		if errors.As(err, &partial) {
			finishProgress(reporter, stderr, false, 3, "partial")
			if _, writeErr := fmt.Fprintln(stderr, partial.Error()); writeErr != nil {
				return 1
			}
			return 3
		}
		finishProgress(reporter, stderr, false, 1, "error")
		if _, writeErr := fmt.Fprintln(stderr, err); writeErr != nil {
			return 1
		}
		return 1
	}
	finishProgress(reporter, stderr, true, 0, "done")
	return 0
}

type reporterContextKey struct{}

func finishProgress(reporter *progress.Reporter, stderr io.Writer, ok bool, code int, reason string) {
	if reporter == nil {
		reporter = progress.New(stderr, progress.ModeAuto)
	}
	reporter.Finish(ok, code, reason)
}

func commandProgress(cmd *cobra.Command) *progress.Reporter {
	if cmd == nil || cmd.Context() == nil {
		return nil
	}
	reporter, ok := cmd.Context().Value(reporterContextKey{}).(*progress.Reporter)
	if !ok {
		return nil
	}
	return reporter
}

func configPath(cmd *cobra.Command) (string, error) {
	path, err := cmd.Root().PersistentFlags().GetString("config")
	if err != nil {
		return "", err
	}
	if path != "" {
		return path, nil
	}
	return os.Getenv("SDTWEB_CONFIG"), nil
}

func outputFormat(cmd *cobra.Command) (string, error) {
	format, err := cmd.Root().PersistentFlags().GetString("format")
	if err != nil {
		return "", err
	}
	switch format {
	case "text", "json", "yaml":
		return format, nil
	default:
		return "", fmt.Errorf("invalid --format %q: use text, json, or yaml", format)
	}
}
