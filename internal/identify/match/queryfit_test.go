package match

import "testing"

func TestQueryFit_PutsTheNameItselfBeforeWhatBeginsWithItAndThatBeforeTheRest(t *testing.T) {
	for title, want := range map[string]int{
		"Night-Owl":                 QueryNamed,
		"Nightowl":                  QueryNamed,
		"Night Owl (2019)":          QueryBegun,
		"Night Owl and the Harbour": QueryBegun,
		"Night-Owl 2099":            QueryBegun,
		"ナイトオウル":                    QueryBegun,
		"100% Harbour : Night-Owl":  QueryOther,
		"Night Owls":                QueryOther,
		"Nightly":                   QueryOther,
	} {
		if got := QueryFit("Night Owl", title); got != want {
			t.Errorf("%q: fit = %d, want %d", title, got, want)
		}
	}
	if got := QueryFit("", "Night Owl"); got != QueryOther {
		t.Errorf("no words: fit = %d, want %d", got, QueryOther)
	}
}
