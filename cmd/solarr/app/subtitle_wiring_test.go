package app

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/subtitlefile"
	"github.com/makearr/Solarr/internal/service/subtitles"
)

// forcedRuleProcess is a process with one movie work in a library that only has a target quality, or a quality profile.
func forcedRuleProcess(t *testing.T, forced string, withProfile bool) (*process, int64) {
	t.Helper()
	p := envProcess(t)
	p.library = openSyncLibrary(t)
	category, err := p.cache.CreateCategory(t.Context(), "movie", "Films", 10)
	if err != nil {
		t.Fatal(err)
	}
	if withProfile {
		var id int64
		for _, profile := range p.cache.Snapshot().QualityProfiles() {
			if profile.MediaType == "movie" {
				id = profile.ID
			}
		}
		if err := p.cache.SetQualityProfileSubtitles(t.Context(), id, forced, ""); err != nil {
			t.Fatal(err)
		}
		if err := p.cache.SetCategoryQuality(t.Context(), category.ID, []int64{id}, nil, nil); err != nil {
			t.Fatal(err)
		}
	} else {
		target, err := p.cache.CreateQualityTarget(t.Context(), settings.QualityTarget{Name: "Wanted", MediaType: "movie", Resolution: "1080p", SubtitleForced: forced})
		if err != nil {
			t.Fatal(err)
		}
		if err := p.cache.SetCategoryQuality(t.Context(), category.ID, nil, nil, &target.ID); err != nil {
			t.Fatal(err)
		}
	}
	syncExec(t, p.library, `INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'movie', 'Invented Film', 'invented film', 1, 1)`)
	return p, category.ID
}

func TestSubtitlePolicy_FollowsTheTargetOrTheProfile(t *testing.T) {
	for name, withProfile := range map[string]bool{"a target alone": false, "a profile": true} {
		p, categoryID := forcedRuleProcess(t, "keep_search", withProfile)
		policy, err := p.subtitlePolicy(t.Context(), 1, categoryID)
		if err != nil {
			t.Fatal(err)
		}
		missing := subtitlefile.Missing(subtitlefile.Rules{Languages: []string{"en"}, Policy: policy}, subtitles.TracksOf(library.VideoFile{Tracks: []library.SubtitleTrack{{Language: "en"}}}))
		if want := []subtitlefile.Want{{Language: "en", Forced: true}}; !reflect.DeepEqual(missing, want) {
			t.Errorf("%s, keep and search: missing %+v, want %+v", name, missing, want)
		}
		p, categoryID = forcedRuleProcess(t, "drop", withProfile)
		policy, err = p.subtitlePolicy(t.Context(), 1, categoryID)
		if err != nil {
			t.Fatal(err)
		}
		chosen := subtitlefile.Choose(policy, []subtitlefile.File{{Track: subtitlefile.Track{Language: "en", Forced: true, Format: "srt"}}})
		if len(chosen) != 1 || chosen[0].Left != subtitlefile.ForcedDropped {
			t.Errorf("%s, do not keep: %+v, want the forced file left", name, chosen)
		}
	}
}
