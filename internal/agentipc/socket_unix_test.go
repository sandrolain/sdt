//go:build unix

package agentipc

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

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
