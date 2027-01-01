package probe

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

func TestSidecarSubtitleLanguages_ReadsTheLanguageFromTheFileName(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := fsys.MkdirAll("/tv/Show/Season 1", 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"Show - S01E01.mkv", "Show - S01E01.eng.srt", "Show - S01E01.de.forced.srt", "Show - S01E01.srt", "Show - S01E01.German.sdh.srt", "Show - S01E02.eng.srt", "Show - S01E01.nfo",
	} {
		file, err := fsys.Create("/tv/Show/Season 1/" + name)
		if err != nil {
			t.Fatal(err)
		}
		_ = file.Close()
	}
	got := languagesOf(sidecarSubtitleTracks(&folderListings{fsys: fsys}, "/tv/Show/Season 1/Show - S01E01.mkv"))
	slices.Sort(got)
	if !slices.Equal(got, []string{"de", "de", "en", "und"}) {
		t.Errorf("sidecar languages = %v, want de (twice), en and und (no language in the name)", got)
	}
}

func TestSidecarSubtitleTracks_ReadsLanguageForcedAndHearingImpairedFromTheName(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := fsys.MkdirAll("/tv/Show", 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Show - S01E01.mkv", "Show - S01E01.de.forced.srt", "Show - S01E01.German.sdh.ass", "Show - S01E01.srt", "Show - S01E02.en.srt"} {
		file, err := fsys.Create("/tv/Show/" + name)
		if err != nil {
			t.Fatal(err)
		}
		_ = file.Close()
	}
	got := sidecarSubtitleTracks(&folderListings{fsys: fsys}, "/tv/Show/Show - S01E01.mkv")
	want := []library.SubtitleTrack{
		{Sidecar: true, FileName: "Show - S01E01.German.sdh.ass", Language: "de", HearingImpaired: true, Format: "ass"},
		{Sidecar: true, FileName: "Show - S01E01.de.forced.srt", Language: "de", Forced: true, Format: "srt"},
		{Sidecar: true, FileName: "Show - S01E01.srt", Format: "srt"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tracks = %+v\nwant %+v", got, want)
	}
}

func TestSidecarSubtitleTracks_TellsTwoAlikeNamesApartByContent(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := fsys.MkdirAll("/films/Film", 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"Film.mkv":      "",
		"Film.en.srt":   cues(500, ""),
		"Film.en.2.srt": cues(40, ""),
		"Film.de.srt":   cues(40, ""),
		"Film.en.3.srt": cues(500, "[door slams] "),
	} {
		file, err := fsys.Create("/films/Film/" + name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = file.Write([]byte(content))
		_ = file.Close()
	}
	got := map[string][2]bool{}
	for _, track := range sidecarSubtitleTracks(&folderListings{fsys: fsys}, "/films/Film/Film.mkv") {
		got[track.FileName] = [2]bool{track.Forced, track.HearingImpaired}
	}
	want := map[string][2]bool{"Film.en.srt": {}, "Film.en.2.srt": {true, false}, "Film.en.3.srt": {false, true}, "Film.de.srt": {}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("forced and hearing impaired = %v, want %v", got, want)
	}
}

// cues is a subtitle of count cues over 40 minutes, each starting with extra.
func cues(count int, extra string) string {
	var out strings.Builder
	step := 40 * time.Minute / time.Duration(count)
	stamp := func(at time.Duration) string {
		return fmt.Sprintf("%02d:%02d:%02d,000", int(at.Hours()), int(at.Minutes())%60, int(at.Seconds())%60)
	}
	for index := range count {
		fmt.Fprintf(&out, "%d\n%s --> %s\n%sHello.\n\n", index+1, stamp(time.Duration(index)*step), stamp(time.Duration(index+1)*step), extra)
	}
	return out.String()
}
