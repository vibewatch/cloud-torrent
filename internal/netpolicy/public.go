// Package netpolicy confines untrusted HTTP destinations to the public internet.
package netpolicy

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"
)

// ErrDisallowedDestination is returned when an outbound target resolves to or
// names a non-public, loopback, private, link-local, or reserved destination.
var ErrDisallowedDestination = errors.New("private or reserved destination is not allowed")

var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001::/32"), netip.MustParsePrefix("2001:2::/48"),
	netip.MustParsePrefix("2001:10::/28"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("::ffff:0:0:0/96"),
}

var disallowedHostSuffixes = []string{
	".localhost",
	".local",
	".localdomain",
	".internal",
	".home.arpa",
	".arpa",
	".lan",
	".intranet",
	".corp",
	".private",
}

func PublicIP(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
		return false
	}
	for _, prefix := range reserved {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func isDisallowedHostname(host string) bool {
	h := strings.TrimRight(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" || strings.ContainsAny(h, " \t\r\n/@\\") {
		return true
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		return !PublicIP(ip)
	}
	if h == "localhost" {
		return true
	}
	for _, suffix := range disallowedHostSuffixes {
		if strings.HasSuffix(h, suffix) {
			return true
		}
	}
	dot := strings.LastIndexByte(h, '.')
	if dot <= 0 || dot == len(h)-1 {
		return true
	}
	tld := h[dot+1:]
	// Reject non-canonical numeric/octal/hex IPv4 forms (e.g. 127.1, 0177.0.0.1);
	// public DNS TLDs never begin with an ASCII digit.
	if tld[0] >= '0' && tld[0] <= '9' {
		return true
	}
	return false
}

// ValidatePublicHost rejects non-public IP literals, local/internal hostnames,
// and domains whose DNS answers include any private, loopback, or reserved IP.
func ValidatePublicHost(ctx context.Context, host string) error {
	return validatePublicHost(ctx, host, net.DefaultResolver.LookupNetIP)
}

func validatePublicHost(
	ctx context.Context,
	host string,
	resolve func(context.Context, string, string) ([]netip.Addr, error),
) error {
	h := strings.TrimRight(strings.ToLower(strings.TrimSpace(host)), ".")
	if isDisallowedHostname(h) {
		return ErrDisallowedDestination
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		if !PublicIP(ip) {
			return ErrDisallowedDestination
		}
		return nil
	}
	ips, err := resolve(ctx, "ip", h)
	if err != nil {
		return err
	}
	if len(ips) == 0 {
		return errors.New("no address found")
	}
	for _, ip := range ips {
		if !PublicIP(ip) {
			return ErrDisallowedDestination
		}
	}
	return nil
}

func DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 4 * time.Second}
	return dialPublic(ctx, network, address, net.DefaultResolver.LookupNetIP, dialer.DialContext)
}

// WrapDialContext enforces PublicIP resolution and IP pinning on top of a custom dialer.
func WrapDialContext(dial func(context.Context, string, string) (net.Conn, error)) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		return dialPublic(ctx, network, address, net.DefaultResolver.LookupNetIP, dial)
	}
}

func dialPublic(ctx context.Context, network, address string,
	resolve func(context.Context, string, string) ([]netip.Addr, error),
	dial func(context.Context, string, string) (net.Conn, error)) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if isDisallowedHostname(host) {
		return nil, ErrDisallowedDestination
	}
	ips, err := resolve(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		if !PublicIP(ip) {
			return nil, ErrDisallowedDestination
		}
	}
	var last error = errors.New("no address found")
	for _, ip := range ips {
		// Connect to the validated address, never resolve the hostname again.
		conn, err := dial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
		last = err
	}
	return nil, last
}
