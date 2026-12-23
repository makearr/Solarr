package extract

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"text/template"
	"time"
)

// Variables are what a template can name: the search, the owner's settings and the values read so far from a row.
type Variables struct {
	Keywords    string
	Query       map[string]string
	Categories  []string
	Config      map[string]any
	Result      map[string]string
	Today       struct{ Year int }
	DownloadURI map[string]any
	// ID, Settings and Step serve the declarative providers: the item asked for, the owner's values and each earlier step's fields.
	ID       string
	Settings map[string]string
	Step     map[string]map[string]string
	True     bool
	False    bool
}

// NewVariables are the empty variables of a search at the time.
func NewVariables(now time.Time) *Variables {
	variables := &Variables{Query: map[string]string{}, Config: map[string]any{}, Result: map[string]string{}, True: true}
	variables.Today.Year = now.Year()
	return variables
}

var templates sync.Map

var templateFuncs = template.FuncMap{
	"join": strings.Join,
	"re_replace": func(input, pattern, replacement string) string {
		re, err := Compiled(pattern)
		if err != nil {
			return input
		}
		if replaced, ok := replace(re, input, replacement); ok {
			return replaced
		}
		return input
	},
}

// Render fills a template with the variables; a name that is not there is empty, and a template that does not parse is
// returned as it is, which fails visibly further on.
func Render(text string, variables *Variables) (string, error) {
	if !strings.Contains(text, "{{") {
		return text, nil
	}
	cached, ok := templates.Load(text)
	if !ok {
		parsed, err := ParseTemplate(text)
		if err != nil {
			return "", fmt.Errorf("spec: template %q: %w", text, err)
		}
		cached, _ = templates.LoadOrStore(text, parsed)
	}
	var out bytes.Buffer
	if err := cached.(*template.Template).Execute(&out, variables); err != nil {
		return "", fmt.Errorf("spec: template %q: %w", text, err)
	}
	return strings.ReplaceAll(out.String(), "<no value>", ""), nil
}

var (
	action     = regexp.MustCompile(`(?s)\{\{.*?\}\}`)
	dashedName = regexp.MustCompile(`\.(Config|Result|Query)\.([A-Za-z0-9_]*-[A-Za-z0-9_-]*)`)
	badEscape  = regexp.MustCompile(`\\([^abfnrtv\\"'xuU0-7])`)
)

// ParseTemplate reads a template written for .NET: names with a dash are looked up by key, and a regular expression's
// backslash in a string ("\s+") is kept as a backslash.
func ParseTemplate(text string) (*template.Template, error) {
	fixed := action.ReplaceAllStringFunc(text, func(one string) string {
		one = strings.ReplaceAll(one, ".DownloadUri.", ".DownloadURI.")
		one = dashedName.ReplaceAllString(one, `(index .$1 "$2")`)
		return badEscape.ReplaceAllString(one, `\\$1`)
	})
	return template.New("spec").Funcs(templateFuncs).Parse(fixed)
}
