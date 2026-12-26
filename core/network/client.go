//go:build !js

package network

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"syscall"
	"time"
)

const (
	connectTimeout = 5 * time.Second
	idleTimeout    = 90 * time.Second
)

// Client returns an HTTP client whose every request, including redirects, is
// checked against the current settings.
func (p *Policy) Client(purpose Purpose) *http.Client {
	t := &transport{policy: p, purpose: purpose, scoped: map[Scope]*http.Transport{}}
	p.OnChange(t.CloseIdleConnections)
	return &http.Client{Transport: t}
}

// transport keeps a connection pool per scope, so a connection opened under
// looser settings is never reused under stricter ones.
type transport struct {
	policy  *Policy
	purpose Purpose

	mu     sync.Mutex
	scoped map[Scope]*http.Transport
}

func (t *transport) RoundTrip(r *http.Request) (*http.Response, error) {
	scope := t.policy.Scope(t.purpose)
	host := r.URL.Hostname()
	if scope == Nowhere || scope == ThisComputer && !isThisComputer(host) {
		if r.Body != nil {
			r.Body.Close()
		}
		return nil, t.policy.blocked(t.purpose, host)
	}
	return t.forScope(scope).RoundTrip(r)
}

func (t *transport) CloseIdleConnections() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, scoped := range t.scoped {
		scoped.CloseIdleConnections()
	}
}

func (t *transport) forScope(scope Scope) *http.Transport {
	t.mu.Lock()
	defer t.mu.Unlock()
	if existing := t.scoped[scope]; existing != nil {
		return existing
	}
	dialer := &net.Dialer{
		Timeout: connectTimeout,
		// Control sees the address after DNS, right before connecting.
		Control: func(_, address string, _ syscall.RawConn) error {
			target, err := netip.ParseAddrPort(address)
			if err != nil {
				return err
			}
			if !scope.contains(target.Addr()) {
				return t.policy.blocked(t.purpose, target.Addr().String())
			}
			return nil
		},
	}
	created := &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			if scope == ThisComputer && net.ParseIP(host) == nil {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort("127.0.0.1", port))
				if err != nil {
					conn, err = dialer.DialContext(ctx, network, net.JoinHostPort("::1", port))
				}
				return conn, err
			}
			return dialer.DialContext(ctx, network, address)
		},
		TLSHandshakeTimeout: connectTimeout,
		IdleConnTimeout:     idleTimeout,
		ForceAttemptHTTP2:   true,
	}
	// A proxy hides the real destination from the address check.
	if scope == Anywhere {
		created.Proxy = http.ProxyFromEnvironment
	}
	t.scoped[scope] = created
	return created
}
