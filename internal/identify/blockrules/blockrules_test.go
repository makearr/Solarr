package blockrules

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/identify/listfile"
)

func entry(match, category, value string) Entry {
	return Entry{Block: listfile.Block{Match: match, Category: category, Value: value}, List: "own"}
}

func values(set *Set, release Release) []string {
	var out []string
	for _, block := range set.Match(release) {
		out = append(out, block.Value)
	}
	return out
}

func TestOnlyWhatFollowsTheWantedTitleCounts(t *testing.T) {
	set := Compile([]Entry{
		entry("word", "version", "3d"), entry("word", "version", "sample"), entry("word", "junk", "karaoke"),
		entry("word", "junk", "summary of"), entry("word", "fake", "password"), entry("source", "source", "cam"),
		entry("group", "group", "Badlot"), entry("word", "version", "proof zzgrp"), entry("pattern", "junk", `\bfilm[ .]zzz\b`),
		entry("pattern", "version", `\b4x\b`), entry("pattern", "version", `\bh[ ._-]?sbs\b`),
	})
	for name, test := range map[string]struct {
		release Release
		want    []string
	}{
		"behind the title":             {Release{Title: "Copper.Lantern.2019.3D.1080p-GRP", Wanted: []string{"Copper Lantern"}}, []string{"3d"}},
		"in the title":                 {Release{Title: "Sample.2019.1080p-GRP", Wanted: []string{"Sample"}}, nil},
		"title word said again":        {Release{Title: "Karaoke.Nights.2019.Karaoke.1080p", Wanted: []string{"Karaoke Nights"}}, nil},
		"an alias says it":             {Release{Title: "Copper.Lantern.2019.3D", Wanted: []string{"Copper Lantern", "Copper Lantern 3D"}}, nil},
		"before the title":             {Release{Title: "Password.Copper.Lantern.2019", Wanted: []string{"Copper Lantern"}}, nil},
		"junk before the title":        {Release{Title: "Summary of Copper Lantern by A. Writer", Wanted: []string{"Copper Lantern", "A. Writer"}}, []string{"summary of"}},
		"episode title":                {Release{Title: "Night.Shift.S01E03.The.Sample.720p.WEB-GRP", Wanted: []string{"Night Shift"}}, nil},
		"behind the episode quality":   {Release{Title: "Night.Shift.S01E03.The.Dawn.720p.SAMPLE-GRP", Group: "GRP", Wanted: []string{"Night Shift"}}, []string{"sample"}},
		"a daily episode's title":      {Release{Title: "Night.Shift.2019.03.04.A.Free.Sample.720p.WEB", Wanted: []string{"Night Shift"}}, nil},
		"title not found, no anchor":   {Release{Title: "Kupfer 3D Laterne", Wanted: []string{"Copper Lantern"}}, nil},
		"title not found, behind year": {Release{Title: "Kupfer.Laterne.2019.3D", Wanted: []string{"Copper Lantern"}}, []string{"3d"}},
		"source claim":                 {Release{Title: "Cam.2019.CAM-GRP", Source: "cam", Wanted: []string{"Cam"}}, []string{"cam"}},
		"group":                        {Release{Title: "Copper.Lantern.2019-BadLot", Group: "BadLot", Wanted: []string{"Copper Lantern"}}, []string{"Badlot"}},
		"group is no word":             {Release{Title: "Copper.Lantern.2019-Sample", Group: "Sample", Wanted: []string{"Copper Lantern"}}, nil},
		"pattern behind":               {Release{Title: "Copper.Lantern.2019.H-SBS.x264", Wanted: []string{"Copper Lantern"}}, []string{`\bh[ ._-]?sbs\b`}},
		"pattern the title says":       {Release{Title: "H.SBS.2019.x264", Wanted: []string{"H SBS"}}, nil},
		"no year, behind the title":    {Release{Title: "Copper.Lantern.3D", Wanted: []string{"Copper Lantern"}}, []string{"3d"}},
		"pattern reaches the title":    {Release{Title: "Example.Film.zzz", Wanted: []string{"Example Film"}}, nil},
		"words reach into the group":   {Release{Title: "Copper.Lantern.2019.Proof-zzgrp", Group: "zzgrp", Wanted: []string{"Copper Lantern"}}, nil},
		"pattern an alias says":        {Release{Title: "Copper.Lantern.2019.4x.1080p", Wanted: []string{"Copper Lantern", "4x Lantern"}}, nil},
		"an article left out":          {Release{Title: "Password.2019.x264", Wanted: []string{"The Password"}}, nil},
	} {
		if got := values(set, test.release); !slices.Equal(got, test.want) {
			t.Errorf("%s: %q, want %q", name, got, test.want)
		}
	}
}

func TestOwnEntriesComeFirstAndAllowSwitchesOff(t *testing.T) {
	own := entry("word", "version", "Up Scaled")
	own.List = "own"
	builtin := entry("word", "version", "up.scaled")
	builtin.List = "Solarr"
	release := Release{Title: "Copper.Lantern.2019.up.scaled", MediaType: "movie", Wanted: []string{"Copper Lantern"}}
	if got := Compile([]Entry{own, builtin}).Match(release); len(got) != 1 || got[0].List != "own" {
		t.Errorf("merged: %+v", got)
	}
	allow := own
	allow.Allow = true
	if got := Compile([]Entry{allow, builtin}).Match(release); len(got) != 0 {
		t.Errorf("allowed: %+v", got)
	}
	allow.Type = "movie"
	if got := Compile([]Entry{allow, builtin}).Match(release); len(got) != 0 {
		t.Errorf("allowed for this type: %+v", got)
	}
	allow.Type = "tv"
	if got := Compile([]Entry{allow, builtin}).Match(release); len(got) != 1 {
		t.Errorf("allowed for another type: %+v", got)
	}
	builtin.Type = "tv"
	if got := Compile([]Entry{builtin}).Match(release); len(got) != 0 {
		t.Errorf("another type's entry: %+v", got)
	}
}
