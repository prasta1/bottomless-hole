// Package resolver forwards allowed DNS queries upstream over DNS-over-HTTPS,
// with a small in-memory TTL cache. Queries under a configured forward zone
// (e.g. a Tailscale tailnet's "ts.net") are instead sent to that zone's
// plain-DNS servers, since public resolvers answer NXDOMAIN for private names.
package resolver

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/miekg/dns"

	"github.com/prasta1/bottomlesshole/core/internal/bootstrap"
)

// ForwardZone routes queries for names under Zone to plain-DNS Servers
// instead of the DoH upstreams. Servers are tried in order.
type ForwardZone struct {
	Zone    string   // domain suffix, e.g. "ts.net"
	Servers []string // "host:port" plain-DNS server addresses
}

// Resolver forwards queries to one of several DoH endpoints and caches answers.
type Resolver struct {
	endpoints []string
	zones     []ForwardZone
	client    *http.Client
	udp       *dns.Client
	tcp       *dns.Client

	mu    sync.Mutex
	cache map[string]cacheEntry
	limit int
}

type cacheEntry struct {
	msg     *dns.Msg
	expires time.Time
}

// New builds a Resolver over the given DoH endpoints and forward zones.
func New(endpoints []string, zones []ForwardZone, cacheSize int) *Resolver {
	if cacheSize <= 0 {
		cacheSize = 4096
	}
	return &Resolver{
		endpoints: endpoints,
		zones:     zones,
		// Resolve DoH endpoint hostnames via bootstrap DNS, not the system
		// resolver (which is this daemon once system DNS points here).
		client: bootstrap.HTTPClient(5 * time.Second),
		udp:    &dns.Client{Net: "udp"},
		tcp:    &dns.Client{Net: "tcp"},
		cache:  make(map[string]cacheEntry, cacheSize),
		limit:  cacheSize,
	}
}

// Resolve returns an answer for req, from cache when possible.
func (r *Resolver) Resolve(ctx context.Context, req *dns.Msg) (*dns.Msg, error) {
	key := cacheKey(req)
	if m := r.getCached(key); m != nil {
		resp := m.Copy()
		resp.Id = req.Id
		return resp, nil
	}

	resp, err := r.forward(ctx, req)
	if err != nil {
		return nil, err
	}
	r.store(key, resp)
	return resp, nil
}

func (r *Resolver) forward(ctx context.Context, req *dns.Msg) (*dns.Msg, error) {
	if len(req.Question) > 0 {
		if z := r.zoneFor(req.Question[0].Name); z != nil {
			return r.forwardPlain(ctx, z, req)
		}
	}

	packed, err := req.Pack()
	if err != nil {
		return nil, err
	}
	var lastErr error
	for _, ep := range r.endpoints {
		resp, err := r.postDoH(ctx, ep, packed)
		if err != nil {
			lastErr = err
			continue
		}
		return resp, nil
	}
	return nil, fmt.Errorf("all upstreams failed: %w", lastErr)
}

// zoneFor returns the first forward zone containing name, or nil.
// IsSubDomain compares whole labels case-insensitively, so "notts.net"
// does not match zone "ts.net".
func (r *Resolver) zoneFor(name string) *ForwardZone {
	for i := range r.zones {
		if dns.IsSubDomain(dns.Fqdn(r.zones[i].Zone), name) {
			return &r.zones[i]
		}
	}
	return nil
}

// forwardPlain sends req to the zone's servers in order over UDP,
// retrying over TCP when an answer comes back truncated.
func (r *Resolver) forwardPlain(ctx context.Context, z *ForwardZone, req *dns.Msg) (*dns.Msg, error) {
	var lastErr error
	for _, srv := range z.Servers {
		resp, _, err := r.udp.ExchangeContext(ctx, req, srv)
		if err == nil && resp.Truncated {
			resp, _, err = r.tcp.ExchangeContext(ctx, req, srv)
		}
		if err != nil {
			lastErr = err
			continue
		}
		return resp, nil
	}
	return nil, fmt.Errorf("forward zone %s: all servers failed: %w", z.Zone, lastErr)
}

func (r *Resolver) postDoH(ctx context.Context, endpoint string, packed []byte) (*dns.Msg, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(packed))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/dns-message")
	httpReq.Header.Set("Accept", "application/dns-message")

	httpResp, err := r.client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer httpResp.Body.Close()
	if httpResp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("doh %s: status %d", endpoint, httpResp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(httpResp.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	resp := new(dns.Msg)
	if err := resp.Unpack(body); err != nil {
		return nil, err
	}
	return resp, nil
}

func cacheKey(m *dns.Msg) string {
	if len(m.Question) == 0 {
		return ""
	}
	q := m.Question[0]
	return fmt.Sprintf("%s|%d|%d", q.Name, q.Qtype, q.Qclass)
}

func (r *Resolver) getCached(key string) *dns.Msg {
	if key == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.cache[key]
	if !ok {
		return nil
	}
	if time.Now().After(e.expires) {
		delete(r.cache, key)
		return nil
	}
	return e.msg
}

func (r *Resolver) store(key string, msg *dns.Msg) {
	if key == "" {
		return
	}
	ttl := minTTL(msg)
	if ttl <= 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	// Naive size cap: drop an arbitrary entry when full. TODO: LRU eviction.
	if len(r.cache) >= r.limit {
		for k := range r.cache {
			delete(r.cache, k)
			break
		}
	}
	r.cache[key] = cacheEntry{
		msg:     msg.Copy(),
		expires: time.Now().Add(time.Duration(ttl) * time.Second),
	}
}

func minTTL(m *dns.Msg) uint32 {
	var min uint32
	set := false
	for _, rr := range m.Answer {
		ttl := rr.Header().Ttl
		if !set || ttl < min {
			min, set = ttl, true
		}
	}
	if !set {
		return 0
	}
	return min
}
