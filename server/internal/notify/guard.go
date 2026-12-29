// Package notify sends queued PVMSS events to the webhook an administrator
// configured.
package notify

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"syscall"
)

var (
	// ErrInvalidURL reports a webhook URL PVMSS cannot use.
	ErrInvalidURL = errors.New("invalid webhook url")
	// ErrBlockedAddress reports a destination PVMSS refuses to contact.
	ErrBlockedAddress = errors.New("webhook address not allowed")
)

func prefixes(values ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(values))
	for i, value := range values {
		out[i] = netip.MustParsePrefix(value)
	}

	return out
}

var (
	// neverAllowed are the addresses no setting opens: this host, link-local
	// and cloud metadata services, and ranges that are not destinations.
	neverAllowed = prefixes(
		"0.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15",
		"198.51.100.0/24", "203.0.113.0/24", "224.0.0.0/4", "240.0.0.0/4",
		"100.100.100.200/32", // Alibaba Cloud metadata
		"168.63.129.16/32",   // Azure host services
		"::/96", "fe80::/10", "fec0::/10", "ff00::/8", "64:ff9b:1::/48", "2001::/32", "2001:db8::/32", "2002::/16",
		"fd00:ec2::/32", // AWS metadata
	)
	// privateRanges need the administrator's explicit option.
	privateRanges = prefixes("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "fc00::/7")
	// nat64 embeds an IPv4 address in its last four bytes.
	nat64 = netip.MustParsePrefix("64:ff9b::/96")
)

// checkAddress refuses the addresses a webhook must not reach.
func checkAddress(addr netip.Addr, allowPrivate bool) error {
	addr = addr.Unmap().WithZone("")

	if nat64.Contains(addr) {
		raw := addr.As16()
		addr = netip.AddrFrom4([4]byte(raw[12:]))
	}

	if !addr.IsValid() || containsAddr(neverAllowed, addr) || (!allowPrivate && containsAddr(privateRanges, addr)) {
		return ErrBlockedAddress
	}

	return nil
}

func containsAddr(ranges []netip.Prefix, addr netip.Addr) bool {
	for _, prefix := range ranges {
		if prefix.Contains(addr) {
			return true
		}
	}

	return false
}

// ValidateURL checks a webhook URL before it is stored. Host names are checked
// when connecting, on the address they resolve to. Plain http is accepted only
// with the private network option. Errors never quote the URL.
func ValidateURL(raw string, allowPrivate bool) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" {
		return ErrInvalidURL
	}

	if parsed.Scheme != "https" && (parsed.Scheme != "http" || !allowPrivate) {
		return ErrInvalidURL
	}

	if addr, err := netip.ParseAddr(parsed.Hostname()); err == nil {
		return checkAddress(addr, allowPrivate)
	}

	return nil
}

// guardedDialer checks the address of every connection after DNS resolution,
// so a name that resolves to a refused address is refused too.
func guardedDialer(check func(netip.Addr) error) *net.Dialer {
	return &net.Dialer{
		Timeout: sendTimeout,
		ControlContext: func(_ context.Context, _, address string, _ syscall.RawConn) error {
			target, err := netip.ParseAddrPort(address)
			if err != nil {
				return ErrBlockedAddress
			}

			return check(target.Addr())
		},
	}
}
