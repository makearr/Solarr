package apiserver

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
)

// A library that was just made takes everything; one that exists takes only what it has not chosen itself.
func TestTakenLibrary(t *testing.T) {
	theirNaming, myNaming := &settings.NamingEntry{ColonReplacement: "delete"}, &settings.NamingEntry{ColonReplacement: "dash"}
	theirs := settings.CategoryEntry{
		MediaType: "movie", Name: "Theirs", QualityProfiles: []string{"any"}, QualityCutoff: "any", LanguageProfile: "both",
		QualityTarget: &settings.QualityTargetRef{Name: "small"}, Naming: theirNaming, FileManagement: &settings.FileManagementEntry{},
		Settings: map[string]any{"a": 1, "b": 2},
	}
	ours := settings.CategoryEntry{MediaType: "movie", Name: "Ours", PriorityRank: 7}
	all := theirs
	all.Name, all.PriorityRank = "Ours", 7
	mine := settings.CategoryEntry{MediaType: "movie", Name: "Ours", PriorityRank: 7, QualityProfiles: []string{"mine"},
		LanguageProfile: "mine", QualityTargetAuto: true, Naming: myNaming, FileManagement: &settings.FileManagementEntry{},
		Settings: map[string]any{"a": 9}}
	for name, c := range map[string]struct {
		ours  settings.CategoryEntry
		made  bool
		want  settings.CategoryEntry
		wrote bool
	}{
		"made":        {ours: mine, made: true, want: all, wrote: true},
		"empty":       {ours: ours, want: all, wrote: true},
		"chosen here": {ours: mine, want: settings.CategoryEntry{MediaType: "movie", Name: "Ours", PriorityRank: 7, Settings: map[string]any{"b": 2}}, wrote: true},
	} {
		got, wrote := takenLibrary(c.ours, theirs, c.made)
		if !reflect.DeepEqual(got, c.want) || wrote != c.wrote {
			t.Errorf("%s: %+v, %v", name, got, wrote)
		}
	}
	if _, wrote := takenLibrary(mine, settings.CategoryEntry{}, false); wrote {
		t.Error("nothing of theirs was written")
	}
}
