// Package blocklist implements the domain matching engine: an atomically
// swappable set of blocked domains built from remote sources, plus a
// user-managed rule store (whitelist / blacklist) that overrides it.
package blocklist

import (
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
)

// Action is the outcome of evaluating a domain.
type Action int

const (
	// Allow forwards the query upstream.
	Allow Action = iota
	// Block sinkholes the query.
	Block
)

// Decision explains why a domain was allowed or blocked.
type Decision struct {
	Action Action
	// Reason is a short human-readable source, e.g. "whitelist", "blocklist", "default".
	Reason string
}

// Set is an immutable collection of blocked domains. A domain in the set
// blocks that exact name and every subdomain of it.
type Set struct {
	domains map[string]struct{}
}

// NewSet builds a Set from normalized (lowercase, no trailing dot) domains.
func NewSet(domains map[string]struct{}) *Set {
	return &Set{domains: domains}
}

// Len reports how many domains are in the set.
func (s *Set) Len() int {
	if s == nil {
		return 0
	}
	return len(s.domains)
}

// Contains reports whether name (or any parent domain) is in the set.
func (s *Set) Contains(name string) bool {
	if s == nil {
		return false
	}
	// Walk from the full name up through parent domains:
	// ads.tracker.example.com -> tracker.example.com -> example.com -> com
	for {
		if _, ok := s.domains[name]; ok {
			return true
		}
		i := strings.IndexByte(name, '.')
		if i < 0 {
			return false
		}
		name = name[i+1:]
	}
}

// RuleKind distinguishes user overrides.
type RuleKind int

const (
	// KindAllow whitelists a domain (always allowed, beats the blocklist).
	KindAllow RuleKind = iota
	// KindBlock blacklists a domain (always blocked).
	KindBlock
)

// Rule is a single user-defined override.
type Rule struct {
	ID      int64    `json:"id"`
	Kind    RuleKind `json:"kind"`
	Pattern string   `json:"pattern"` // domain, *.wildcard, or /regex/
	regex   *regexp.Regexp
}

func (r *Rule) matches(name string) bool {
	switch {
	case r.regex != nil:
		return r.regex.MatchString(name)
	case strings.HasPrefix(r.Pattern, "*."):
		suffix := r.Pattern[1:] // ".example.com"
		return name == r.Pattern[2:] || strings.HasSuffix(name, suffix)
	default:
		return name == r.Pattern
	}
}

// Engine evaluates domains against the current block set and user rules.
// It is safe for concurrent use; the block set is swapped atomically by the
// updater while queries are being served.
type Engine struct {
	set atomic.Pointer[Set]

	mu    sync.RWMutex
	rules []Rule
}

// NewEngine returns an Engine with an empty block set and no rules.
func NewEngine() *Engine {
	e := &Engine{}
	e.set.Store(NewSet(map[string]struct{}{}))
	return e
}

// SwapSet atomically replaces the active block set.
func (e *Engine) SwapSet(s *Set) {
	e.set.Store(s)
}

// BlockedCount returns the number of domains in the active set.
func (e *Engine) BlockedCount() int {
	return e.set.Load().Len()
}

// Evaluate returns the decision for a domain. Whitelist rules win over
// everything; blacklist rules win over the default; the block set is next.
func (e *Engine) Evaluate(name string) Decision {
	name = normalize(name)

	e.mu.RLock()
	rules := e.rules
	e.mu.RUnlock()

	for i := range rules {
		if rules[i].Kind == KindAllow && rules[i].matches(name) {
			return Decision{Action: Allow, Reason: "whitelist"}
		}
	}
	for i := range rules {
		if rules[i].Kind == KindBlock && rules[i].matches(name) {
			return Decision{Action: Block, Reason: "blacklist"}
		}
	}
	if e.set.Load().Contains(name) {
		return Decision{Action: Block, Reason: "blocklist"}
	}
	return Decision{Action: Allow, Reason: "default"}
}

// SetRules replaces the user rule set, compiling any regex patterns.
func (e *Engine) SetRules(rules []Rule) error {
	for i := range rules {
		p := rules[i].Pattern
		if strings.HasPrefix(p, "/") && strings.HasSuffix(p, "/") && len(p) > 2 {
			re, err := regexp.Compile(p[1 : len(p)-1])
			if err != nil {
				return err
			}
			rules[i].regex = re
		}
	}
	e.mu.Lock()
	e.rules = rules
	e.mu.Unlock()
	return nil
}

// normalize lowercases a DNS name and strips the trailing dot.
func normalize(name string) string {
	name = strings.ToLower(strings.TrimSuffix(name, "."))
	return name
}
