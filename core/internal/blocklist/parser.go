package blocklist

import (
	"bufio"
	"io"
	"strings"
)

// parseInto reads a blocklist in the given format and adds every extracted
// domain to dst. Unrecognized/comment lines are skipped. Returns the number
// of domains added from this source.
func parseInto(dst map[string]struct{}, r io.Reader, format string) int {
	added := 0
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!") {
			continue
		}
		var domain string
		switch format {
		case "hosts":
			domain = parseHostsLine(line)
		case "abp":
			domain = parseABPLine(line)
		case "domains":
			domain = parsePlainLine(line)
		}
		if domain == "" {
			continue
		}
		if _, exists := dst[domain]; !exists {
			dst[domain] = struct{}{}
			added++
		}
	}
	return added
}

// parseHostsLine handles "0.0.0.0 ads.example.com" / "127.0.0.1 ads.example.com".
func parseHostsLine(line string) string {
	// Strip inline comment.
	if i := strings.IndexByte(line, '#'); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return ""
	}
	switch fields[0] {
	case "0.0.0.0", "127.0.0.1", "::", "::1":
		return sanitizeDomain(fields[1])
	}
	return ""
}

// parseABPLine handles Adblock Plus network rules of the form "||example.com^".
// Cosmetic (##), exception (@@), and path-scoped rules can't be expressed at
// the DNS layer and are skipped.
func parseABPLine(line string) string {
	if strings.HasPrefix(line, "@@") || strings.Contains(line, "##") || strings.Contains(line, "#@#") {
		return ""
	}
	if !strings.HasPrefix(line, "||") {
		return ""
	}
	rest := line[2:]
	// Terminates at ^, /, $, or end of line.
	end := len(rest)
	for i, c := range rest {
		if c == '^' || c == '/' || c == '$' || c == '*' {
			end = i
			break
		}
	}
	return sanitizeDomain(rest[:end])
}

// parsePlainLine handles a bare "example.com" per line.
func parsePlainLine(line string) string {
	if i := strings.IndexByte(line, '#'); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	return sanitizeDomain(strings.Fields(line+" ")[0])
}

// sanitizeDomain normalizes and rejects obviously non-domain tokens.
func sanitizeDomain(d string) string {
	d = strings.ToLower(strings.TrimSpace(d))
	d = strings.TrimSuffix(d, ".")
	if d == "" || d == "localhost" || !strings.Contains(d, ".") {
		return ""
	}
	// Reject anything with characters that can't appear in a hostname label.
	for _, c := range d {
		if c == '.' || c == '-' || c == '_' ||
			(c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			continue
		}
		return ""
	}
	return d
}
