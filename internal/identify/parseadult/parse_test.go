package parseadult_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/identify/parseadult"
)

func TestParsePathReadsASceneBelowItsStudioFolder(t *testing.T) {
	for _, test := range []struct {
		path string
		want parseadult.Info
	}{
		{"Night Studio/Class Two - Scene 3 (2020-05-14)/[Night Studio] Class Two - Scene 3 (2020-05-14) .mp4",
			parseadult.Info{Studio: "Night Studio", Title: "Class Two - Scene 3", Date: "2020-05-14", Year: 2020}},
		{"Big Label/Wet Weekend(2018)/[] Wet Weekend (2018).mp4", parseadult.Info{Studio: "Big Label", Title: "Wet Weekend", Year: 2018}},
		{"Plain Film(2007)/Plain Film (2007).mp4", parseadult.Info{Title: "Plain Film", Year: 2007}},
		{"Night Studio/Two - Scene 1 (2025-04-17)/[Night Studio] Two - Scene 1 (2025-04-17) - Ada Vale.mp4",
			parseadult.Info{Studio: "Night Studio", Title: "Two - Scene 1", Date: "2025-04-17", Year: 2025, Performer: "Ada Vale"}},
	} {
		got, ok := parseadult.ParsePath(test.path)
		if !ok || !reflect.DeepEqual(got, test.want) {
			t.Errorf("ParsePath(%q) = %+v, %v; want %+v", test.path, got, ok, test.want)
		}
	}
}

func TestParseReleaseReadsTheGroupsDottedName(t *testing.T) {
	got, ok := parseadult.ParseRelease("NightStudio.20.05.14.Ada.Vale.Class.Two.XXX.1080p.MP4-GRP")
	want := parseadult.Info{Studio: "NightStudio", Date: "2020-05-14", Year: 2020, Title: "Ada Vale Class Two", Words: "Ada Vale Class Two", Group: "GRP"}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v; want %+v", got, ok, want)
	}
	if _, ok := parseadult.ParseRelease("Some.Movie.2020.1080p"); ok {
		t.Error("a name with no day is no scene release")
	}
}

func TestParseNameTakesQualityWordsOutOfALibraryTitleAndKeepsWhatWasTyped(t *testing.T) {
	for name, want := range map[string]parseadult.Info{
		"[Nimbus Studio] Jane Placeholder Session UHD #010 (2024-03-05)": {
			Studio: "Nimbus Studio", Title: "Jane Placeholder Session #010", Raw: "Jane Placeholder Session UHD #010", Year: 2024, Date: "2024-03-05"},
		"[Nimbus Studio] Jane Placeholder Photoshoot (UHD #002) (2018-01-02) - Jane Placeholder": {
			Studio: "Nimbus Studio", Title: "Jane Placeholder Photoshoot #002", Raw: "Jane Placeholder Photoshoot (UHD #002)", Year: 2018, Date: "2018-01-02", Performer: "Jane Placeholder"},
		"[Nimbus Studio] Harbour Scene (4K) (2020-05-14)": {
			Studio: "Nimbus Studio", Title: "Harbour Scene", Raw: "Harbour Scene (4K)", Year: 2020, Date: "2020-05-14"},
		"[Nimbus Studio] UHD (2020-05-14)": {
			Studio: "Nimbus Studio", Title: "UHD", Year: 2020, Date: "2020-05-14"},
		"[Nimbus Studio] Shuttle Run (2020-05-14)": {
			Studio: "Nimbus Studio", Title: "Shuttle Run", Year: 2020, Date: "2020-05-14"},
	} {
		got, ok := parseadult.ParseName(name)
		if !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %+v (%v), want %+v", name, got, ok, want)
		}
	}
}

func TestParseNameCutsASitesOwnSeasonEpisodeNumberingOutOfTheTitle(t *testing.T) {
	for name, want := range map[string]parseadult.Info{
		"[Nimbus Studio] Harbour Scene - S36E29 (2024-03-05)": {
			Studio: "Nimbus Studio", Title: "Harbour Scene", Raw: "Harbour Scene - S36E29", Season: 36, Episode: 29, Year: 2024, Date: "2024-03-05"},
		"[Nimbus Studio] Harbour Scene s4e07 (2024-03-05)": {
			Studio: "Nimbus Studio", Title: "Harbour Scene", Raw: "Harbour Scene s4e07", Season: 4, Episode: 7, Year: 2024, Date: "2024-03-05"},
		"[Nimbus Studio] Harbour Scene UHD - S02E10 (2024-03-05)": {
			Studio: "Nimbus Studio", Title: "Harbour Scene", Raw: "Harbour Scene UHD - S02E10", Season: 2, Episode: 10, Year: 2024, Date: "2024-03-05"},
		"[Nimbus Studio] S01E02 (2024-03-05)": {
			Studio: "Nimbus Studio", Title: "S01E02", Year: 2024, Date: "2024-03-05"},
		"[Nimbus Studio] Harbour S2 Scene (2024-03-05)": {
			Studio: "Nimbus Studio", Title: "Harbour S2 Scene", Year: 2024, Date: "2024-03-05"},
	} {
		got, ok := parseadult.ParseName(name)
		if !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %+v (%v), want %+v", name, got, ok, want)
		}
	}
}

func TestSiteNumberingReadsTheColonAndSpacedFormsProvidersWrite(t *testing.T) {
	for title, want := range map[string][3]any{
		"Harbour Scene - S33:E12": {"Harbour Scene", 33, 12},
		"Harbour Scene - S 3:E 5": {"Harbour Scene", 3, 5},
		"Harbour Scene S4E07":     {"Harbour Scene", 4, 7},
	} {
		bare, season, episode, ok := parseadult.SiteNumbering(title)
		if !ok || bare != want[0] || season != want[1] || episode != want[2] {
			t.Errorf("%q: %q %d %d %v, want %v", title, bare, season, episode, ok, want)
		}
	}
	if bare, _, _, ok := parseadult.SiteNumbering("Harbour Scene"); ok || bare != "Harbour Scene" {
		t.Errorf("no numbering: %q %v", bare, ok)
	}
}

func TestParseNameReadsADayFirstDateInParentheses(t *testing.T) {
	for _, test := range []struct {
		name string
		want parseadult.Info
	}{
		{"03 [night studio] (55501) ada vale, bo mann (14 02 2011)",
			parseadult.Info{Studio: "night studio", Title: "ada vale, bo mann", Words: "ada vale, bo mann", Date: "2011-02-14", Year: 2011}},
		{"[Night Studio] Ada Vale (05.03.2019)", parseadult.Info{Studio: "Night Studio", Title: "Ada Vale", Words: "Ada Vale", Date: "2019-03-05", Year: 2019}},
		{"Ada Vale (03-25-2019)", parseadult.Info{Title: "Ada Vale", Words: "Ada Vale", Date: "2019-03-25", Year: 2019}},
	} {
		got, ok := parseadult.ParseName(test.name)
		if !ok || !reflect.DeepEqual(got, test.want) {
			t.Errorf("ParseName(%q) = %+v, %v; want %+v", test.name, got, ok, test.want)
		}
	}
	if got, _ := parseadult.ParseName("Ada Vale (45 13 2019)"); got.Date != "" {
		t.Errorf("an impossible date read as %q", got.Date)
	}
}

func TestParseRelease_KeepsADottedTailAndRefusesAnImpossibleDay(t *testing.T) {
	got, ok := parseadult.ParseRelease("NightStudio.20.05.14.Ada.Vale.1080p.HEVC.x265-GRP.mp4")
	if !ok || got.Group != "GRP" || got.Title != "Ada Vale" {
		t.Errorf("got %+v, %v", got, ok)
	}
	if got, _ := parseadult.ParseRelease("NightStudio.20.05.14.Ada.Vale"); got.Title != "Ada Vale" {
		t.Errorf("the last word of a name without a file ending is lost: %+v", got)
	}
	if got, ok := parseadult.ParseRelease("NightStudio.20.13.45.Ada.Vale"); ok {
		t.Errorf("month 13 read as a date: %+v", got)
	}
	if got, _ := parseadult.ParseName("Ada Vale (2020-02-31)"); got.Date != "" || got.Year != 2020 {
		t.Errorf("31 February read as a date: %+v", got)
	}
}

func TestParseRelease_ReadsTheBracketedStudioAndDate(t *testing.T) {
	got, ok := parseadult.ParseRelease("[Night Studio] 2020-05-14 A Long Evening")
	want := parseadult.Info{Studio: "Night Studio", Year: 2020, Date: "2020-05-14", Title: "A Long Evening", Words: "A Long Evening"}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("ParseRelease = %+v, %v; want %+v", got, ok, want)
	}
}

func TestGroupWithoutADash(t *testing.T) {
	info, _ := parseadult.ParseRelease("Studio.26.01.01.Ada.Vale.Scene.Title.XXX.1080p.HEVC.x265.PRT[XvX]")
	if info.Group != "PRT" {
		t.Errorf("group %q", info.Group)
	}
}
