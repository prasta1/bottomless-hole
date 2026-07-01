// Package geo maps blocked domains to the country their servers sit in, for the
// dashboard's "top blocked domains" view.
//
// Blocked domains are sinkholed to 0.0.0.0, so their real IP is resolved on
// demand via the upstream resolver and looked up in a local DB-IP country
// database. Lookups are non-blocking (a background goroutine fills the cache),
// and the whole thing degrades to "unknown" when the database is absent.
package geo

import (
	"context"
	"net"
	"sync"
	"time"

	"github.com/miekg/dns"
	"github.com/oschwald/maxminddb-golang"

	"github.com/prasta1/bottomlesshole/core/internal/resolver"
)

// Location is the resolved country for a domain's server.
type Location struct {
	Code string `json:"country_code"` // ISO 3166-1 alpha-2, e.g. "US"
	Name string `json:"country"`      // English name, e.g. "United States"
}

// Locator resolves domains to a server location using a local MMDB database.
// Safe for concurrent use. If the database could not be opened, every lookup
// reports unknown and no work is done.
type Locator struct {
	db  *maxminddb.Reader // nil when unavailable
	res *resolver.Resolver

	mu       sync.Mutex
	cache    map[string]Location // domain -> location (zero value = resolved but unknown)
	inflight map[string]struct{} // domains currently being resolved
}

// countryRecord is the subset of the DB-IP / GeoLite2 country record we read.
type countryRecord struct {
	Country struct {
		ISOCode string            `maxminddb:"iso_code"`
		Names   map[string]string `maxminddb:"names"`
	} `maxminddb:"country"`
}

// New opens the country database at dbPath. A missing or unreadable file is not
// an error — the returned Locator simply reports unknown locations.
func New(dbPath string, res *resolver.Resolver) *Locator {
	l := &Locator{
		res:      res,
		cache:    make(map[string]Location),
		inflight: make(map[string]struct{}),
	}
	if dbPath != "" {
		if db, err := maxminddb.Open(dbPath); err == nil {
			l.db = db
		}
	}
	return l
}

// Enabled reports whether a geo database is loaded.
func (l *Locator) Enabled() bool { return l != nil && l.db != nil }

// Lookup returns the cached location for domain and whether it is known yet. On
// a cache miss it starts a background resolution (non-blocking) so the answer is
// ready for a later call, and returns (zero, false) for now.
func (l *Locator) Lookup(domain string) (Location, bool) {
	if !l.Enabled() {
		return Location{}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if loc, ok := l.cache[domain]; ok {
		return loc, true
	}
	if _, busy := l.inflight[domain]; !busy {
		l.inflight[domain] = struct{}{}
		go l.resolve(domain)
	}
	return Location{}, false
}

// resolve looks up domain's real IP and country, then caches the result (even
// when unknown, so we don't retry a domain that has no answer every poll).
func (l *Locator) resolve(domain string) {
	loc := l.countryFor(domain)
	l.mu.Lock()
	l.cache[domain] = loc
	delete(l.inflight, domain)
	l.mu.Unlock()
}

func (l *Locator) countryFor(domain string) Location {
	ip := l.resolveIP(domain)
	if ip == nil {
		return Location{}
	}
	var rec countryRecord
	if err := l.db.Lookup(ip, &rec); err != nil {
		return Location{}
	}
	return Location{Code: rec.Country.ISOCode, Name: rec.Country.Names["en"]}
}

// resolveIP resolves domain's first A record via the upstream resolver, bypassing
// the sinkhole (blocked domains never get a real answer for clients).
func (l *Locator) resolveIP(domain string) net.IP {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	req := new(dns.Msg)
	req.SetQuestion(dns.Fqdn(domain), dns.TypeA)
	resp, err := l.res.Resolve(ctx, req)
	if err != nil || resp == nil {
		return nil
	}
	for _, rr := range resp.Answer {
		if a, ok := rr.(*dns.A); ok {
			return a.A
		}
	}
	return nil
}
