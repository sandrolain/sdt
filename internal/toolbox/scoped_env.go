package toolbox

import (
	"log/slog"
	"os"

	"github.com/sandrolain/sdt/internal/dotenv"
	"github.com/spf13/cobra"
)

// initScopedEnv preserves SDT's dotenv behavior only for the commands whose
// transport or child processes observe environment variables.
func initScopedEnv(cmd *cobra.Command) {
	switch cmd.Name() {
	case "parallel", "http", "ipinfo":
	default:
		return
	}
	noEnv, err := cmd.Root().PersistentFlags().GetBool("no-env")
	if err != nil {
		slog.Debug("project env skipped", "err", err)
		return
	}
	if noEnv {
		return
	}
	path, ok := dotenv.FindNearest()
	if !ok {
		return
	}
	entries, err := dotenv.Read(path)
	if err != nil {
		slog.Debug("project env skipped", "path", path, "err", err)
		return
	}
	loaded := 0
	for _, entry := range entries {
		if _, present := os.LookupEnv(entry.Key); present {
			continue
		}
		if err := os.Setenv(entry.Key, entry.Value); err != nil {
			slog.Debug("project env var skipped", "key", entry.Key, "err", err)
			continue
		}
		loaded++
	}
	if loaded > 0 {
		slog.Debug("project env loaded", "path", path, "vars", loaded)
	}
}
