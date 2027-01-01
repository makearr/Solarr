package releasefacts_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/acquiring/releasefacts"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/score"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

func TestContradictions(t *testing.T) {
	tests := map[string]struct {
		title, resolution, codec string
		kbps                     int64
		want                     []score.Contradiction
	}{
		"borne out":             {"Invented.Film.2001.1080p.WEB-DL.H.264-GRP", "1080p", "h264", 5000, nil},
		"nothing measured":      {"Invented.Film.2001.1080p.WEB-DL.H.264-GRP", "", "", 0, nil},
		"more lines than named": {"Invented.Film.2001.720p.WEB-DL-GRP", "1080p", "h264", 5000, nil},
		"fewer lines": {"Invented.Film.2001.1080p.WEB-DL-GRP", "720p", "h264", 3000,
			[]score.Contradiction{{Field: score.ClaimResolution, Claimed: "1080p", Measured: "720p"}}},
		"a transcode": {"Invented.Film.2001.1080p.BluRay.x264-GRP", "1080p", "h264", 900,
			[]score.Contradiction{{Field: score.ClaimBitrate, Claimed: "bluray 1080p, at least 1200 kbps", Measured: "900 kbps"}}},
		"a newer codec needs less": {"Invented.Film.2001.1080p.BluRay.x265-GRP", "1080p", "hevc", 900, nil},
		"a remux that is none": {"Invented.Film.2001.2160p.BluRay.REMUX.HEVC-GRP", "2160p", "hevc", 8000,
			[]score.Contradiction{{Field: score.ClaimBitrate, Claimed: "remux 2160p, at least 15000 kbps", Measured: "8000 kbps"}}},
		"no source named": {"Invented.Film.2001.1080p-GRP", "1080p", "h264", 300, nil},
	}
	for name, test := range tests {
		if got := releasefacts.Contradictions(test.title, test.resolution, test.codec, test.kbps); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: got %+v, want %+v", name, got, test.want)
		}
	}
}

// A claimed 1080p WEB-DL that measures lower is ranked by what it measures, so it replaces no equal or better file.
func TestArrived_AnUpgradeIsNeverWonByTheNameAlone(t *testing.T) {
	rules, err := score.Parse([]byte(`{"quality_profile":"HD","require":{"resolution":{"min":"720p","max":"1080p"}},"compare":["resolution","source","score"],"tiers":{"resolution":[["1080p"],["720p"]],"source":[["webdl"],["hdtv"]]}}`))
	if err != nil {
		t.Fatal(err)
	}
	ranked := []judge.RankedProfile{{Name: rules.Name, Rules: rules}}
	const name = "Invented.Film.2001.1080p.WEB-DL.H.264-GRP"
	owned := func(resolution, source string) score.Facts {
		return releasefacts.FromFile(library.EpisodeFile{
			Resolution: resolution, VideoCodec: "h264", VideoBitrate: 4_000_000, ReleaseSource: source, Revision: 1, ReleaseTitle: "Invented.Film.2001",
		})
	}
	beats := func(width, height int, against score.Facts) bool {
		arrived := releasefacts.Arrived(mediatool.Measured{Width: width, Height: height, VideoCodec: "h264", VideoBitrate: 4_000_000}, "f.mkv", name)
		challenger := judge.NewChallenger(ranked, nil, true, arrived, arrived.File.RevisionNumber())
		return challenger.Beats(judge.EvaluateInOrder(ranked, against, nil), against.File)
	}
	if !beats(1920, 1080, owned("720p", "hdtv")) {
		t.Error("a file that is what it says is an upgrade")
	}
	for label, against := range map[string]score.Facts{"equal": owned("720p", "hdtv"), "better": owned("720p", "webdl"), "far better": owned("1080p", "webdl")} {
		if beats(1280, 720, against) {
			t.Errorf("a 720p file named 1080p replaced an %s file", label)
		}
	}
}

// An owned file whose name is contradicted keeps no credit for it either, so an honest file can replace it.
func TestFromFile_AContradictedNameGivesNoCredit(t *testing.T) {
	facts := releasefacts.FromFile(library.EpisodeFile{
		Resolution: "1080p", VideoCodec: "h264", VideoBitrate: 700_000, ReleaseSource: "bluray", Revision: 2,
		ReleaseTitle: "Invented.Film.2001.1080p.BluRay.PROPER-GRP",
	})
	if facts.File.Source != "" || facts.File.ProperRepack || facts.File.Revision != 0 || len(facts.Release.Contradicted) != 1 {
		t.Errorf("got source %q revision %d contradicted %+v", facts.File.Source, facts.File.Revision, facts.Release.Contradicted)
	}
}

// Without a stated video bitrate the whole file's stands in for it.
func TestFromFile_ReadsTheBitrateFromSizeAndLength(t *testing.T) {
	facts := releasefacts.FromFile(library.EpisodeFile{
		Resolution: "1080p", VideoCodec: "h264", SizeBytes: 300_000_000, DurationMs: 6_000_000, Revision: 1, ReleaseSource: "bluray",
		ReleaseTitle: "Invented.Film.2001.1080p.BluRay.x264-GRP",
	})
	if len(facts.Release.Contradicted) != 1 || facts.Release.Contradicted[0].Measured != "400 kbps" {
		t.Errorf("contradicted = %+v", facts.Release.Contradicted)
	}
}
