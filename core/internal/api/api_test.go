package api

import "testing"

func TestNormalizeRulePattern(t *testing.T) {
	cases := map[string]string{
		"https://e.customeriomail.com/":     "e.customeriomail.com",
		"http://ads.example.com/path?q=1#f": "ads.example.com",
		"  Example.COM.  ":                  "example.com",
		"*.amplitude.com":                   "*.amplitude.com",
		"https://*.foo.com/":                "*.foo.com", // scheme + wildcard
		"user:pw@host.com:8080":             "host.com",  // userinfo + port
		"example.com:53":                    "example.com",
		"/ads?.*/":                          "/ads?.*/", // regex kept verbatim
		"":                                  "",
	}
	for in, want := range cases {
		if got := normalizeRulePattern(in); got != want {
			t.Errorf("normalizeRulePattern(%q) = %q, want %q", in, got, want)
		}
	}
}
