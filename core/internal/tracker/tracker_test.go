package tracker

import "testing"

const fixture = `{
  "doubleclick.net": {"owner":"Google","parent":"Google","categories":["Advertising"],"prevalence":0.82,"fingerprinting":false},
  "facebook.net":    {"owner":"Meta","parent":"Meta","categories":["Social Network"],"prevalence":0.4,"fingerprinting":true}
}`

func TestLookup(t *testing.T) {
	c, err := NewFromJSON([]byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	// Exact registrable domain.
	if a := c.Lookup("doubleclick.net"); !a.Known || a.Owner != "Google" {
		t.Errorf("doubleclick.net = %+v, want Google/known", a)
	}
	// Subdomain walks up to the registrable domain.
	if a := c.Lookup("securepubads.g.doubleclick.net"); !a.Known || a.Owner != "Google" {
		t.Errorf("subdomain = %+v, want Google/known", a)
	}
	// Trailing dot (query names are stored FQDN) + fingerprinting flag.
	if a := c.Lookup("connect.facebook.net."); !a.Known || a.Owner != "Meta" || !a.Fingerprinting {
		t.Errorf("facebook.net. = %+v, want Meta/known/fingerprinting", a)
	}
	// Unknown domain reports Known=false.
	if a := c.Lookup("example.com"); a.Known {
		t.Errorf("example.com = %+v, want unknown", a)
	}
	// Garbage is safe.
	if a := c.Lookup(""); a.Known {
		t.Errorf("empty = %+v, want unknown", a)
	}
}

func TestNilClassifier(t *testing.T) {
	var c *Classifier
	if a := c.Lookup("doubleclick.net"); a.Known {
		t.Errorf("nil classifier should report unknown, got %+v", a)
	}
}
