package music

import (
	"testing"

	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

// The number a release change keeps is the one thing that must not decide where a file goes.
func TestPlaceRetag_PlacesByRecordingElseByNumberAndTitleTogether(t *testing.T) {
	standard := musicbrainz.Release{Media: []musicbrainz.Medium{{Position: 1, Tracks: []musicbrainz.Track{
		{Position: 1, Title: "Zanu", RecordingMBID: "r1"},
		{Position: 2, Title: "Heka Vo", RecordingMBID: "r2"},
		{Position: 3, Title: "Lumo", RecordingMBID: "r3"},
	}}}}
	file := func(disc, track int, recording string) LocalTrack {
		return LocalTrack{Disc: disc, Track: track, RecordingMBID: recording}
	}
	for name, tc := range map[string]struct {
		files  []LocalTrack
		titles []string
		want   []int // the track placed on, 0 for none
	}{
		"recording moves a file":      {[]LocalTrack{file(1, 5, "r2")}, []string{"anything"}, []int{2}},
		"number and title":            {[]LocalTrack{file(1, 3, "")}, []string{"lumo"}, []int{3}},
		"one disc needs no disc":      {[]LocalTrack{file(0, 1, "")}, []string{"Zanu"}, []int{1}},
		"a bonus track with a number": {[]LocalTrack{file(1, 3, "bonus")}, []string{"Demo Take"}, []int{0}},
		"a number without a title":    {[]LocalTrack{file(1, 2, "")}, []string{""}, []int{0}},
		"a title at another number":   {[]LocalTrack{file(1, 1, "")}, []string{"Lumo"}, []int{0}},
		"another disc":                {[]LocalTrack{file(2, 1, "")}, []string{"Zanu"}, []int{0}},
		"two files on one track":      {[]LocalTrack{file(1, 1, "r1"), file(1, 1, "")}, []string{"Zanu", "Zanu"}, []int{0, 0}},
		"the others still placed":     {[]LocalTrack{file(1, 1, "r1"), file(1, 9, "")}, []string{"Zanu", "Demo"}, []int{1, 0}},
	} {
		got := placeRetag(standard, tc.files, tc.titles)
		for k, want := range tc.want {
			track := 0
			if got[k] != nil {
				track = got[k].track
			}
			if track != want {
				t.Errorf("%s: file %d placed on %d, want %d", name, k, track, want)
			}
		}
	}

	twice := musicbrainz.Release{Media: []musicbrainz.Medium{
		{Position: 1, Tracks: []musicbrainz.Track{{Position: 1, Title: "Zanu", RecordingMBID: "r1"}}},
		{Position: 2, Tracks: []musicbrainz.Track{{Position: 1, Title: "Zanu", RecordingMBID: "r1"}}},
	}}
	got := placeRetag(twice, []LocalTrack{file(2, 1, "r1"), file(0, 4, "r1")}, []string{"Zanu", "Zanu"})
	if got[0] == nil || got[0].disc != 2 || got[1] != nil {
		t.Errorf("a recording held twice = %+v %+v, want only the file that says which", got[0], got[1])
	}
}

func TestRetagValues_LeavesWhatTheReleaseDoesNotSay(t *testing.T) {
	release := musicbrainz.Release{MBID: "rel-2", Date: "2001", Media: []musicbrainz.Medium{{Position: 1}, {Position: 2}}}
	got := retagValues(release, retagSlot{disc: 2, track: 4, trackTotal: 9})
	for key, want := range map[string]string{"discnumber": "2/2", "tracknumber": "4/9", "date": "2001", "musicbrainz_albumid": "rel-2", "label": "", "barcode": ""} {
		if got[key] != want {
			t.Errorf("%s = %q, want %q", key, got[key], want)
		}
	}
}
