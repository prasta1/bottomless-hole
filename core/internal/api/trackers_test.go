package api

import (
	"testing"

	"github.com/prasta1/bottomlesshole/core/internal/metrics"
	"github.com/prasta1/bottomlesshole/core/internal/tracker"
)

const trackerFixture = `{
  "doubleclick.net":       {"owner":"Google","parent":"Google","categories":["Advertising"],"prevalence":0.8,"fingerprinting":false},
  "google-analytics.com":  {"owner":"Google","parent":"Google","categories":["Analytics"],"prevalence":0.7,"fingerprinting":false},
  "facebook.net":          {"owner":"Meta","parent":"Meta","categories":["Social Network"],"prevalence":0.4,"fingerprinting":true}
}`

func TestBuildTrackers(t *testing.T) {
	c, err := tracker.NewFromJSON([]byte(trackerFixture))
	if err != nil {
		t.Fatal(err)
	}

	blocked := []metrics.TopEntry{
		{Key: "ads.doubleclick.net.", Count: 100},
		{Key: "google-analytics.com.", Count: 50},
		{Key: "connect.facebook.net.", Count: 10},
		{Key: "unknown-domain.example.", Count: 999}, // not in dataset -> ignored
	}
	allowed := []metrics.TopEntry{
		{Key: "www.facebook.net.", Count: 3}, // Meta leaking through
	}

	resp := buildTrackers(blocked, allowed, c, 3)

	if len(resp.Companies) != 2 {
		t.Fatalf("companies = %d, want 2 (unknown ignored)", len(resp.Companies))
	}
	g := resp.Companies[0] // Google ranks first: 150 blocked across 2 domains
	if g.Owner != "Google" || g.Blocked != 150 || g.DistinctDomains != 2 {
		t.Errorf("first company = %+v, want Google/150/2", g)
	}
	if resp.Score >= 100 {
		t.Errorf("score = %d, want < 100 (Meta leaked)", resp.Score)
	}
	if len(resp.Factors) != 1 {
		t.Errorf("factors = %+v, want 1 (Meta)", resp.Factors)
	}
}
