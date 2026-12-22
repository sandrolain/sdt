package webcapture

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type PublicClientOptions struct {
	Timeout             time.Duration
	Pacer               *HostPacer
	AllowPrivateNetwork bool
}

type HostPacer struct {
	mu       sync.Mutex
	interval time.Duration
	next     map[string]time.Time
}

func NewHostPacer(interval time.Duration) *HostPacer {
	if interval <= 0 {
		interval = 200 * time.Millisecond
	}
	return &HostPacer{interval: interval, next: make(map[string]time.Time)}
}

func (p *HostPacer) wait(ctx context.Context, host string) error {
	now := time.Now()
	host = strings.ToLower(host)
	p.mu.Lock()
	start := now
	if next := p.next[host]; next.After(start) {
		start = next
	}
	p.next[host] = start.Add(p.interval)
	p.mu.Unlock()
	if delay := time.Until(start); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

type pacedTransport struct {
	base  http.RoundTripper
	pacer *HostPacer
}

func (t pacedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.pacer.wait(req.Context(), req.URL.Hostname()); err != nil {
		return nil, err
	}
	return t.base.RoundTrip(req)
}

type publicResolver interface {
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
}
type publicDialContext func(context.Context, string, string) (net.Conn, error)

var deniedPublicPrefixes = mustPrefixes(
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
	"172.16.0.0/12", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "192.168.0.0/16",
	"198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
	"::/128", "::1/128", "::ffff:0:0/96", "64:ff9b::/96", "64:ff9b:1::/48", "100::/64",
	"100:0:0:1::/64", "2001:2::/48", "2001:db8::/32", "2001::/23", "2002::/16",
	"3fff::/20", "5f00::/16", "fc00::/7", "fe80::/10", "ff00::/8",
)

func mustPrefixes(raw ...string) []netip.Prefix {
	prefixes := make([]netip.Prefix, 0, len(raw))
	for _, value := range raw {
		prefixes = append(prefixes, netip.MustParsePrefix(value))
	}
	return prefixes
}

func NewPublicClient(opts PublicClientOptions) *http.Client {
	if opts.Timeout <= 0 {
		opts.Timeout = 30 * time.Second
	}
	return newPublicClient(opts, net.DefaultResolver, (&net.Dialer{}).DialContext)
}

func newPublicClient(opts PublicClientOptions, resolver publicResolver, dial publicDialContext) *http.Client {
	transport := newPublicTransport(opts, resolver, dial)
	var base http.RoundTripper = transport
	if opts.Pacer != nil {
		base = pacedTransport{base: base, pacer: opts.Pacer}
	}
	return &http.Client{Transport: retryTransport{base: base}, Timeout: opts.Timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("too many redirects")
		}
		return validatePublicURLWithPolicy(req.URL, opts.AllowPrivateNetwork)
	}}
}

func newPublicTransport(opts PublicClientOptions, resolver publicResolver, dial publicDialContext) *http.Transport {
	return &http.Transport{DialContext: publicDialer(opts, resolver, dial), MaxIdleConnsPerHost: 2}
}

func publicDialer(opts PublicClientOptions, resolver publicResolver, dial publicDialContext) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		if _, err := strconv.Atoi(port); err != nil {
			return nil, fmt.Errorf("invalid port")
		}
		ips, err := netip.ParseAddr(strings.Trim(host, "[]"))
		if err == nil {
			if !isAllowedAddress(ips, opts.AllowPrivateNetwork) {
				return nil, fmt.Errorf("non-public destination denied")
			}
		} else {
			resolved, err := resolver.LookupNetIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			if len(resolved) == 0 {
				return nil, fmt.Errorf("destination has no addresses")
			}
			for _, ip := range resolved {
				if !isAllowedAddress(ip, opts.AllowPrivateNetwork) {
					return nil, fmt.Errorf("non-public destination denied")
				}
			}
			ips = resolved[0]
		}
		return dial(ctx, network, net.JoinHostPort(ips.String(), port))
	}
}

type retryTransport struct{ base http.RoundTripper }

func (t retryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		resp, err := t.base.RoundTrip(req)
		if attempt >= 2 || req.Method != http.MethodGet || req.Context().Err() != nil || !retryableCaptureFailure(resp, err) {
			return resp, err
		}
		delay := time.Duration(200*(1<<attempt)) * time.Millisecond
		if resp != nil {
			if value := retryAfter(resp.Header.Get("Retry-After"), time.Now()); value > 0 {
				delay = value
			}
			if resp.Body != nil {
				_, copyErr := io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = copyErr
				closeErr := resp.Body.Close()
				_ = closeErr
			}
		}
		if delay > 2*time.Second {
			delay = 2 * time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-req.Context().Done():
			timer.Stop()
			return nil, req.Context().Err()
		}
	}
}

func retryableCaptureFailure(resp *http.Response, err error) bool {
	if err != nil {
		var networkError net.Error
		return errors.As(err, &networkError)
	}
	return resp != nil && (resp.StatusCode == 429 || resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504)
}

func retryAfter(value string, now time.Time) time.Duration {
	if seconds, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && seconds >= 0 {
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(value); err == nil && when.After(now) {
		return when.Sub(now)
	}
	return 0
}

func validatePublicURL(u *url.URL) error {
	return validatePublicURLWithPolicy(u, false)
}

func validatePublicURLWithPolicy(u *url.URL, allowPrivate bool) error {
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Hostname() == "" {
		return fmt.Errorf("invalid public URL")
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !isAllowedAddress(ip, allowPrivate) {
		return fmt.Errorf("non-public destination denied")
	}
	return nil
}

func isAllowedAddress(ip netip.Addr, allowPrivate bool) bool {
	if isPublicAddress(ip) {
		return true
	}
	if !allowPrivate || !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	if ip.Is4In6() {
		ip = ip.Unmap()
	}
	if ip.IsUnspecified() || ip.IsMulticast() {
		return false
	}
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
}

func isPublicAddress(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	if ip.Is4In6() {
		ip = ip.Unmap()
	}
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return false
	}
	for _, prefix := range deniedPublicPrefixes {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}
