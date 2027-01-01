package learned

import (
	"reflect"
	"testing"
)

func TestNameKey(t *testing.T) {
	for name, want := range map[string]string{
		"The.Quiet.Harbour.1987.1080p.mkv": "the quiet harbour 1987 1080p",
		"Season 01":                        "",
		"Disc 2":                           "",
		"01 - Lantern.flac":                "",
		"S01E02.mkv":                       "",
		"1917 (2019)":                      "1917 2019",
		"Ember_Falls":                      "ember falls",
		"Movies":                           "",
	} {
		if got := NameKey(name); got != want {
			t.Errorf("NameKey(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestStems(t *testing.T) {
	for name, want := range map[string][2]string{
		"Harbour.Lights.S02E05.1080p.WEB":     {"harbour lights s02e05", "harbour lights"},
		"Harbour Lights 2019 1x04":            {"", "harbour lights 2019"},
		"The Quiet Harbour 1987 BluRay x264":  {"the quiet harbour 1987", ""},
		"Miros Web 2006":                      {"", ""},
		"Miros Web 2006 WEB":                  {"miros web 2006", ""},
		"Paper Moth 012 (2020)":               {"", "paper moth"},
		"Some Studio 2024 03 05 Person 1080p": {"", ""},
		"Nine Lanterns":                       {"", ""},
	} {
		source, parts := Stems(NameKey(name))
		if got := [2]string{source, parts}; got != want {
			t.Errorf("Stems(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestUnitNames(t *testing.T) {
	for _, c := range []struct {
		paths []string
		dirs  []string
		want  []string
	}{
		{[]string{"Film (1990)/film.mkv"}, nil, []string{"film.mkv", "Film (1990)"}},
		{[]string{"Show/Season 1/a.mkv", "Show/Season 1/b.mkv"}, []string{"Show.S01.Pack"}, []string{"Show", "Show.S01.Pack"}},
		{[]string{"loose.mkv"}, []string{""}, []string{"loose.mkv"}},
		{[]string{"Music/Live/01.flac", "Music/Live/02.flac"}, nil, []string{"Live"}},
		{[]string{"Some Band/Live/01.flac", "Some Band/Live/02.flac"}, nil, []string{"Live", "Some Band Live"}},
	} {
		if got := UnitNames(c.paths, c.dirs...); !reflect.DeepEqual(got, c.want) {
			t.Errorf("UnitNames(%q) = %q, want %q", c.paths, got, c.want)
		}
	}
}

func TestCorrectedNames(t *testing.T) {
	for _, c := range []struct{ paths, want []string }{
		{[]string{"Film (1990)/film 1990.mkv"}, []string{"film 1990.mkv"}},
		{[]string{"Film (1990)/01.mkv"}, []string{"Film (1990)"}},
		{[]string{"Show/Season 1/a b.mkv", "Show/Season 1/c d.mkv"}, []string{"Show"}},
		{[]string{"Movies/one two.mkv", "Movies/three four.mkv"}, []string{"one two.mkv", "three four.mkv"}},
		{[]string{"Some Band/Live/01.flac", "Some Band/Live/02.flac"}, []string{"Some Band Live"}},
	} {
		if got := CorrectedNames(c.paths, nil); !reflect.DeepEqual(got, c.want) {
			t.Errorf("CorrectedNames(%q) = %q, want %q", c.paths, got, c.want)
		}
	}
}

func TestConventionAndMakerOf(t *testing.T) {
	for key, want := range map[string]string{"studio 2024 03 05 scene": "dated", "show s01e02 1080p": "numbered", "film 1990 1080p": "titled"} {
		if got := Convention(key); got != want {
			t.Errorf("Convention(%q) = %q, want %q", key, got, want)
		}
	}
	for name, want := range map[string]string{
		"Some Band - Quiet Orchard (2004)": "Some Band", "Some_Band-Quiet_Orchard-GRP": "Some Band", "Jay-Zed - Quiet Orchard": "Jay-Zed",
		"Some Band - Other Record": "", "Quiet Orchard": "",
	} {
		if got := MakerOf(name, "Quiet Orchard"); got != want {
			t.Errorf("MakerOf(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestDated(t *testing.T) {
	for key, want := range map[string]bool{"invented tale 2001": true, "2001 invented tale": false, "2001": false, "invented tale": false} {
		if got := Dated(key); got != want {
			t.Errorf("Dated(%q) = %v", key, got)
		}
	}
}

func TestReleaseRoot(t *testing.T) {
	for name, c := range map[string]struct {
		source string
		files  []string
		want   bool
	}{
		"a release and its file":      {"Harbor.Lights.2019.1080p", []string{"harbor.lights.2019.1080p.mkv"}, true},
		"a release, a bare number":    {"Harbor.Lights.S01.1080p", []string{"01.mkv"}, true},
		"a place with a plain name":   {"own2", []string{"Harbor.Lights.2019.mkv"}, false},
		"a place, unnamed file":       {"shelf", []string{"01.mkv"}, false},
		"a generic place with a year": {"Movies 2020", []string{"01.mkv"}, false},
		"another name than the file":  {"Winter.Sorting.2021", []string{"Harbor.Lights.2019.mkv"}, false},
	} {
		if got := ReleaseRoot(c.source, c.files); got != c.want {
			t.Errorf("%s: ReleaseRoot(%q, %q) = %v, want %v", name, c.source, c.files, got, c.want)
		}
	}
	shared := func(folder string) bool { return folder == "shelf" }
	if got := CorrectedNames([]string{"shelf/01.mkv"}, shared); len(got) != 0 {
		t.Errorf("a shared folder spoke for its file: %q", got)
	}
}
