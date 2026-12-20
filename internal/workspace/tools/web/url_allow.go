// Package web exposes network access to the model as tools.
//
// It complements the file tools: `webfetch` reads a public page and hands back
// its article text as markdown, so the model can consult documentation the
// workspace does not carry.
package web

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
)

// ErrDisallowedURL reports an address that must not be fetched.
//
// A server that fetches arbitrary URLs on the model's behalf is exactly the
// shape of a server-side request forgery: the model reads `http://127.0.0.1:4007`
// or a cloud metadata endpoint and the answer becomes prompt content. Every hop
// of a redirect is judged by the same rule.
var ErrDisallowedURL = errors.New("url is not allowed for fetch")

var blockedIPPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),      // "This network" (routes to loopback on Linux)
	netip.MustParsePrefix("100.64.0.0/10"),  // RFC 6598 CGNAT / Tailscale / Alibaba metadata
	netip.MustParsePrefix("169.254.0.0/16"), // Link-local / cloud metadata
	netip.MustParsePrefix("192.0.0.0/24"),   // IETF protocol assignments
	netip.MustParsePrefix("192.0.2.0/24"),   // TEST-NET-1
	netip.MustParsePrefix("198.18.0.0/15"),  // Benchmarking
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("224.0.0.0/4"),  // Multicast
	netip.MustParsePrefix("240.0.0.0/4"),  // Reserved / broadcast
	netip.MustParsePrefix("::/96"),        // Deprecated IPv4-compatible IPv6 (e.g., ::127.0.0.1)
	netip.MustParsePrefix("64:ff9b::/96"), // NAT64 well-known prefix
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),      // Discard-only
	netip.MustParsePrefix("2001:db8::/32"), // Documentation
	netip.MustParsePrefix("fc00::/7"),      // Unique local
	netip.MustParsePrefix("fe80::/10"),     // Link-local
	netip.MustParsePrefix("ff00::/8"),      // Multicast
}

// ValidateFetchURL checks scheme, host, and that DNS resolution yields only
// public IPs.
func ValidateFetchURL(ctx context.Context, raw string) (*url.URL, error) {
	return validateFetchURL(ctx, raw, true)
}

// validateFetchURL applies the request checks and, when validateIP is true,
// the private/reserved-address guard (including host checks and DNS lookup).
func validateFetchURL(ctx context.Context, raw string, validateIP bool) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("empty url")
	}

	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("%w: scheme %q", ErrDisallowedURL, u.Scheme)
	}
	// Credentials in the address would be forwarded to whatever the host is.
	if u.User != nil {
		return nil, fmt.Errorf("%w: userinfo in url", ErrDisallowedURL)
	}

	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return nil, fmt.Errorf("%w: empty host", ErrDisallowedURL)
	}
	if !validateIP {
		return u, nil
	}
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return nil, fmt.Errorf("%w: localhost", ErrDisallowedURL)
	}
	if strings.HasSuffix(strings.ToLower(host), ".local") {
		return nil, fmt.Errorf("%w: .local host", ErrDisallowedURL)
	}
	if err := verifyHostIPs(ctx, host); err != nil {
		return nil, err
	}

	return u, nil
}

// verifyHostIPs resolves a host and refuses it when any answer is not public.
func verifyHostIPs(ctx context.Context, host string) error {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if ip := net.ParseIP(host); ip != nil {
		return checkIPAllowed(ip)
	}

	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return fmt.Errorf("dns lookup: %w", err)
	}
	if len(ips) == 0 {
		return fmt.Errorf("%w: no IPs for host", ErrDisallowedURL)
	}
	for _, ia := range ips {
		if err := checkIPAllowed(ia.IP); err != nil {
			return err
		}
	}

	return nil
}

// checkIPAllowed refuses loopback, private, link-local, multicast, reserved and shared address space.
func checkIPAllowed(ip net.IP) error {
	if ip == nil {
		return fmt.Errorf("%w: nil ip", ErrDisallowedURL)
	}
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return fmt.Errorf("%w: invalid ip %s", ErrDisallowedURL, ip)
	}
	return checkAddrAllowed(addr)
}

func checkAddrAllowed(addr netip.Addr) error {
	addr = addr.Unmap()
	if !addr.IsValid() || !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.IsLoopback() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsUnspecified() ||
		addr.IsMulticast() || addr.IsInterfaceLocalMulticast() {
		return fmt.Errorf("%w: non-public ip %s", ErrDisallowedURL, addr)
	}
	for _, prefix := range blockedIPPrefixes {
		if prefix.Contains(addr) {
			return fmt.Errorf("%w: blocked ip range %s", ErrDisallowedURL, addr)
		}
	}
	return nil
}
