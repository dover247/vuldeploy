package web

// Client addresses and the scheme behind a reverse proxy. Forwarding
// headers are believed only when the TCP peer is one of trusted_proxies;
// from anyone else they are ignored, so a client cannot choose the address
// that the lockout, the audit log and session checks see.

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// peerAddr is the TCP peer of a request.
func peerAddr(r *http.Request) (netip.Addr, string) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, host
	}
	a = a.Unmap()
	return a, a.String()
}

func (s *Server) trusted(a netip.Addr) bool {
	if !a.IsValid() {
		return false
	}
	for _, p := range s.S.TrustedProxies {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// parseHop parses one X-Forwarded-For entry: an address, perhaps with a
// port or in brackets.
func parseHop(v string) (netip.Addr, bool) {
	v = strings.TrimSpace(v)
	if a, err := netip.ParseAddr(v); err == nil {
		return a.Unmap(), true
	}
	if ap, err := netip.ParseAddrPort(v); err == nil {
		return ap.Addr().Unmap(), true
	}
	if a, err := netip.ParseAddr(strings.Trim(v, "[]")); err == nil {
		return a.Unmap(), true
	}
	return netip.Addr{}, false
}

// resolveClient returns the client's address, the TCP peer's address and
// whether the client used HTTPS. Behind trusted proxies the client is the
// right-most X-Forwarded-For hop that is not itself a trusted proxy:
// entries to its left were written by the client and may be forged.
func (s *Server) resolveClient(r *http.Request) (client, peer string, https bool) {
	pa, peer := peerAddr(r)
	https = r.TLS != nil
	if !s.trusted(pa) {
		return peer, peer, https
	}
	if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
		first, _, _ := strings.Cut(proto, ",")
		if strings.EqualFold(strings.TrimSpace(first), "https") {
			https = true
		}
	}
	if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
		hops := strings.Split(strings.Join(xff, ","), ",")
		client := pa
		for i := len(hops) - 1; i >= 0; i-- {
			a, ok := parseHop(hops[i])
			if !ok {
				break // garbage: keep the last address a trusted proxy vouched for
			}
			client = a
			if !s.trusted(a) {
				break
			}
		}
		return client.String(), peer, https
	}
	if a, ok := parseHop(r.Header.Get("X-Real-IP")); ok {
		return a.String(), peer, https
	}
	return peer, peer, https
}

// clientIP is the client's address as resolved for this request.
func clientIP(r *http.Request) string {
	if info := infoOf(r); info.ip != "" {
		return info.ip
	}
	_, peer := peerAddr(r)
	return peer
}
