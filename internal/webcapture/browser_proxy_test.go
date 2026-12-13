package webcapture

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

type browserProxyResolver struct{ addresses []netip.Addr }

func (r browserProxyResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return r.addresses, nil
}

func TestBrowserProxyAllowsPublicHTTPSThroughPinnedDial(t *testing.T) {
	var requests int
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_, _ = io.WriteString(w, "secure response")
	}))
	defer target.Close()
	proxy, err := startBrowserProxyWith(false, browserProxyResolver{addresses: []netip.Addr{netip.MustParseAddr("93.184.216.34")}}, func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, strings.TrimPrefix(target.URL, "https://"))
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeBrowserProxy(t, proxy)

	proxyURL, err := url.Parse(proxy.URL())
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL), TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec // Test server uses its generated certificate.
	response, err := client.Get("https://example.test/capture")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || string(body) != "secure response" || requests != 1 {
		t.Fatalf("response = %d %q, server requests = %d", response.StatusCode, body, requests)
	}
}

func TestBrowserProxyRejectsMixedPublicAndPrivateDNS(t *testing.T) {
	proxy, err := startBrowserProxyWith(false, browserProxyResolver{addresses: []netip.Addr{
		netip.MustParseAddr("93.184.216.34"),
		netip.MustParseAddr("127.0.0.1"),
	}}, func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("dial called for mixed public/private DNS answers")
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeBrowserProxy(t, proxy)
	proxyURL, err := url.Parse(proxy.URL())
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	response, err := client.Get("http://mixed.example.test/capture")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode < http.StatusBadRequest {
		t.Fatalf("mixed DNS status = %d", response.StatusCode)
	}
}

func TestBrowserProxyRechecksRedirectDestination(t *testing.T) {
	var privateRequests int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/private" {
			privateRequests++
			_, _ = io.WriteString(w, "private response")
			return
		}
		http.Redirect(w, r, "http://127.0.0.1:1/private", http.StatusFound)
	}))
	defer target.Close()
	proxy, err := startBrowserProxyWith(false, browserProxyResolver{addresses: []netip.Addr{netip.MustParseAddr("93.184.216.34")}}, func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, strings.TrimPrefix(target.URL, "http://"))
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeBrowserProxy(t, proxy)
	proxyURL, err := url.Parse(proxy.URL())
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	response, err := client.Get("http://example.test/capture")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusForbidden || privateRequests != 0 {
		t.Fatalf("redirect status = %d, private requests = %d", response.StatusCode, privateRequests)
	}
}

func TestBrowserProxyAllowsPublicHTTPThroughPinnedDial(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "public response")
	}))
	defer target.Close()
	proxy, err := startBrowserProxyWith(false, browserProxyResolver{addresses: []netip.Addr{netip.MustParseAddr("93.184.216.34")}}, func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, strings.TrimPrefix(target.URL, "http://"))
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeBrowserProxy(t, proxy)

	proxyURL, err := url.Parse(proxy.URL())
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	response, err := client.Get("http://example.test/capture")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK || string(body) != "public response" {
		t.Fatalf("response = %d %q", response.StatusCode, body)
	}
}

func TestBrowserProxyRejectsLoopbackHTTPAndHTTPS(t *testing.T) {
	var requests int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_, _ = io.WriteString(w, "must not be reached")
	}))
	defer target.Close()
	proxy, err := startBrowserProxy(false)
	if err != nil {
		t.Fatal(err)
	}
	defer closeBrowserProxy(t, proxy)
	proxyURL, err := url.Parse(proxy.URL())
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	response, err := client.Get(target.URL)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("loopback HTTP status = %d", response.StatusCode)
	}
	if _, err := client.Get("https" + strings.TrimPrefix(target.URL, "http")); err == nil {
		t.Fatal("HTTPS CONNECT to loopback unexpectedly succeeded")
	}
	if requests != 0 {
		t.Fatalf("loopback target received %d requests", requests)
	}
}

func closeBrowserProxy(t *testing.T, proxy *browserProxy) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := proxy.Close(ctx); err != nil {
		t.Errorf("close proxy: %v", err)
	}
}
