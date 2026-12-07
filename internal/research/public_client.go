package research

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"
)

// sharedClient is the client used when a caller passes none. It is built once,
// so repeated Read and Find calls share one transport, its connections and the
// robots rules it has learned.
var sharedClient = sync.OnceValue(PublicClient)

// PublicClient connects only to addresses in public Internet ranges, including after redirects.
func PublicClient() *http.Client {
	return RespectSources(publicClient(net.DefaultResolver.LookupNetIP, (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext))
}

func publicClient(resolve func(context.Context, string, string) ([]netip.Addr, error), connect func(context.Context, string, string) (net.Conn, error)) *http.Client {
	transport := &http.Transport{
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          32,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			ip, err := netip.ParseAddr(host)
			addresses := []netip.Addr{ip}
			if err != nil {
				addresses, err = resolve(ctx, "ip", host)
				if err != nil {
					return nil, err
				}
			}
			for _, ip := range addresses {
				if !publicAddress(ip) {
					return nil, fmt.Errorf("destination %q does not resolve exclusively to public IP addresses", host)
				}
			}
			var failures []error
			for _, ip := range addresses {
				// Connect to the exact checked address while retaining the original HTTP host and TLS SNI.
				conn, err := connect(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
				if err == nil {
					return conn, nil
				}
				failures = append(failures, err)
			}
			if len(failures) == 0 {
				return nil, fmt.Errorf("no IP addresses for destination %q", host)
			}
			return nil, errors.Join(failures...)
		},
	}
	return &http.Client{
		Transport: transport,
		// Include time for robots rules, per-origin serialization, and publisher crawl delays.
		Timeout: 90 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			if !WebURL(req.URL.String()) || via[0].URL.Scheme == "https" && req.URL.Scheme != "https" || loginPage(req.URL.Path) {
				return errors.New("redirect does not use a public HTTP URL")
			}
			return nil
		},
	}
}

var reservedIPv4 = mustPrefixes(
	"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24",
	"192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
)
var reservedIPv6 = mustPrefixes("2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20")
var globalIPv6 = netip.MustParsePrefix("2000::/3")

func mustPrefixes(values ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(values))
	for _, value := range values {
		out = append(out, netip.MustParsePrefix(value))
	}
	return out
}

func publicAddress(ip netip.Addr) bool {
	if ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	excluded := reservedIPv4
	if ip.Is6() {
		if !globalIPv6.Contains(ip) {
			return false
		}
		excluded = reservedIPv6
	}
	for _, prefix := range excluded {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}
