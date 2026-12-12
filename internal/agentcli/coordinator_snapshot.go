//go:build unix

package agentcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/contextpaths"
)

const coordinatorSnapshotOutputLimit = 96 << 20

var errCoordinatorSnapshotOutputLimit = errors.New("sdt plan snapshot output exceeds the size limit")

type coordinatorSnapshotCommand func(context.Context, string, string, ...string) ([]byte, error)

// exportActiveCoordinatorPlanSnapshot asks sdt to select and export its active
// plan. sdtagent receives only the frozen, validated document bundle.
func exportActiveCoordinatorPlanSnapshot(ctx context.Context, root string) (*agentconfig.PlanSnapshot, error) {
	executable, err := SDTExecutable()
	if err != nil {
		return nil, err
	}
	return exportActiveCoordinatorPlanSnapshotWith(ctx, root, executable, runCoordinatorSnapshotCommand)
}

func exportActiveCoordinatorPlanSnapshotWith(ctx context.Context, root, executable string, run coordinatorSnapshotCommand) (*agentconfig.PlanSnapshot, error) {
	listed, err := run(ctx, root, executable, "context", "list", "--type", "plan", "--status", "active", "--format", "json", "--quiet", "--progress", "none")
	if err != nil {
		return nil, fmt.Errorf("list active project plans through sdt: %w", err)
	}
	var plans []string
	if err := json.Unmarshal(listed, &plans); err != nil {
		return nil, fmt.Errorf("decode active plan list from sdt: %w", err)
	}
	if len(plans) != 1 {
		return nil, nil
	}
	cleanPlan := filepath.ToSlash(filepath.Clean(filepath.FromSlash(plans[0])))
	if cleanPlan != plans[0] || !strings.HasPrefix(cleanPlan, contextpaths.Plan+"/") || filepath.IsAbs(plans[0]) || strings.Contains(plans[0], "\\") {
		return nil, fmt.Errorf("sdt returned an unsafe active plan path")
	}
	data, err := run(ctx, root, executable, "context", "plan", "export", plans[0], "--format", "json", "--quiet", "--progress", "none")
	if err != nil {
		return nil, fmt.Errorf("export active plan through sdt: %w", err)
	}
	var snapshot agentconfig.PlanSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return nil, fmt.Errorf("decode sdt plan snapshot: %w", err)
	}
	if err := agentconfig.ValidatePlanSnapshot(snapshot); err != nil {
		return nil, fmt.Errorf("validate sdt plan snapshot: %w", err)
	}
	if snapshot.Source.Plan != plans[0] {
		return nil, fmt.Errorf("sdt plan snapshot source does not match the selected active plan")
	}
	return &snapshot, nil
}

func runCoordinatorSnapshotCommand(ctx context.Context, root, executable string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, executable, args...) // #nosec G204 -- executable is the resolved sdt companion and argv is fixed by the host
	command.Dir = root
	output := &limitedSnapshotBuffer{limit: coordinatorSnapshotOutputLimit}
	command.Stdout = output
	var stderr bytes.Buffer
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		return nil, fmt.Errorf("sdt command failed: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return output.Bytes(), nil
}

type limitedSnapshotBuffer struct {
	bytes.Buffer
	limit int
}

func (buffer *limitedSnapshotBuffer) Write(data []byte) (int, error) {
	if buffer.Len()+len(data) > buffer.limit {
		return 0, errCoordinatorSnapshotOutputLimit
	}
	return buffer.Buffer.Write(data)
}

// SDTExecutable resolves the companion sdt binary beside sdtagent, then PATH.
func SDTExecutable() (string, error) {
	current, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locate current SDTAGENT executable: %w", err)
	}
	adjacent := filepath.Join(filepath.Dir(current), "sdt")
	if info, err := os.Stat(adjacent); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
		return adjacent, nil
	}
	resolved, err := exec.LookPath("sdt")
	if err != nil {
		return "", fmt.Errorf("locate companion sdt executable: %w", err)
	}
	return resolved, nil
}

func coordinatorSnapshotCommandTimeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), time.Minute)
}
