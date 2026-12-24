// Package redact strikes secrets out of text that leaves the instance, such as a diagnostics bundle.
package redact

import (
	"cmp"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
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
)

// vocabulary are words Solarr's own output is made of; a user name equal to one is left where it stands.
var vocabulary = []string{"solarr", "admin", "administrator", "user", "root"}

// Secrets is what an instance holds that must not leave it.
type Secrets struct {
	// Known are passwords and keys, struck wherever they appear.
	Known []string
	// Usernames are struck as whole words only, and never when they are Solarr's own vocabulary.
	Usernames []string
	// Words add to that vocabulary, such as the media type names.
	Words []string
	// Folders are the library and download folders, struck first when paths are hidden.
	Folders []string
}

// Redactor strikes out what it is told about and what looks like a secret.
type Redactor struct {
	known     []string
	usernames []string
	folders   []string
	paths     bool
}

// New makes a Redactor of what is held; hidePaths strikes out file paths too.
func New(held Secrets, hidePaths bool) Redactor {
	r := Redactor{known: forms(held.Known), paths: hidePaths}
	own := slices.Concat(vocabulary, held.Words)
	r.usernames = forms(slices.DeleteFunc(slices.Clone(held.Usernames), func(name string) bool {
		return slices.ContainsFunc(own, func(word string) bool { return strings.EqualFold(word, name) })
	}))
	if hidePaths {
		for _, folder := range held.Folders {
			// "/" alone would strike every slash.
			if folder = strings.TrimRight(folder, `/\`); folder != "" {
				r.folders = append(r.folders, folder)
			}
		}
	}
	return r
}

// forms are the values long enough to strike, also as a URL would carry them, longest first so none is left in part.
func forms(values []string) []string {
	var all []string
	for _, value := range values {
		if len(value) >= shortest {
			all = append(all, value, url.QueryEscape(value), url.PathEscape(value))
		}
	}
	slices.SortFunc(all, func(a, b string) int { return cmp.Or(len(b)-len(a), strings.Compare(a, b)) })
	return slices.Compact(all)
}

// wholeWord replaces the occurrences of word that no letter or digit touches.
func wholeWord(text, word string) string {
	var out strings.Builder
	done := 0
	for from := 0; ; {
		at := strings.Index(text[from:], word)
		if at < 0 {
			break
		}
		start, end := from+at, from+at+len(word)
		previous, _ := utf8.DecodeLastRuneInString(text[:start])
		following, _ := utf8.DecodeRuneInString(text[end:])
		if isWord(previous) || isWord(following) {
			from = start + 1
			continue
		}
		out.WriteString(text[done:start])
		out.WriteString(mark)
		done, from = end, end
	}
	out.WriteString(text[done:])
	return out.String()
}

func isWord(c rune) bool { return unicode.IsLetter(c) || unicode.IsDigit(c) }

// Line redacts one line of free text: a message, an error.
func (r Redactor) Line(text string) string { return r.line(text, false) }

// Value redacts one structured value or line: a path in it takes everything after it.
func (r Redactor) Value(text string) string { return r.line(text, true) }

func (r Redactor) line(text string, structured bool) string {
	// Folders go before anything can cut a piece out of one and leave the rest unrecognised.
	if r.paths {
		text = r.hide(text, structured)
	}
	for _, secret := range r.known {
		text = strings.ReplaceAll(text, secret, mark)
	}
	for _, name := range r.usernames {
		text = wholeWord(text, name)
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
	return text
}

// Text redacts free text line by line, so no pattern runs from one line into the next.
func (r Redactor) Text(text string) string { return lineByLine(text, r.Line) }

// Document redacts a structured text, one value a line, such as YAML.
func (r Redactor) Document(text string) string { return lineByLine(text, r.Value) }

func lineByLine(text string, redact func(string) string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = redact(line)
	}
	return strings.Join(lines, "\n")
}
