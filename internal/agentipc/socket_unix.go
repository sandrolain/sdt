//go:build unix

// Package agentipc provides the per-project local transport used by sdtagent
// clients. The endpoint is scoped to the current user and canonical project.
package agentipc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/sandrolain/sdt/internal/filelock"
	"github.com/sandrolain/sdt/internal/projectconfig"
)

const (
	ProtocolVersion = 1
	apiPrefix       = "/v1/"
)

var ErrProtocolMismatch = errors.New("sdtagent IPC protocol mismatch")

// SocketPath returns the short endpoint for the current user and project.
func SocketPath(root string) (string, error) {
	canonical, err := projectconfig.CanonicalRoot(root)
	if err != nil {
		return "", err
	}
	dir, err := runtimeDir()
	if err != nil {
		return "", err
	}
	identity := fmt.Sprintf("%d\x00%s", os.Getuid(), canonical)
	digest := sha256.Sum256([]byte(identity))
	return filepath.Join(dir, hex.EncodeToString(digest[:16])+".sock"), nil
}

// Listen creates the project socket after checking the private runtime
// directory and refusing to replace an endpoint owned by a live listener.
func Listen(root string) (*net.UnixListener, error) {
	path, err := SocketPath(root)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	returnListener := (*net.UnixListener)(nil)
	err = filelock.WithLock(filepath.Join(dir, "startup.lock"), func() error {
		if err := removeStaleSocket(path); err != nil {
			return err
		}
		listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
		if err != nil {
			return err
		}
		if err := os.Chmod(path, 0o600); err != nil {
			_ = listener.Close() //nolint:errcheck // returning the chmod error is authoritative
			_ = os.Remove(path)  //nolint:errcheck // remove only the endpoint just created
			return err
		}
		returnListener = listener
		return nil
	})
	if err != nil {
		return nil, err
	}
	return returnListener, nil
}

// Cleanup closes the listener and removes its socket path.
func Cleanup(listener *net.UnixListener) {
	if listener == nil {
		return
	}
	path := listener.Addr().String()
	_ = listener.Close() //nolint:errcheck // cleanup is best-effort after server shutdown
	_ = os.Remove(path)  //nolint:errcheck // cleanup is best-effort after server shutdown
}

// Client returns an HTTP client whose transport connects only to this
// project's Unix socket.
func Client(root string) (*http.Client, error) {
	path, err := SocketPath(root)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}
	return &http.Client{Transport: transport}, nil
}

// Probe verifies that the project endpoint is serving the expected protocol.
func Probe(ctx context.Context, root string) error {
	var health struct {
		Protocol int `json:"protocol"`
	}
	if err := GetJSON(ctx, root, "/v1/health", &health); err != nil {
		return err
	}
	if health.Protocol != ProtocolVersion {
		return ErrProtocolMismatch
	}
	return nil
}

// GetJSON performs a version-checked GET and decodes its bounded JSON response.
func GetJSON(ctx context.Context, root, endpoint string, target any) error {
	if len(endpoint) < len(apiPrefix) || endpoint[:len(apiPrefix)] != apiPrefix {
		return fmt.Errorf("unsupported sdtagent IPC endpoint %q", endpoint)
	}
	client, err := Client(root)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://sdtagent"+endpoint, nil)
	if err != nil {
		return err
	}
	request.Header.Set("X-SDT-Protocol", fmt.Sprint(ProtocolVersion))
	return doJSON(request, client, endpoint, target)
}

// PostJSON sends a versioned JSON mutation and decodes its durable receipt.
func PostJSON(ctx context.Context, root, endpoint string, payload, target any) error {
	if len(endpoint) < len(apiPrefix) || endpoint[:len(apiPrefix)] != apiPrefix {
		return fmt.Errorf("unsupported sdtagent IPC endpoint %q", endpoint)
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	client, err := Client(root)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://sdtagent"+endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-SDT-Protocol", fmt.Sprint(ProtocolVersion))
	return doJSON(request, client, endpoint, target)
}

// OpenStream opens a version-checked response whose body remains owned by the
// caller. The returned body closes the per-request transport when the stream ends.
func OpenStream(ctx context.Context, root, endpoint string) (io.ReadCloser, error) {
	if len(endpoint) < len(apiPrefix) || endpoint[:len(apiPrefix)] != apiPrefix {
		return nil, fmt.Errorf("unsupported sdtagent IPC endpoint %q", endpoint)
	}
	client, err := Client(root)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://sdtagent"+endpoint, nil)
	if err != nil {
		client.CloseIdleConnections()
		return nil, err
	}
	request.Header.Set("X-SDT-Protocol", fmt.Sprint(ProtocolVersion))
	response, err := client.Do(request)
	if err != nil {
		client.CloseIdleConnections()
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		_ = response.Body.Close() //nolint:errcheck // Close the rejected response before returning the protocol error.
		client.CloseIdleConnections()
		return nil, fmt.Errorf("sdtagent IPC GET %s returned %s", endpoint, response.Status)
	}
	if response.Header.Get("X-SDT-Protocol") != fmt.Sprint(ProtocolVersion) {
		_ = response.Body.Close() //nolint:errcheck // Close the rejected response before returning the protocol error.
		client.CloseIdleConnections()
		return nil, ErrProtocolMismatch
	}
	return &streamBody{ReadCloser: response.Body, closeIdle: client.CloseIdleConnections}, nil
}

type streamBody struct {
	io.ReadCloser
	closeIdle func()
}

func (body *streamBody) Close() error {
	err := body.ReadCloser.Close()
	body.closeIdle()
	return err
}

func doJSON(request *http.Request, client *http.Client, endpoint string, target any) error {
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close() //nolint:errcheck // response body is read to EOF below
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("sdtagent IPC GET %s returned %s", endpoint, response.Status)
	}
	if response.Header.Get("X-SDT-Protocol") != fmt.Sprint(ProtocolVersion) {
		return ErrProtocolMismatch
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(target); err != nil {
		return fmt.Errorf("decode sdtagent IPC response: %w", err)
	}
	return nil
}

func runtimeDir() (string, error) {
	base, err := filepath.EvalSymlinks("/tmp")
	if err != nil {
		return "", fmt.Errorf("resolve temporary runtime directory: %w", err)
	}
	info, err := os.Stat(base)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("runtime directory %s is a symlink", base)
	}
	if !ownedByRoot(info) {
		return "", fmt.Errorf("runtime directory %s is not owned by root", base)
	}
	dir := filepath.Join(base, fmt.Sprintf("sdt-%d", os.Getuid()))
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	info, err = os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !ownedByCurrentUser(info) {
		return "", fmt.Errorf("refusing unsafe runtime directory %s", dir)
	}
	if info.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // owner-only directory permissions are required for socket privacy
			return "", fmt.Errorf("secure runtime directory: %w", err)
		}
	}
	return dir, nil
}

func removeStaleSocket(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket == 0 || !ownedByCurrentUser(info) {
		return fmt.Errorf("refusing to replace unsafe IPC endpoint %s", path)
	}
	conn, dialErr := net.DialTimeout("unix", path, 150*time.Millisecond)
	if dialErr == nil {
		_ = conn.Close() //nolint:errcheck // the probe only needs to detect a live listener
		return fmt.Errorf("sdtagent IPC endpoint is already active at %s", path)
	}
	if !errors.Is(dialErr, syscall.ECONNREFUSED) {
		return fmt.Errorf("cannot verify stale IPC endpoint %s: %w", path, dialErr)
	}
	return os.Remove(path)
}

func ownedByCurrentUser(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Getuid()
}

func ownedByRoot(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == 0
}
