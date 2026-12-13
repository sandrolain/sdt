package cmd

import (
	"net"
	"net/http"
	"testing"
)

type localTestServer struct {
	URL    string
	server *http.Server
	ln     net.Listener
}

func newTestServer(t *testing.T, handler http.Handler) *localTestServer {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skipf("loopback listener unavailable: %v", err)
	}
	server := &http.Server{Handler: handler}
	go func() { _ = server.Serve(ln) }()
	return &localTestServer{URL: "http://" + ln.Addr().String(), server: server, ln: ln}
}

func (s *localTestServer) Close()               { _ = s.server.Close() }
func (s *localTestServer) Client() *http.Client { return &http.Client{} }
