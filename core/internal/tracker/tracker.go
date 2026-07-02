// Package tracker attributes domains to the companies that operate them, for the
// dashboard's privacy-intelligence view. It maps a domain to its owning entity,
// categories, and prevalence using a compiled DuckDuckGo Tracker Radar dataset.
//
// Lookups are pure and synchronous: a domain is reduced to its registrable
// domain (eTLD+1) and matched against an in-memory map. Unknown domains report
// Known=false. A nil or empty Classifier reports every domain as unknown, so the
// feature degrades to "no attribution" rather than failing.
package tracker

import (
	"encoding/json"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// Attribution is what we know about the entity behind a domain.
type Attribution struct {
	Owner          string   `json:"owner,omitempty"`
	Parent         string   `json:"parent,omitempty"`
	Categories     []string `json:"categories,omitempty"`
	Prevalence     float64  `json:"prevalence,omitempty"`
	Fingerprinting bool     `json:"fingerprinting,omitempty"`
	Known          bool     `json:"known"`
}

// entry is one record in the compiled dataset, keyed by registrable domain.
type entry struct {
	Owner          string   `json:"owner"`
	Parent         string   `json:"parent"`
	Categories     []string `json:"categories"`
	Prevalence     float64  `json:"prevalence"`
	Fingerprinting bool     `json:"fingerprinting"`
}

// Classifier resolves domains to attributions from an in-memory map. The zero
// value (and a nil pointer) is a valid "disabled" classifier that reports every
// domain as unknown.
type Classifier struct {
	byDomain map[string]entry
}

// NewFromJSON builds a Classifier from a compiled dataset: a JSON object mapping
// registrable domain -> entry. A parse error is returned; callers wanting
// graceful degradation should fall back to an empty &Classifier{}.
func NewFromJSON(data []byte) (*Classifier, error) {
	var m map[string]entry
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return &Classifier{byDomain: m}, nil
}

// Lookup attributes a domain to its operating entity. It reduces the domain to
// its registrable domain (eTLD+1) before matching, so subdomains resolve to the
// same owner. Unknown or unparseable domains report Known=false.
func (c *Classifier) Lookup(domain string) Attribution {
	if c == nil || len(c.byDomain) == 0 {
		return Attribution{}
	}
	name := strings.ToLower(strings.TrimSuffix(domain, "."))
	reg, err := publicsuffix.EffectiveTLDPlusOne(name)
	if err != nil {
		return Attribution{}
	}
	e, ok := c.byDomain[reg]
	if !ok {
		return Attribution{}
	}
	return Attribution{
		Owner:          e.Owner,
		Parent:         e.Parent,
		Categories:     e.Categories,
		Prevalence:     e.Prevalence,
		Fingerprinting: e.Fingerprinting,
		Known:          true,
	}
}
