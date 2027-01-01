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
		"unusually small": {"Invented.Film.2001.1080p.BluRay.x264-GRP", "1080p", "h264", 500,
			[]score.Contradiction{{Field: score.ClaimBitrate, Claimed: "bluray 1080p, at least 800 kbps", Measured: "500 kbps"}}},
		"a newer codec needs less": {"Invented.Film.2001.1080p.BluRay.x265-GRP", "1080p", "hevc", 300, nil},
		"another codec": {"Invented.Film.2001.1080p.BluRay.x265-GRP", "1080p", "h264", 5000,
			[]score.Contradiction{{Field: score.ClaimCodec, Claimed: "h265", Measured: "h264"}}},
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

// A small bitrate is a note: the file keeps what its name says.
func TestArrived_ASmallBitrateTakesNoCredit(t *testing.T) {
	facts := releasefacts.Arrived(mediatool.Measured{Width: 1920, Height: 1080, VideoCodec: "h264", VideoBitrate: 500_000}, "f.mkv", "Invented.Film.2001.1080p.BluRay.x264-GRP")
	if facts.File.Source != "bluray" || len(facts.Release.Contradicted) != 1 || facts.Release.Contradicted[0].Disproves() {
		t.Errorf("got source %q contradicted %+v", facts.File.Source, facts.Release.Contradicted)
	}
}
