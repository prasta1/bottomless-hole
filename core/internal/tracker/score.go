package tracker

import (
	"fmt"
	"sort"
)

// Factor is one contribution to the privacy score, shown to the user so the
// number is explainable rather than a black box. Delta is negative (a penalty).
type Factor struct {
	Label string `json:"label"`
	Delta int    `json:"delta"`
}

// Scoring weights, tunable and kept in one place. A leaked company costs a base
// penalty plus up to penPrev scaled by how much of the web it sees, plus penFP
// if it fingerprints.
const (
	scoreBase = 100
	penBase   = 4
	penPrev   = 6
	penFP     = 4
)

// PrivacyScore computes a 0..100 score (higher = better protected) from the
// distinct known-tracker companies that had allowed (unblocked) queries in the
// window — i.e. trackers still reaching this machine. Callers must pass at most
// one Attribution per company (deduped by owner). Returns the score and the
// per-company factor breakdown, worst first.
func PrivacyScore(leaked []Attribution) (int, []Factor) {
	factors := make([]Factor, 0, len(leaked))
	total := 0
	for _, a := range leaked {
		pen := penBase + int(a.Prevalence*float64(penPrev)+0.5)
		note := "reachable (allowed)"
		if a.Fingerprinting {
			pen += penFP
			note = "reachable (allowed, fingerprinter)"
		}
		total += pen
		factors = append(factors, Factor{
			Label: fmt.Sprintf("%s %s", a.Owner, note),
			Delta: -pen,
		})
	}
	score := scoreBase - total
	if score < 0 {
		score = 0
	}
	sort.Slice(factors, func(i, j int) bool { return factors[i].Delta < factors[j].Delta })
	return score, factors
}
