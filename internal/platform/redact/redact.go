// Package redact strikes secrets out of text that leaves the instance, such as a diagnostics bundle.
package redact

import (
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

const mark = "<redacted>"

// shortest is how long a known secret must be to be struck out wherever it appears; a shorter one, such as a
// two-letter user name, would cut words apart, and the patterns still catch it beside its key.
const shortest = 4

var (
	// An address keeps scheme and host: a path or query may carry a passkey.
	address = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)(?:[^\s/"'@]*@)?([^\s/"'?#]*)([/?#][^\s"']*)?`)
	// keyed is a value beside a name that says it is secret, as in a query, a log attribute, YAML or JSON.
	keyed  = regexp.MustCompile(`(?i)\b([a-z0-9_-]*(?:api[_-]?key|token|secret|passw(?:or)?d|passwd|passkey|setup[_-]?code|authorization|cookie|credential|session|rsskey|auth[_-]?key|user[_-]?key|\bpass|\bpwd|\bsid)[a-z0-9_-]*)(["']?\s*[=:]\s*)("[^"]*"|'[^']*'|(?:(?:bearer|basic)\s+)?[^\s&,;"'}]+)`)
	bearer = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`)
	email  = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	// opaque is a long run of letters and digits: a key or passkey nothing else announced.
	opaque = regexp.MustCompile(`[A-Za-z0-9_+=-]{24,}`)
	ipv4   = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)
	ipv6   = regexp.MustCompile(`\b[0-9a-fA-F]{1,4}(?::[0-9a-fA-F]{0,4}){3,7}\b`)
	paths  = regexp.MustCompile(`(^|[\s"'=(\[:])((?:/|[A-Za-z]:\\)[^\s"',)\]]*)`)
)

// Redactor strikes out what it is told about and what looks like a secret.
type Redactor struct {
	known []string
	paths bool
}

// New makes a Redactor of the secrets known to be held; hidePaths strikes out file paths too.
func New(known []string, hidePaths bool) Redactor {
	var all []string
	for _, secret := range known {
		if len(secret) < shortest {
			continue
		}
		all = append(all, secret, url.QueryEscape(secret), url.PathEscape(secret))
	}
	// Longest first, so a secret that holds another goes whole.
	slices.SortFunc(all, func(a, b string) int { return len(b) - len(a) })
	return Redactor{known: slices.Compact(all), paths: hidePaths}
}

// Line redacts one line of text.
func (r Redactor) Line(text string) string {
	for _, secret := range r.known {
		text = strings.ReplaceAll(text, secret, mark)
	}
	text = address.ReplaceAllStringFunc(text, func(found string) string {
		parts := address.FindStringSubmatch(found)
		if parts[3] == "" || parts[3] == "/" {
			return parts[1] + parts[2] + parts[3]
		}
		return parts[1] + parts[2] + "/" + mark
	})
	text = keyed.ReplaceAllString(text, "${1}${2}"+mark)
	text = bearer.ReplaceAllString(text, "${1} "+mark)
	text = email.ReplaceAllString(text, "<email>")
	text = opaque.ReplaceAllStringFunc(text, func(found string) string {
		if strings.ContainsAny(found, "0123456789") && strings.ContainsFunc(found, func(c rune) bool { return c >= 'A' && c <= 'z' }) {
			return mark
		}
		return found
	})
	for _, pattern := range []*regexp.Regexp{ipv4, ipv6} {
		text = pattern.ReplaceAllStringFunc(text, func(found string) string {
			parsed, err := netip.ParseAddr(found)
			if err != nil || parsed.IsPrivate() || parsed.IsLoopback() || parsed.IsUnspecified() || parsed.IsLinkLocalUnicast() {
				return found
			}
			return "<public address>"
		})
	}
	if r.paths {
		text = paths.ReplaceAllString(text, "${1}<path>")
	}
	return text
}

// Text redacts a text line by line, so no pattern runs from one line into the next.
func (r Redactor) Text(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = r.Line(line)
	}
	return strings.Join(lines, "\n")
}
