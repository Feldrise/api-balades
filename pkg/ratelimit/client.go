package ratelimit

import (
	"net"
	"net/http"
	"strings"
)

// ClientIP returns the address of the client of the request. Behind the
// reverse proxy, which reaches the API from the private network, it is the
// address the proxy appended to X-Forwarded-For (the last one: those before
// it are written by the client, who may forge them), or X-Real-IP. A request
// from a public address comes straight from its client: what it forwards is
// ignored.
func ClientIP(r *http.Request) string {
	peer := r.RemoteAddr
	if host, _, err := net.SplitHostPort(peer); err == nil {
		peer = host
	}

	ip := net.ParseIP(peer)
	if ip == nil || !(ip.IsPrivate() || ip.IsLoopback()) {
		return peer
	}

	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		addresses := strings.Split(forwarded, ",")
		if last := strings.TrimSpace(addresses[len(addresses)-1]); net.ParseIP(last) != nil {
			return last
		}
	}
	if real := strings.TrimSpace(r.Header.Get("X-Real-IP")); net.ParseIP(real) != nil {
		return real
	}
	return peer
}
