package edition_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/identify/edition"
)

func TestCodeAndFromName(t *testing.T) {
	for in, want := range map[string]string{"en-US": "en", "ENG": "en", "German": "de", "": "", "tlh": ""} {
		if got := edition.Code(in); got != want {
			t.Errorf("Code(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"Title [German] 2004":  "de",
		"Title (fr).epub":      "fr",
		"Title.French.epub":    "fr",
		"It Follows":           "",
		"Title 03 - It":        "",
		"A Tale (Italian ed.)": "it",
	} {
		if got := edition.FromName(in); got != want {
			t.Errorf("FromName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNarrowPrefersTheFilesLanguageThenTheLibrarys(t *testing.T) {
	type one struct{ id, language string }
	editions := []one{{"a", "fr"}, {"b", "en"}, {"c", ""}}
	language := func(e one) string { return e.language }
	cases := map[string]struct {
		file      string
		preferred []string
		want      []one
	}{
		"the file":              {"fr", []string{"en"}, []one{{"a", "fr"}}},
		"the library":           {"", []string{"de", "en"}, []one{{"b", "en"}}},
		"nothing fits":          {"", []string{"de"}, editions},
		"a file's tag it lacks": {"de", []string{"en"}, []one{{"b", "en"}}},
	}
	for name, test := range cases {
		if got := edition.Narrow(editions, language, test.file, test.preferred); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: %v, want %v", name, got, test.want)
		}
	}
}

func TestExactSpellingKeepsTheEditionsTitledAsWritten(t *testing.T) {
	type one struct{ id, title string }
	title := func(e one) string { return e.title }
	both := []one{{"a", "Les Aventures"}, {"b", "Les Aventurès"}}
	if got := edition.ExactSpelling(both, title, "Les Aventurès"); !reflect.DeepEqual(got, []one{{"b", "Les Aventurès"}}) {
		t.Errorf("accented as written = %v, want the accented edition", got)
	}
	if got := edition.ExactSpelling(both, title, "les aventures"); !reflect.DeepEqual(got, []one{{"a", "Les Aventures"}}) {
		t.Errorf("plain as written = %v, want the plain edition, case aside", got)
	}
	if got := edition.ExactSpelling(both, title, "Another"); !reflect.DeepEqual(got, both) {
		t.Errorf("no exact spelling = %v, want all kept", got)
	}
	if got := edition.ExactSpelling(both[:1], title, "Les Aventurès"); !reflect.DeepEqual(got, both[:1]) {
		t.Errorf("one edition = %v, want it kept", got)
	}
}

func TestForeignIsAKnownLanguageNeitherTheFilesNorThePreferred(t *testing.T) {
	for name, c := range map[string]struct {
		language, file string
		preferred      []string
		want           bool
	}{
		"the file's":                {"en", "en", []string{"fr"}, false},
		"another than the file's":   {"fr", "en", nil, true},
		"preferred":                 {"fr", "", []string{"en", "fr"}, false},
		"not preferred":             {"fr", "", []string{"en"}, true},
		"no preference":             {"fr", "", nil, false},
		"unknown edition language":  {"", "en", []string{"en"}, false},
		"a language it cannot name": {"tlh", "en", []string{"en"}, false},
	} {
		if got := edition.Foreign(c.language, c.file, c.preferred); got != c.want {
			t.Errorf("%s: Foreign(%q, %q, %v) = %v, want %v", name, c.language, c.file, c.preferred, got, c.want)
		}
	}
}
