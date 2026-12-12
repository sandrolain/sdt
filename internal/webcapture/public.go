package webcapture

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type PublicClientOptions struct {
	Timeout time.Duration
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
	transport := &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		if _, err := strconv.Atoi(port); err != nil {
			return nil, fmt.Errorf("invalid port")
		}
		ips, err := netip.ParseAddr(strings.Trim(host, "[]"))
		if err == nil {
			if !isPublicAddress(ips) {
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
				if !isPublicAddress(ip) {
					return nil, fmt.Errorf("non-public destination denied")
				}
			}
			ips = resolved[0]
		}
		return dial(ctx, network, net.JoinHostPort(ips.String(), port))
	}, MaxIdleConnsPerHost: 2}
	return &http.Client{Transport: transport, Timeout: opts.Timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("too many redirects")
		}
		return validatePublicURL(req.URL)
	}}
}

func validatePublicURL(u *url.URL) error {
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Hostname() == "" {
		return fmt.Errorf("invalid public URL")
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !isPublicAddress(ip) {
		return fmt.Errorf("non-public destination denied")
	}
	return nil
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
