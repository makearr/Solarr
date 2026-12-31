package releasename

import "testing"

func TestRead(t *testing.T) {
	tests := map[string]struct {
		audio bool
		group string
		want  Release
	}{
		"Sample.Show.S01E02.720p.HDTV.x264-GRP":                       {group: "GRP", want: Release{Convention: Scene, Group: "GRP", Revision: Revision{}}},
		"Sample.Show.S01E02.REPACK2.1080p.WEB.h264-GRP":               {group: "GRP", want: Release{Convention: Scene, Group: "GRP", Revision: Revision{Repack: true, Version: 2}}},
		"Sample Film 2001 Extended 1080p BluRay DDP 5.1 x265-GRP":     {group: "GRP", want: Release{Convention: P2P, Group: "GRP", Cut: "Extended"}},
		"Sample.Film.2001.Remastered.2160p.UHD.BluRay.REMUX.HEVC-GRP": {group: "GRP", want: Release{Convention: Disc, Group: "GRP", Edition: "Remastered"}},
		"Sample.Film.2001.1080p.AMZN.WEB-DL.DDP5.1.H.264-GRP":         {group: "GRP", want: Release{Convention: Web, Group: "GRP"}},
		"[Sample-Subs] Invented Show - 07v2 (1080p) [ABCD1234].mkv":   {group: "Sample-Subs", want: Release{Convention: Fansub, Group: "Sample-Subs", Revision: Revision{Version: 2}}},
		"Invented_Band-Some_Record-(CAT001)-WEB-2020-GRP":             {audio: true, group: "GRP", want: Release{Convention: MusicScene, Group: "GRP"}},
		"Invented Band - Some Record (2020) [MP3 V2]":                 {audio: true, want: Release{}},
		// An edition word before the year is the title's.
		"The.Final.Cut.2004.1080p.BluRay.x264-GRP":     {group: "GRP", want: Release{Convention: Scene, Group: "GRP"}},
		"Invented Band - Extended":                     {audio: true, want: Release{}},
		"Sample.Film.2001.PROPER.REAL.DVDRip.XviD-GRP": {group: "GRP", want: Release{Convention: Scene, Group: "GRP", Revision: Revision{Proper: true, Real: 1}}},
	}
	for name, test := range tests {
		read := Read
		if test.audio {
			read = ReadAudio
		}
		if got := read(name, test.group); got != test.want {
			t.Errorf("%q = %+v, want %+v", name, got, test.want)
		}
	}
}

func TestRevisionNumber(t *testing.T) {
	for want, revision := range map[int]Revision{1: {Real: 1}, 2: {Proper: true}, 3: {Repack: true, Version: 2}, 4: {Version: 4}} {
		if got := revision.Number(); got != want {
			t.Errorf("%+v = %d, want %d", revision, got, want)
		}
	}
}

func TestEpisodesAndGroupKey(t *testing.T) {
	got := Release{Group: "Sample-Subs"}.WithEpisodes([]int{3, 4, 5})
	if got.FirstEpisode != 3 || got.LastEpisode != 5 || got.GroupKey() != "samplesubs" {
		t.Fatalf("got %+v key %q", got, got.GroupKey())
	}
	if one := (Release{}).WithEpisodes([]int{3}); one.LastEpisode != 0 {
		t.Fatalf("one episode is no range: %+v", one)
	}
}

func TestReadRevision_APresetIsNoVersion(t *testing.T) {
	if got := ReadRevision("Invented Band MP3 V2 2020", VideoTokens); got.Version != 0 {
		t.Fatalf("got %+v", got)
	}
}
