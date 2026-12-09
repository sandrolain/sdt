package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/agentipc"
)

func TestEnsureAgentBrokerStartsResolvedExecutableAndChecksProtocol(t *testing.T) {
	binDir := t.TempDir()
	executable := filepath.Join(binDir, "sdtagent")
	if err := os.WriteFile(executable, []byte("stub"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	probeCount, startCount := 0, 0
	probe := func(context.Context, string) error {
		probeCount++
		if probeCount == 1 {
			return errors.New("socket missing")
		}
		return nil
	}
	start := func(_ context.Context, root string, command []string) error {
		startCount++
		if root != "/project" || !reflect.DeepEqual(command, []string{executable}) {
			t.Fatalf("resolved broker start = root %q, command %#v", root, command)
		}
		return nil
	}
	if err := ensureAgentBroker(context.Background(), "/project", "", probe, start); err != nil {
		t.Fatal(err)
	}
	if probeCount != 2 || startCount != 1 {
		t.Fatalf("probe/start calls = %d/%d; want 2/1", probeCount, startCount)
	}
}

func TestEnsureAgentBrokerRejectsIncompatibleProtocol(t *testing.T) {
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "sdtagent"), []byte("stub"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	starts := 0
	probe := func(context.Context, string) error { return agentipc.ErrProtocolMismatch }
	start := func(context.Context, string, []string) error { starts++; return nil }
	err := ensureAgentBroker(context.Background(), "/project", "", probe, start)
	if err == nil || !strings.Contains(err.Error(), "IPC protocol mismatch") {
		t.Fatalf("incompatible protocol error = %v", err)
	}
	if starts != 0 {
		t.Fatalf("broker starts = %d, want zero for an incompatible active endpoint", starts)
	}
}

func TestEnsureAgentBrokerReportsMissingExecutableWithoutStarting(t *testing.T) {
	missingPath := t.TempDir()
	selfDir := t.TempDir()
	t.Setenv("PATH", missingPath)
	starts := 0
	err := ensureAgentBroker(context.Background(), "/project", filepath.Join(selfDir, "sdtviewer"), func(context.Context, string) error {
		return errors.New("socket missing")
	}, func(context.Context, string, []string) error {
		starts++
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "locate sdtagent") {
		t.Fatalf("missing sdtagent error = %v", err)
	}
	if starts != 0 {
		t.Fatalf("broker starts = %d, want zero without sdtagent", starts)
	}
}

func TestEnsureAgentBrokerAttachesBeforeResolvingExecutable(t *testing.T) {
	probeCount, startCount := 0, 0
	probe := func(context.Context, string) error { probeCount++; return nil }
	start := func(context.Context, string, []string) error { startCount++; return nil }
	if err := ensureAgentBroker(context.Background(), "/project", "", probe, start); err != nil {
		t.Fatal(err)
	}
	if probeCount != 1 || startCount != 0 {
		t.Fatalf("probe/start calls = %d/%d; want 1/0", probeCount, startCount)
	}
}

func TestConcurrentChatOpeningStartsOneProjectBroker(t *testing.T) {
	var ready atomic.Bool
	var starts atomic.Int32
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "sdtagent"), []byte("stub"), 0o700); err != nil {
		t.Fatal(err)
	}
	s := &server{root: "/project", self: filepath.Join(binDir, "sdtviewer")}
	probe := func(context.Context, string) error {
		if ready.Load() {
			return nil
		}
		return errors.New("socket missing")
	}
	start := func(context.Context, string, []string) error {
		starts.Add(1)
		time.Sleep(10 * time.Millisecond)
		ready.Store(true)
		return nil
	}
	var group sync.WaitGroup
	errs := make(chan error, 12)
	for range 12 {
		group.Add(1)
		go func() {
			defer group.Done()
			errs <- s.ensureAgentBrokerWith(context.Background(), probe, start)
		}()
	}
	group.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := starts.Load(); got != 1 {
		t.Fatalf("concurrent chat opening started the project broker %d times, want 1", got)
	}
}
