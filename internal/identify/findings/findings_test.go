package findings

import (
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/identify/audiotruth"
)

func TestNext(t *testing.T) {
	const now = 10_000_000
	week := int64(7 * 24 * time.Hour / time.Second)
	cases := []struct {
		name    string
		held    *Held
		failing bool
		want    Change
	}{
		{"new and failing", nil, true, Raise},
		{"new and passing", nil, false, Keep},
		{"open and failing", &Held{State: Open}, true, Refresh},
		{"open and passing", &Held{State: Open}, false, Close},
		{"fixed and passing", &Held{State: Fixed}, false, Keep},
		{"a fix still running", &Held{State: Fixed, Resolution: FixStarted, ResolvedAt: now - 60}, true, Keep},
		{"a fix cut off an hour ago", &Held{State: Fixed, Resolution: FixStarted, ResolvedAt: now - 3600}, true, Reopen},
		{"a fix cut off, and passing", &Held{State: Fixed, Resolution: FixStarted, ResolvedAt: now - 3600}, false, Keep},
		{"fixed six days ago", &Held{State: Fixed, ResolvedAt: now - week + 1}, true, Keep},
		{"fixed a week ago", &Held{State: Fixed, ResolvedAt: now - week}, true, Reopen},
		{"dismissed, same evidence", &Held{State: Dismissed, Evidence: "e"}, true, Keep},
		{"dismissed, new evidence", &Held{State: Dismissed, Evidence: "f"}, true, Reopen},
		{"dismissed and passing", &Held{State: Dismissed, Evidence: "f"}, false, Keep},
	}
	for _, c := range cases {
		if got := Next(c.held, c.failing, "e", now); got != c.want {
			t.Errorf("%s = %d, want %d", c.name, got, c.want)
		}
	}
}

// A check that cannot tell says nothing: unknown facts must neither raise a finding nor close one.
func TestEvaluateAudio_LeavesOutWhatIsUnknown(t *testing.T) {
	got := EvaluateAudio(AudioFile{Facts: audiotruth.Facts{LossyOrigin: audiotruth.OriginUnknown, FlacMD5: audiotruth.MD5Unset}})
	if want := []Verdict{{Check: TagWriteAudioChanged}}; !reflect.DeepEqual(got, want) {
		t.Errorf("verdicts = %+v, want %+v", got, want)
	}
}

func TestEvaluateAudio_NamesTheMeasuredValues(t *testing.T) {
	got := EvaluateAudio(AudioFile{KnownMs: 252_000, Facts: audiotruth.Facts{
		ContainerMs: 29_000, Lossless: true, Decoded: true, DecodedMs: 29_000, LossyOrigin: audiotruth.OriginNone, FlacMD5: audiotruth.MD5Mismatch,
	}})
	want := []Verdict{
		{Check: AudioCorrupt},
		{Check: AudioTruncated},
		{Check: AudioShorterThanListed, Failing: true, Evidence: []Fact{{"decoded", "0:29"}, {"known", "4:12"}}},
		{Check: AudioSilencePadded},
		{Check: AudioFakeLossless},
		{Check: AudioFlacMD5, Failing: true},
		{Check: TagWriteAudioChanged},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("verdicts = %+v\nwant %+v", got, want)
	}
}

// Safe fixes remove only damaged files; the rest of them add what is missing.
func TestChecks_SafeFixesRemoveOnlyDamageAndOtherwiseOnlyAdd(t *testing.T) {
	var safe []Key
	for _, check := range Checks() {
		if check.Nature == Safe && check.Action == Replace && check.Key != AudioCorrupt && check.Key != AudioTruncated {
			t.Errorf("%s removes files and is safe", check.Key)
		}
		if check.Nature == Safe {
			safe = append(safe, check.Key)
		}
	}
	if want := []Key{AudioCorrupt, AudioTruncated, TagsEmpty, CoverMissing, MetadataGaps}; !reflect.DeepEqual(safe, want) {
		t.Errorf("safe = %v, want %v", safe, want)
	}
}

func TestTagAndAlbumChecks(t *testing.T) {
	if EmptyTags("album", true).Failing || !EmptyTags("album", false).Failing || EmptyTags("", false).Failing {
		t.Error("empty tags must fail only for a file with a gap the writer does not fill itself")
	}
	failing := func(album AlbumFacts) []Key {
		var out []Key
		for _, verdict := range EvaluateAlbum(album) {
			if verdict.Failing {
				out = append(out, verdict.Check)
			}
		}
		return out
	}
	whole := AlbumFacts{Year: 2001, HasTracks: true, HasCover: true, Albums: 1, AlbumArtists: 1}
	if got := failing(whole); got != nil {
		t.Errorf("a whole album fails %v", got)
	}
	for _, tc := range []struct {
		album AlbumFacts
		want  Key
	}{
		{AlbumFacts{HasTracks: true, HasCover: true}, MetadataGaps},
		{AlbumFacts{Year: 2001, HasCover: true}, MetadataGaps},
		{AlbumFacts{Year: 2001, HasTracks: true}, CoverMissing},
		{AlbumFacts{Year: 2001, HasTracks: true, HasCover: true, Albums: 2}, TagsDisagree},
		{AlbumFacts{Year: 2001, HasTracks: true, HasCover: true, AlbumArtists: 2}, TagsDisagree},
	} {
		if got := failing(tc.album); !reflect.DeepEqual(got, []Key{tc.want}) {
			t.Errorf("%+v fails %v, want %s", tc.album, got, tc.want)
		}
	}
}
