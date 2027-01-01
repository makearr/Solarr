package book

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
)

func TestFuller(t *testing.T) {
	short, long := "A keeper and a lantern.", "A keeper tends a lantern for forty years on a rock nobody else will live on."
	reprint := "This is a reproduction of the original artifact. We believe this work is culturally important and have reissued it as part of our line."
	for name, c := range map[string]struct {
		answers  []Book
		year     int
		overview string
	}{
		"earliest year, longest text":  {[]Book{{Year: 2011, Overview: short}, {Year: 1987, Overview: long}}, 1987, long},
		"no year":                      {[]Book{{Year: 1, Overview: short}, {Year: 101}, {Year: 1990}}, 1990, short},
		"only undated":                 {[]Book{{Year: 1}}, 0, ""},
		"an announced book":            {[]Book{{Year: 2031}}, 2031, ""},
		"a reprinter's text":           {[]Book{{Overview: short}, {Overview: reprint}}, 0, short},
		"over a reprinter's":           {[]Book{{Overview: reprint}, {Overview: short}}, 0, short},
		"markup and addresses":         {[]Book{{Overview: long}, {Overview: "<p><span class=\"one two three four five six seven\">Short.</span></p> https://example.invalid/a/very/long/address/that/says/nothing/at/all/whatever"}}, 0, long},
		"another script":               {[]Book{{Overview: short}, {Overview: "Смотритель тридцать лет хранит фонарь на скале, где больше никто не живёт."}}, 0, short},
		"another language":             {[]Book{{Overview: short, Language: "en"}, {Overview: "Ein Wärter hütet vierzig Jahre lang eine Laterne auf einem Felsen.", Language: "de"}}, 0, short},
		"the library's own file leads": {[]Book{{Year: 1999, Overview: short, Sources: []string{settings.LocalSourcePrefix + "opf"}}, {Year: 1987, Overview: long}}, 1999, short},
	} {
		got := fuller(c.answers[0], c.answers)
		if got.Year != c.year || got.Overview != c.overview {
			t.Errorf("%s: %d %q, want %d %q", name, got.Year, got.Overview, c.year, c.overview)
		}
	}
}
