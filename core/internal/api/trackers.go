package api

import (
	"sort"

	"github.com/prasta1/bottomlesshole/core/internal/metrics"
	"github.com/prasta1/bottomlesshole/core/internal/tracker"
)

// trackerCompany is one company profiling this machine, aggregated across its
// blocked domains.
type trackerCompany struct {
	Owner           string   `json:"owner"`
	Parent          string   `json:"parent,omitempty"`
	Categories      []string `json:"categories,omitempty"`
	Blocked         int64    `json:"blocked"`
	DistinctDomains int      `json:"distinct_domains"`
	Examples        []string `json:"examples"`
	Prevalence      float64  `json:"prevalence"`
	Fingerprinting  bool     `json:"fingerprinting"`
}

// trackersResponse is the /api/trackers payload: an explainable privacy score
// plus the ranked companies profiling this machine.
type trackersResponse struct {
	Score     int              `json:"score"`
	Factors   []tracker.Factor `json:"factors"`
	Companies []trackerCompany `json:"companies"`
}

// buildTrackers rolls the window's blocked domains up by owning company, computes
// the privacy score from known trackers still reaching the machine via allowed
// queries, and returns the payload. Pure (no I/O) so it is unit-testable: the
// handler supplies the store results and the classifier. maxExamples caps the
// example domains kept per company.
func buildTrackers(blocked, allowed []metrics.TopEntry, c *tracker.Classifier, maxExamples int) trackersResponse {
	type agg struct {
		company trackerCompany
		seen    map[string]bool
	}
	byOwner := map[string]*agg{}
	order := []string{} // preserve first-seen order before sorting

	for _, e := range blocked {
		a := c.Lookup(e.Key)
		if !a.Known {
			continue
		}
		g, ok := byOwner[a.Owner]
		if !ok {
			g = &agg{
				company: trackerCompany{
					Owner: a.Owner, Parent: a.Parent, Categories: a.Categories,
					Prevalence: a.Prevalence, Fingerprinting: a.Fingerprinting,
				},
				seen: map[string]bool{},
			}
			byOwner[a.Owner] = g
			order = append(order, a.Owner)
		}
		g.company.Blocked += e.Count
		if !g.seen[e.Key] {
			g.seen[e.Key] = true
			g.company.DistinctDomains++
			if len(g.company.Examples) < maxExamples {
				g.company.Examples = append(g.company.Examples, e.Key)
			}
		}
	}

	companies := make([]trackerCompany, 0, len(order))
	for _, o := range order {
		companies = append(companies, byOwner[o].company)
	}
	// Stable sort so companies with equal blocked counts keep first-seen order,
	// keeping the response deterministic for the same input.
	sort.SliceStable(companies, func(i, j int) bool { return companies[i].Blocked > companies[j].Blocked })

	// Privacy score: distinct known-tracker companies with allowed queries.
	leakedByOwner := map[string]tracker.Attribution{}
	for _, e := range allowed {
		if a := c.Lookup(e.Key); a.Known {
			leakedByOwner[a.Owner] = a
		}
	}
	leaked := make([]tracker.Attribution, 0, len(leakedByOwner))
	for _, a := range leakedByOwner {
		leaked = append(leaked, a)
	}
	score, factors := tracker.PrivacyScore(leaked)

	return trackersResponse{Score: score, Factors: factors, Companies: companies}
}
