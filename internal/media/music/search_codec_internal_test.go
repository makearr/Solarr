package music

import (
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/identify/parse"
)

func TestFactsFromRelease_ABareBitrateInM4AIsAAC(t *testing.T) {
	for name, want := range map[string]string{
		"Quillon Harbor - Amber Roads [M4A-256]": "aac",
		"Quillon Harbor - Amber Roads [256]":     "mp3",
	} {
		if got := factsFromRelease(parse.Parse(name), indexer.RawItem{Title: name}, "").File.AudioCodec; got != want {
			t.Errorf("%q: codec %q, want %q", name, got, want)
		}
	}
}
