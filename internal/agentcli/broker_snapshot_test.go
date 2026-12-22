//go:build unix

package agentcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBrokerSnapshotExportReportsEachSDTFailure(t *testing.T) {
	fail := errors.New("sdt exploded")
	cases := map[string]struct {
		list, export []byte
		listErr      error
		exportErr    error
		want         string
	}{
		"list command fails":   {listErr: fail, want: "list active project plans"},
		"list is not JSON":     {list: []byte(`{}`), want: "decode active plan list"},
		"plan outside context": {list: []byte(`["plans/p.md"]`), want: "unsafe active plan path"},
		"absolute plan":        {list: []byte(`["/abs/context/plan/p.md"]`), want: "unsafe active plan path"},
		"backslash plan":       {list: []byte(`["context\\plan\\p.md"]`), want: "unsafe active plan path"},
		"export fails":         {list: []byte(`["context/plan/p.md"]`), exportErr: fail, want: "export active plan through sdt"},
		"export is not JSON":   {list: []byte(`["context/plan/p.md"]`), export: []byte(`[`), want: "decode sdt plan snapshot"},
		"export is invalid":    {list: []byte(`["context/plan/p.md"]`), export: []byte(`{"schema_version":0}`), want: "validate sdt plan snapshot"},
	}
	for name, tc := range cases {
		run := func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
			if args[1] == "list" {
				return tc.list, tc.listErr
			}
			return tc.export, tc.exportErr
		}
		got, err := exportActiveCoordinatorPlanSnapshotWith(context.Background(), "/project", "/bin/sdt", run)
		if err == nil || !strings.Contains(err.Error(), tc.want) || got != nil {
			t.Fatalf("%s: snapshot=%v err=%v; want %q", name, got, err, tc.want)
		}
	}
}

func TestBrokerSnapshotExportRejectsExportForOtherPlan(t *testing.T) {
	snapshot := planSnapshotFixture("other", "digest")
	snapshot.Source.Plan = "context/plan/other.md"
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	run := func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		if args[1] == "list" {
			return []byte(`["context/plan/p.md"]`), nil
		}
		return data, nil
	}
	if _, err := exportActiveCoordinatorPlanSnapshotWith(context.Background(), "/project", "/bin/sdt", run); err == nil {
		t.Fatal("snapshot for a different plan accepted")
	}
}

func TestBrokerSnapshotCommandRunsSDTAndCapturesFailures(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := brokerTempDir(t)
	sdt, err := SDTExecutable()
	if err != nil {
		t.Fatal(err)
	}
	out, err := runCoordinatorSnapshotCommand(context.Background(), root, sdt, "context", "list")
	if err != nil || string(bytes.TrimSpace(out)) != "[]" {
		t.Fatalf("snapshot command output = %q, %v", out, err)
	}
	writeBrokerFile(t, filepath.Join(env.fake, "sdt-fail"), nil)
	if _, err := runCoordinatorSnapshotCommand(context.Background(), root, sdt, "context", "list"); err == nil || !strings.Contains(err.Error(), "fake sdt failure") {
		t.Fatalf("failing snapshot command = %v", err)
	}
}

func TestBrokerSnapshotOutputIsBounded(t *testing.T) {
	buffer := &limitedSnapshotBuffer{limit: 4}
	if n, err := buffer.Write([]byte("abc")); err != nil || n != 3 {
		t.Fatalf("write within limit = %d, %v", n, err)
	}
	if _, err := buffer.Write([]byte("def")); !errors.Is(err, errCoordinatorSnapshotOutputLimit) {
		t.Fatalf("write over limit = %v", err)
	}
	if buffer.String() != "abc" {
		t.Fatalf("buffer after rejected write = %q", buffer.String())
	}
}

func TestBrokerSDTExecutableResolution(t *testing.T) {
	setupBrokerEnvironment(t)
	resolved, err := SDTExecutable()
	if err != nil || filepath.Base(resolved) != "sdt" {
		t.Fatalf("SDTExecutable on PATH = %q, %v", resolved, err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := SDTExecutable(); err == nil || !strings.Contains(err.Error(), "companion sdt executable") {
		t.Fatalf("SDTExecutable without sdt = %v", err)
	}
}

func TestBrokerActivePlanSnapshotThroughSDT(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := brokerTempDir(t)
	publishBrokerPlan(t, env, "Scheduled work")
	snapshot, err := exportActiveCoordinatorPlanSnapshot(context.Background(), root)
	if err != nil || snapshot == nil || snapshot.Source.Plan != "context/plan/p.md" {
		t.Fatalf("active snapshot = %+v, %v", snapshot, err)
	}
	writeBrokerFile(t, filepath.Join(env.fake, "list.json"), []byte("[]"))
	if snapshot, err := exportActiveCoordinatorPlanSnapshot(context.Background(), root); err != nil || snapshot != nil {
		t.Fatalf("no active plan = %+v, %v", snapshot, err)
	}
}

func TestBrokerSnapshotCommandTimeoutIsBounded(t *testing.T) {
	ctx, cancel := coordinatorSnapshotCommandTimeout()
	defer cancel()
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > time.Minute {
		t.Fatalf("snapshot deadline = %v, %v", deadline, ok)
	}
}

func TestBrokerLoadProjectRequiresIdentity(t *testing.T) {
	env := setupBrokerEnvironment(t)
	outside := t.TempDir()
	chdirBroker(t, outside)
	if _, _, err := loadCoordinatorProject(""); err == nil || !strings.Contains(err.Error(), "valid project") {
		t.Fatalf("load outside a project = %v", err)
	}

	missing := brokerTempDir(t)
	writeBrokerFile(t, filepath.Join(missing, ".sdt.yaml"), []byte("project: only-project\n"))
	if _, _, err := loadCoordinatorProject(missing); err == nil || !strings.Contains(err.Error(), "project and group") {
		t.Fatalf("load without group = %v", err)
	}

	root := writeBrokerProject(t, env, "")
	cfg, loaded, err := loadCoordinatorProject(filepath.Join(root, "nested-does-not-exist"))
	if err == nil {
		t.Fatalf("load from missing nested path = %+v %q", cfg, loaded)
	}
	cfg, loaded, err = loadCoordinatorProject(root)
	if err != nil || loaded != root || cfg.Project != "broker-test" || cfg.Group != "broker-test" {
		t.Fatalf("loaded project = %+v at %q, %v", cfg, loaded, err)
	}
	store := coordinatorStore(root)
	if store.Root() != filepath.Join(root, ".sdt", "agent") {
		t.Fatalf("coordinator store root = %q", store.Root())
	}
}

func TestBrokerCoordinatorProjectResolvesFromWorkingDirectory(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	chdirBroker(t, root)
	cfg, resolved, store, err := coordinatorProject()
	if err != nil || cfg == nil || resolved != root || store.Root() != filepath.Join(root, ".sdt", "agent") {
		t.Fatalf("coordinator project = %+v, %q, %v", cfg, resolved, err)
	}
	chdirBroker(t, brokerTempDir(t))
	if _, _, _, err := coordinatorProject(); err == nil {
		t.Fatal("coordinator project outside a project succeeded")
	}
}
