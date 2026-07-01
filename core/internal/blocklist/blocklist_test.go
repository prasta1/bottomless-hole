package blocklist

import (
	"strings"
	"testing"
)

func TestSetContainsSubdomains(t *testing.T) {
	s := NewSet(map[string]struct{}{"doubleclick.net": {}, "ads.example.com": {}})
	cases := map[string]bool{
		"doubleclick.net":          true,
		"ad.doubleclick.net":       true,
		"deep.ad.doubleclick.net":  true,
		"ads.example.com":          true,
		"notads.example.com":       false,
		"example.com":              false,
		"doubleclicknet.com":       false,
	}
	for name, want := range cases {
		if got := s.Contains(name); got != want {
			t.Errorf("Contains(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestEngineWhitelistBeatsBlocklist(t *testing.T) {
	e := NewEngine()
	e.SwapSet(NewSet(map[string]struct{}{"tracker.com": {}}))
	if err := e.SetRules([]Rule{{Kind: KindAllow, Pattern: "safe.tracker.com"}}); err != nil {
		t.Fatal(err)
	}
	if d := e.Evaluate("ads.tracker.com."); d.Action != Block {
		t.Errorf("expected block for ads.tracker.com, got %v", d)
	}
	if d := e.Evaluate("safe.tracker.com."); d.Action != Allow {
		t.Errorf("expected whitelist allow for safe.tracker.com, got %v", d)
	}
}

func TestEngineWildcardAndRegexRules(t *testing.T) {
	e := NewEngine()
	if err := e.SetRules([]Rule{
		{Kind: KindBlock, Pattern: "*.evil.com"},
		{Kind: KindBlock, Pattern: "/^ads[0-9]+\\.net$/"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.evil.com", "evil.com", "ads42.net"} {
		if d := e.Evaluate(name); d.Action != Block {
			t.Errorf("expected block for %q, got %v", name, d)
		}
	}
	if d := e.Evaluate("notevil.com"); d.Action != Allow {
		t.Errorf("expected allow for notevil.com, got %v", d)
	}
}

func TestParseHostsAndABP(t *testing.T) {
	input := `
# comment
0.0.0.0 ads.example.com
127.0.0.1 tracker.net # inline
||doubleclick.net^
@@||whitelisted.com^
example.org##.banner
`
	got := map[string]struct{}{}
	parseInto(got, strings.NewReader(input), "hosts")
	if _, ok := got["ads.example.com"]; !ok {
		t.Error("hosts: missing ads.example.com")
	}
	if _, ok := got["tracker.net"]; !ok {
		t.Error("hosts: missing tracker.net")
	}

	abp := map[string]struct{}{}
	parseInto(abp, strings.NewReader(input), "abp")
	if _, ok := abp["doubleclick.net"]; !ok {
		t.Error("abp: missing doubleclick.net")
	}
	if _, ok := abp["whitelisted.com"]; ok {
		t.Error("abp: exception rule should be skipped")
	}
	if _, ok := abp["example.org"]; ok {
		t.Error("abp: cosmetic rule should be skipped")
	}
}
