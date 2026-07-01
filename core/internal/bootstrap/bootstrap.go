// Package bootstrap provides HTTP clients that resolve hostnames via fixed public
// DNS servers instead of the operating system's resolver.
//
// The daemon needs this because it *is* the OS resolver once system DNS is pointed
// at it. Resolving its own outbound hostnames (DoH endpoints, blocklist source
// hosts) through the system resolver would loop straight back into the daemon and
// deadlock — which is exactly what took DNS down after a restart. Dialing fixed
// upstreams by IP breaks that cycle.
package bootstrap

import (
	"context"
	"net"
	"net/http"
	"time"
)

// dnsServers are the plaintext DNS servers used to resolve the daemon's own
// outbound hostnames. They are dialed by IP, so they never depend on (and never
// loop back through) the system resolver. Tried in order, with failover.
var dnsServers = []string{"1.1.1.1:53", "8.8.8.8:53"}

// resolver looks names up via dnsServers rather than the OS configuration.
var resolver = &net.Resolver{
	PreferGo: true,
	// The address the OS would use is ignored; we always dial our fixed servers.
	Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		var lastErr error
		for _, srv := range dnsServers {
			conn, err := d.DialContext(ctx, network, srv)
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		return nil, lastErr
	},
}

// HTTPClient returns an *http.Client whose hostname lookups go to the fixed
// bootstrap DNS servers instead of the system resolver.
func HTTPClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, Resolver: resolver}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext:           dialer.DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          100,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: time.Second,
		},
	}
}
