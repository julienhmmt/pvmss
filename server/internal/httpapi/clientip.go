package httpapi

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// clientIP extracts the request's source IP. PVMSS deploys behind a Kubernetes
// ingress, so RemoteAddr is the proxy's IP, not the user's. When
// trustedProxyHops > 0, the X-Forwarded-For header is parsed and the IP at
// position len(hops) - trustedProxyHops is selected - the first untrusted hop
// from the right. With trustedProxyHops == 0 (no trusted proxy), XFF is
// ignored and RemoteAddr is used directly. In both cases the port is stripped
// from the result.
//
// Example: XFF = "203.0.113.5, 10.0.0.1" (client, proxy1)
// - trustedProxyHops=1 → index 1 → "10.0.0.1" (trust proxy1, take its claim)
// - trustedProxyHops=2 → index 0 → "203.0.113.5" (trust both, take the client)
//
// If the XFF chain is shorter than trustedProxyHops, the request did not pass
// through every trusted proxy, so the header is client-written and
// RemoteAddr is used. If XFF is absent or
// trustedProxyHops is 0, RemoteAddr is used.
func clientIP(r *http.Request, trustedProxyHops int) string {
	if trustedProxyHops > 0 {
		if xff := strings.Join(r.Header.Values("X-Forwarded-For"), ","); xff != "" {
			hops := strings.Split(xff, ",")
			for i := range hops {
				hops[i] = strings.TrimSpace(hops[i])
			}

			if idx := len(hops) - trustedProxyHops; idx >= 0 && hops[idx] != "" {
				return hops[idx]
			}
		}
	}

	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}

	return host
}

// clientIPKey is clientIP reduced to what a rate limiter must count as one
// client. An IPv6 host owns a whole /64, so it is counted per /64; an IPv4
// address, also when mapped into IPv6, is counted alone. Logs and audit rows
// keep the full address from clientIP.
func clientIPKey(r *http.Request, trustedProxyHops int) string {
	ip := clientIP(r, trustedProxyHops)

	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}

	addr = addr.Unmap().WithZone("")
	if addr.Is4() {
		return addr.String()
	}

	return netip.PrefixFrom(addr, 64).Masked().String()
}
