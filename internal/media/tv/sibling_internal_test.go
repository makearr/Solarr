package tv

import (
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/identify/parsetv"
)

func TestAReleaseNamedLikeAnotherHeldSeriesIsNotTheQualifiedOne(t *testing.T) {
	info, ok := parsetv.Parse("Amber Hall S01E02 720p WEB", time.Time{})
	if !ok {
		t.Fatal("not parsed")
	}
	w := wanted{title: "Amber Hall (US)", names: parsetv.CleanTitleSet("Amber Hall (US)", []string{"Amber Hall"})}
	if !w.titled(info) {
		t.Error("an alias names the series while no other series is called that")
	}
	w.anotherWork = func(string) bool { return true }
	if w.titled(info) {
		t.Error("the plain name belongs to the other series")
	}
}
