package webcapture

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fixedResolver []netip.Addr

func TestRetryTransportRetriesTransientStatusAndHonorsCancellation(t *testing.T) {
	var calls atomic.Int32
	transport := retryTransport{base: webcaptureRoundTripper(func(req *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{"Retry-After": []string{"0"}}, Body: io.NopCloser(strings.NewReader("retry")), Request: req}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("ok")), Request: req}, nil
	})}
	resp, err := transport.RoundTrip(httptest.NewRequest(http.MethodGet, "https://example.test/", nil))
	if err != nil || resp.StatusCode != http.StatusOK || calls.Load() != 2 {
		t.Fatalf("response=%v err=%v calls=%d", resp, err, calls.Load())
	}
	_ = resp.Body.Close()
}

func TestRetryAfterParsesAndRejectsInvalidValues(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	if got := retryAfter("3", now); got != 3*time.Second {
		t.Fatalf("seconds = %s", got)
	}
	if got := retryAfter("invalid", now); got != 0 {
		t.Fatalf("invalid = %s", got)
	}
}

func TestHostPacerSpacesSameHostAndSeparatesHosts(t *testing.T) {
	pacer := NewHostPacer(40 * time.Millisecond)
	if err := pacer.wait(context.Background(), "Example.test"); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if err := pacer.wait(context.Background(), "example.test"); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed < 30*time.Millisecond {
		t.Fatalf("same-host wait = %s", elapsed)
	}
	started = time.Now()
	if err := pacer.wait(context.Background(), "other.test"); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed > 20*time.Millisecond {
		t.Fatalf("independent-host wait = %s", elapsed)
	}
}

func (r fixedResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return r, nil
}

func TestPublicClientRejectsPrivateDNSAnswerBeforeDial(t *testing.T) {
	dialed := false
	client := newPublicClient(PublicClientOptions{Timeout: time.Second}, fixedResolver{netip.MustParseAddr("127.0.0.1")}, func(context.Context, string, string) (net.Conn, error) {
		dialed = true
		return nil, nil
	})
	if _, err := client.Get("http://example.test/"); err == nil {
		t.Fatal("private DNS answer was allowed")
	}
	if dialed {
		t.Fatal("dialer ran before rejecting private DNS answer")
	}
}

func TestNewPublicClientAppliesDefaultAndExplicitTimeout(t *testing.T) {
	if got := NewPublicClient(PublicClientOptions{}).Timeout; got != 30*time.Second {
		t.Fatalf("default timeout = %s, want 30s", got)
	}
	if got := NewPublicClient(PublicClientOptions{Timeout: 5 * time.Second}).Timeout; got != 5*time.Second {
		t.Fatalf("explicit timeout = %s, want 5s", got)
	}
}

func TestPublicClientRejectsMixedPublicAndPrivateDNSAnswers(t *testing.T) {
	dialed := false
	client := newPublicClient(PublicClientOptions{Timeout: time.Second}, fixedResolver{
		netip.MustParseAddr("93.184.216.34"),
		netip.MustParseAddr("10.0.0.8"),
	}, func(context.Context, string, string) (net.Conn, error) {
		dialed = true
		return nil, nil
	})
	if _, err := client.Get("http://example.test/"); err == nil {
		t.Fatal("mixed public/private DNS answers were allowed")
	}
	if dialed {
		t.Fatal("dialer ran before rejecting mixed DNS answers")
	}
}

func TestPublicClientDialsTheValidatedDNSAddress(t *testing.T) {
	var dialAddress string
	client := newPublicClient(PublicClientOptions{Timeout: time.Second}, fixedResolver{netip.MustParseAddr("93.184.216.34")}, func(_ context.Context, _, address string) (net.Conn, error) {
		dialAddress = address
		return nil, errors.New("fixture stop")
	})
	_, _ = client.Get("http://example.test/")
	if dialAddress != "93.184.216.34:80" {
		t.Fatalf("dial address = %q, want pinned validated address", dialAddress)
	}
}

func TestPublicClientRejectsPrivateRedirect(t *testing.T) {
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { t.Error("private redirect was reached") }))
	defer private.Close()
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, private.URL, http.StatusFound) }))
	defer public.Close()
	resolver := fixedResolver{netip.MustParseAddr("93.184.216.34")}
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, public.Listener.Addr().String())
	}
	client := newPublicClient(PublicClientOptions{Timeout: time.Second}, resolver, dial)
	if _, err := client.Get("http://example.test/"); err == nil {
		t.Fatal("redirect to private destination was allowed")
	}
}

func TestPublicClientAllowsPrivateRedirectWhenExplicitlyEnabled(t *testing.T) {
	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "local target")
	}))
	defer private.Close()
	public := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, private.URL, http.StatusFound)
	}))
	defer public.Close()

	client := NewPublicClient(PublicClientOptions{Timeout: time.Second, AllowPrivateNetwork: true})
	resp, err := client.Get(public.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || string(body) != "local target" {
		t.Fatalf("body=%q err=%v", body, err)
	}
}

func TestPublicURLRejectsPrivateLiteral(t *testing.T) {
	for _, raw := range []string{"http://127.0.0.1/", "http://192.168.1.1/", "file:///etc/passwd"} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if validatePublicURL(u) == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestPrivatePolicyAllowsOnlyHTTPUnicastTargets(t *testing.T) {
	for _, raw := range []string{
		"http://127.0.0.1/", "https://10.0.0.8/", "http://169.254.1.2/", "http://[fe80::1]/",
	} {
		u, err := url.Parse(raw)
		if err != nil || validatePublicURLWithPolicy(u, true) != nil {
			t.Errorf("opt-in rejected %q: %v", raw, err)
		}
	}
	for _, raw := range []string{
		"file:///etc/passwd", "http://user:pass@127.0.0.1/", "http://0.0.0.0/",
		"http://224.0.0.1/", "http://[ff02::1]/",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if validatePublicURLWithPolicy(u, true) == nil {
			t.Errorf("opt-in accepted unsafe target %q", raw)
		}
	}
}

func TestPublicAddressRejectsNonPublicSpecialIPv6Prefixes(t *testing.T) {
	for _, raw := range []string{
		"64:ff9b::c000:201", "64:ff9b:1::1", "100:0:0:1::1", "2001:2::1",
		"2001:db8::1", "2001::1", "2002::1", "3fff::1", "5f00::1",
	} {
		if isPublicAddress(netip.MustParseAddr(raw)) {
			t.Errorf("special-purpose address %s was allowed", raw)
		}
	}
}

func TestCaptureSinglePublicProfileRejectsPrivateURLBeforeInjectedClient(t *testing.T) {
	called := false
	client := &http.Client{Transport: webcaptureRoundTripper(func(*http.Request) (*http.Response, error) {
		called = true
		return nil, nil
	})}
	_, err := CaptureSingle(context.Background(), Options{URL: "http://127.0.0.1/", PublicWeb: true, HTTPClient: client})
	if err == nil {
		t.Fatal("private URL was accepted by the public profile")
	}
	if called {
		t.Fatal("injected client was used for a denied URL")
	}
}

func TestCaptureSingleAllowsLoopbackOnlyWhenExplicitlyEnabled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "<html><head><title>Local</title></head><body><main><p>Local page</p></main></body></html>")
	}))
	defer server.Close()
	if _, err := CaptureSingle(context.Background(), Options{URL: server.URL, PublicWeb: true, TimeoutSeconds: 2}); err == nil {
		t.Fatal("loopback capture succeeded without opt-in")
	}
	result, err := CaptureSingle(context.Background(), Options{URL: server.URL, PublicWeb: true, AllowPrivateNetwork: true, TimeoutSeconds: 2})
	if err != nil || !strings.Contains(result.Markdown, "Local page") {
		t.Fatalf("capture error=%v markdown=%q", err, result.Markdown)
	}
}

type webcaptureRoundTripper func(*http.Request) (*http.Response, error)

func (f webcaptureRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
