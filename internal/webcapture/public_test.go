package webcapture

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"
	"time"
)

type fixedResolver []netip.Addr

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

type webcaptureRoundTripper func(*http.Request) (*http.Response, error)

func (f webcaptureRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
