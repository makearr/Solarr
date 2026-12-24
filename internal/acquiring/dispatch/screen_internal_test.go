package dispatch

import (
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/download"
)

func TestPayloadRulesRefusal(t *testing.T) {
	rules := PayloadRules{Refused: []string{".exe", ".scr"}, LossyOnly: []string{".mp3", ".ogg"}}
	files := func(paths ...string) []download.PayloadFile {
		out := make([]download.PayloadFile, len(paths))
		for i, path := range paths {
			out[i] = download.PayloadFile{Path: path}
		}
		return out
	}
	for name, each := range map[string]struct {
		title    string
		files    []download.PayloadFile
		complete bool
		want     string
	}{
		"clean":                         {"A - B FLAC", files("01.flac", "cover.jpg"), true, ""},
		"a program":                     {"A - B", files("01.flac", "Setup.EXE"), false, payloadExecutable},
		"a program with a trailing dot": {"A - B", files("run.scr. "), true, payloadExecutable},
		"mp3 named flac":                {"A - B [FLAC]", files("01.mp3", "02.mp3"), true, payloadNotLossless},
		"one lossless among lossy":      {"A - B FLAC", files("01.mp3", "02.flac"), true, ""},
		"an archive hides the rest":     {"A - B FLAC", files("01.mp3", "b.rar"), true, ""},
		"a split archive":               {"A - B FLAC", files("01.mp3", "b.r00"), true, ""},
		"a numbered part":               {"A - B FLAC", files("01.mp3", "b.001"), true, ""},
		"some names unread":             {"A - B FLAC", files("01.mp3"), false, ""},
		"made from flac":                {"A - B MP3 from FLAC", files("01.mp3"), true, ""},
		"no claim":                      {"A - B", files("01.mp3"), true, ""},
		"only a sample is lossy":        {"A - B FLAC", files("Sample/01.mp3"), true, ""},
		"no audio":                      {"A - B FLAC", files("readme.txt"), true, ""},
		"no list":                       {"A - B FLAC", nil, false, ""},
	} {
		if got := rules.refusal(each.title, each.files, each.complete); got != each.want {
			t.Errorf("%s: %q, want %q", name, got, each.want)
		}
	}
	if got := (PayloadRules{}).refusal("A FLAC", files("x.exe", "01.mp3"), true); got != "" {
		t.Errorf("no rules refused %q", got)
	}
}
