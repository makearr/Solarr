package app

import (
	"log/slog"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/importing/downloadwatch"
)

// Only a finished download of the category that Solarr did not send itself is taken.
func TestForeignOf(t *testing.T) {
	done := func(ref, category, path string) download.Download {
		return download.Download{ClientRef: ref, Category: category, State: download.StateCompleted, Path: path}
	}
	busy := done("busy", "music", "/c/busy")
	busy.State = download.StateDownloading
	part := done("part", "music", "/c/part")
	part.Part = true
	listed := []download.Download{
		done("mine", "music", "/c/mine"), done("other", "Music", "/c/other"), busy, part,
		done("elsewhere", "tv", "/c/tv"), done("nowhere", "music", ""),
	}
	got := foreignOf("SAB", "music", listed, map[string]bool{"mine": true}, func(path string) string { return "/local" + path })
	want := []downloadwatch.Finished{{Path: "/local/c/other", Client: "SAB"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("foreignOf = %+v, want %+v", got, want)
	}
}

// A category an *Arr uses is never read, however it is spelled.
func TestFreeCategories(t *testing.T) {
	p := &process{logger: slog.New(slog.DiscardHandler)}
	got := p.freeCategories("SAB", []string{"Music", "tv"}, map[string]bool{"music": true})
	if !reflect.DeepEqual(got, []string{"tv"}) {
		t.Errorf("free = %v, want tv", got)
	}
}
