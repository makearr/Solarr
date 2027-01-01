package blockrules

import (
	"os"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/identify/listfile"
)

func shipped(t *testing.T) *Set {
	t.Helper()
	file, err := os.Open("../../service/namelist/default_blocks.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	var entries []Entry
	report, err := listfile.ReadBlocksCSV(file, func(block listfile.Block) { entries = append(entries, Entry{Block: block, List: "Solarr"}) })
	if err != nil || report.Skipped != 0 {
		t.Fatalf("shipped list: %v, %+v", err, report)
	}
	return Compile(entries)
}

// The early copies are left out of "source" here: what a name claims as its source is the parsers' business.
func TestTitlesThatSayAListedWordPassTheShippedList(t *testing.T) {
	set := shipped(t)
	for _, title := range []string{"Cam", "TS", "3D", "Karaoke", "Summary", "Password", "Trailer", "Upscale", "HC", "Sampler"} {
		for _, mediaType := range []string{"movie", "tv", "music", "book", "audiobook", "comic", "adult"} {
			for _, name := range []string{
				title + ".2019.1080p.WEB-DL.x264-GRP", title + ".S01E02.720p.HDTV-GRP", "Rena Vask - " + title + " (2019) [FLAC]",
				"Rena Vask - " + title + " (2019) (epub)", title + " 004 (2019) (digital)",
			} {
				release := Release{Title: name, Group: "GRP", MediaType: mediaType, Wanted: []string{title, "Rena Vask"}}
				if got := set.Match(release); len(got) != 0 {
					t.Errorf("%s as %s: blocked by %q", name, mediaType, got[0].Value)
				}
			}
		}
	}
}

func TestTheShippedListRefusesWhatItIsFor(t *testing.T) {
	set := shipped(t)
	for _, run := range []struct{ name, mediaType, source, group, want string }{
		{name: "Copper.Lantern.2019.TS.x264", mediaType: "movie", source: "telesync", want: "telesync"},
		{name: "Copper.Lantern.2019.TS.x264", mediaType: "adult", source: "telesync"},
		{name: "Copper.Lantern.2019.3D.H-SBS.1080p", mediaType: "movie", want: "3d,h sbs"},
		{name: "Copper.Lantern.S01E02.1080p.AI.Upscale.WEB", mediaType: "tv", want: "ai upscale,upscale"},
		{name: "Copper.Lantern.2019.1080p.KORSUB", mediaType: "movie", want: "korsub"},
		{name: "Copper.Lantern.2019.1080p.exe", mediaType: "movie", want: `\.(exe|scr|lnk|bat|msi|vbs)$`},
		{name: "Rena Vask - Copper Lantern 2019 password", mediaType: "music", want: "password"},
		{name: "Rena Vask - Copper Lantern (Karaoke Version)", mediaType: "music", want: "karaoke"},
		{name: "A Tribute to Rena Vask - Copper Lantern", mediaType: "music", want: "a tribute,tribute to"},
		{name: "Summary of Copper Lantern by Rena Vask", mediaType: "book", want: "summary of"},
		{name: "Study Guide: Copper Lantern by Rena Vask", mediaType: "book", want: "study"},
		{name: "Rena Vask - Copper Lantern - Study Guide (epub)", mediaType: "book", want: "study"},
		{name: "Rena Vask - Copper Lantern (with Study Guide) (epub)", mediaType: "book"},
		{name: "Copper.Lantern.2019.1080p.BluRay-YTS", mediaType: "movie", group: "YTS", want: "YTS"},
		{name: "Copper.Lantern.2019.1080p.BluRay-YTS", mediaType: "book", group: "YTS"},
	} {
		var got []string
		for _, block := range set.Match(Release{Title: run.name, Group: run.group, Source: run.source, MediaType: run.mediaType, Wanted: []string{"Copper Lantern", "Rena Vask"}}) {
			value := block.Value
			if strings.Contains(value, "study") {
				value = "study"
			}
			got = append(got, value)
		}
		if strings.Join(got, ",") != run.want {
			t.Errorf("%s as %s: %q, want %q", run.name, run.mediaType, strings.Join(got, ","), run.want)
		}
	}
}
