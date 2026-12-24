package tv

import "testing"

func TestInSeriesHome(t *testing.T) {
	cases := []struct{ name, rendered, home, want string }{
		{"no held folder", "Example Show/Season 1/Example Show - S01E02.mkv", "", "Example Show/Season 1/Example Show - S01E02.mkv"},
		{"same folder", "Example Show/Season 1/e.mkv", "Example Show", "Example Show/Season 1/e.mkv"},
		{"folder with an id", "Example Show/Season 1/e.mkv", "Example Show {tvdb-7}", "Example Show {tvdb-7}/Season 1/e.mkv"},
		{"no season folder", "Example Show/e.mkv", "Held", "Held/e.mkv"},
		{"nested held folder", "Example Show/Season 2/e.mkv", "TV/Example Show {tvdb-7}", "TV/Example Show {tvdb-7}/Season 2/e.mkv"},
	}
	for _, c := range cases {
		if got := inSeriesHome(c.rendered, c.home, seriesFolderOf); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
