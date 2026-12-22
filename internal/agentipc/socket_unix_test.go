//go:build unix

package agentipc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func agentIPCTestRoot(t *testing.T) string {
	t.Helper()
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(workingDirectory, "..", "..", "context", ".tmp")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(parent, "agentipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Errorf("remove test project root: %v", err)
		}
	})
	return root
}

func TestListenRefusesActiveAndUnsafeEndpointsAndRecoversStaleSocket(t *testing.T) {
	root := agentIPCTestRoot(t)
	listener, err := Listen(root)
	if err != nil {
		t.Fatal(err)
	}
	path := listener.Addr().String()
	runtimeInfo, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if runtimeInfo.Mode().Perm() != 0o700 || !ownedByCurrentUser(runtimeInfo) {
		t.Fatalf("runtime directory has mode %04o or unexpected ownership", runtimeInfo.Mode().Perm())
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("socket permissions = %04o, want 0600", got)
	}
	if duplicate, err := Listen(root); err == nil {
		Cleanup(duplicate)
		t.Fatal("second listener replaced an active endpoint")
	}
	Cleanup(listener)
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("cleanup left the socket path behind: %v", err)
	}

	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	if err := stale.Close(); err != nil {
		t.Fatal(err)
	}
	recovered, err := Listen(root)
	if err != nil {
		t.Fatalf("listen did not recover stale socket: %v", err)
	}
	Cleanup(recovered)

	if err := os.WriteFile(path, []byte("owned file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if unexpected, err := Listen(root); err == nil {
		Cleanup(unexpected)
		t.Fatal("listener replaced a non-socket endpoint")
	}
	contents, err := os.ReadFile(path)
	if err != nil || string(contents) != "owned file" {
		t.Fatalf("unsafe endpoint was changed: %q, %v", contents, err)
	}
}

func TestConcurrentListenStartsOneProjectListener(t *testing.T) {
	root := agentIPCTestRoot(t)
	const callers = 8
	listeners := make(chan *net.UnixListener, callers)
	var group sync.WaitGroup
	for range callers {
		group.Add(1)
		go func() {
			defer group.Done()
			listener, err := Listen(root)
			if err == nil {
				listeners <- listener
			}
		}()
	}
	group.Wait()
	close(listeners)
	var started []*net.UnixListener
	for listener := range listeners {
		started = append(started, listener)
	}
	if len(started) != 1 {
		for _, listener := range started {
			Cleanup(listener)
		}
		t.Fatalf("concurrent Listen calls started %d listeners, want one", len(started))
	}
	Cleanup(started[0])
}

func TestGetJSONHonorsDeadlineAndResponseLimit(t *testing.T) {
	t.Run("deadline", func(t *testing.T) {
		root := agentIPCTestRoot(t)
		listener, err := Listen(root)
		if err != nil {
			t.Fatal(err)
		}
		server := &http.Server{Handler: http.HandlerFunc(func(_ http.ResponseWriter, request *http.Request) {
			<-request.Context().Done()
		})}
		serveErr := make(chan error, 1)
		go func() { serveErr <- server.Serve(listener) }()
		defer func() {
			_ = server.Close()
			Cleanup(listener)
			<-serveErr
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		var response struct{}
		err = GetJSON(ctx, root, "/v1/status", &response)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("bounded GET error = %v, want deadline exceeded", err)
		}
	})

	t.Run("response limit", func(t *testing.T) {
		root := agentIPCTestRoot(t)
		listener, err := Listen(root)
		if err != nil {
			t.Fatal(err)
		}
		server := &http.Server{Handler: http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			writer.Header().Set("X-SDT-Protocol", fmt.Sprint(ProtocolVersion))
			writer.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(writer, `{"payload":"`+strings.Repeat("x", 1<<20)+`"}`)
		})}
		serveErr := make(chan error, 1)
		go func() { serveErr <- server.Serve(listener) }()
		defer func() {
			_ = server.Close()
			Cleanup(listener)
			<-serveErr
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		var response struct {
			Payload string `json:"payload"`
		}
		err = GetJSON(ctx, root, "/v1/status", &response)
		if err == nil {
			t.Fatal("oversized response was accepted")
		}
	})
}

func TestProbeRequiresMatchingProtocolVersion(t *testing.T) {
	for _, protocol := range []int{ProtocolVersion, ProtocolVersion + 1} {
		t.Run(fmt.Sprint(protocol), func(t *testing.T) {
			root := t.TempDir()
			listener, err := Listen(root)
			if err != nil {
				t.Fatal(err)
			}
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-SDT-Protocol", fmt.Sprint(ProtocolVersion))
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"protocol":%d}`, protocol)
			})}
			serveErr := make(chan error, 1)
			go func() { serveErr <- server.Serve(listener) }()
			defer func() {
				_ = server.Close()
				Cleanup(listener)
				<-serveErr
			}()

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			err = Probe(ctx, root)
			if protocol == ProtocolVersion && err != nil {
				t.Fatalf("compatible broker probe failed: %v", err)
			}
			if protocol != ProtocolVersion && (err == nil || err.Error() != "sdtagent IPC protocol mismatch") {
				t.Fatalf("incompatible broker probe error = %v", err)
			}
		})
	}
}

func TestOpenStreamReadsOnlyFromCompatibleBroker(t *testing.T) {
	for _, protocol := range []int{ProtocolVersion, ProtocolVersion + 1} {
		t.Run(fmt.Sprint(protocol), func(t *testing.T) {
			root := t.TempDir()
			listener, err := Listen(root)
			if err != nil {
				t.Fatal(err)
			}
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/agent/events" || r.Header.Get("X-SDT-Protocol") != fmt.Sprint(ProtocolVersion) {
					t.Errorf("stream request = %s protocol %q", r.URL.Path, r.Header.Get("X-SDT-Protocol"))
				}
				w.Header().Set("X-SDT-Protocol", fmt.Sprint(protocol))
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, "data: snapshot\n\n")
			})}
			serveErr := make(chan error, 1)
			go func() { serveErr <- server.Serve(listener) }()
			defer func() {
				_ = server.Close()
				Cleanup(listener)
				<-serveErr
			}()

			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			body, err := OpenStream(ctx, root, "/v1/agent/events")
			if protocol != ProtocolVersion {
				if err != ErrProtocolMismatch {
					t.Fatalf("incompatible stream error = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("open compatible stream: %v", err)
			}
			defer body.Close()
			data, err := io.ReadAll(body)
			if err != nil || !strings.Contains(string(data), "data: snapshot") {
				t.Fatalf("stream body = %q, err %v", data, err)
			}
		})
	}
}

func TestPostJSONSendsVersionedMutationAndRejectsInvalidInput(t *testing.T) {
	if err := PostJSON(context.Background(), t.TempDir(), "/status", map[string]string{"x": "y"}, &struct{}{}); err == nil || err.Error() != `unsupported sdtagent IPC endpoint "/status"` {
		t.Fatalf("invalid POST endpoint error = %v", err)
	}
	var unsupportedType *json.UnsupportedTypeError
	if err := PostJSON(context.Background(), t.TempDir(), "/v1/mutate", make(chan int), &struct{}{}); !errors.As(err, &unsupportedType) {
		t.Fatalf("invalid POST payload error = %v, want json.UnsupportedTypeError", err)
	}

	root := t.TempDir()
	listener, err := Listen(root)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/mutate" {
			t.Errorf("request = %s %s, want POST /v1/mutate", r.Method, r.URL.Path)
		}
		if r.Header.Get("X-SDT-Protocol") != fmt.Sprint(ProtocolVersion) || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("version/content headers = %q/%q", r.Header.Get("X-SDT-Protocol"), r.Header.Get("Content-Type"))
		}
		var payload map[string]string
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload["action"] != "accept" {
			t.Errorf("request payload = %v, %v", payload, err)
		}
		w.Header().Set("X-SDT-Protocol", fmt.Sprint(ProtocolVersion))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"accepted":true}`)
	})}
	serveErr := make(chan error, 1)
	go func() { serveErr <- server.Serve(listener) }()
	t.Cleanup(func() {
		_ = server.Close()
		Cleanup(listener)
		<-serveErr
	})
	var receipt struct {
		Accepted bool `json:"accepted"`
	}
	if err := PostJSON(context.Background(), root, "/v1/mutate", map[string]string{"action": "accept"}, &receipt); err != nil {
		t.Fatalf("PostJSON() error = %v", err)
	}
	if !receipt.Accepted {
		t.Fatalf("receipt = %+v, want accepted", receipt)
	}
}
