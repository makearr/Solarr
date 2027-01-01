package media_test

import (
	"os"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/book"
	"github.com/makearr/Solarr/internal/media/comic"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/media/tv"
)

// A page is no use without the control on it: each per-library setting names the file and the words that draw it.
func TestLibrarySettings_EveryOneHasAnEditorInTheWebApplication(t *testing.T) {
	bespoke := map[string][2]string{
		"acquisition.quality_upgrades":   {"QualityProfiles.tsx", "upgrades_allowed: upgrades"},
		"monitoring.release_types":       {"LibraryMetadata.tsx", `"/categories/{id}/release-types"`},
		"storage.root_strategy":          {"LibraryFolders.tsx", `values: { "storage.root_strategy": value }`},
		"search.share":                   {"Searching.tsx", "share: library.share"},
		"search.fuzzy":                   {"Searching.tsx", "<FuzzySearchCard libraries="},
		"quality.profiles":               {"QualityProfiles.tsx", "profile_ids: profileIds"},
		"quality.cutoff_profile":         {"QualityProfiles.tsx", "cutoff_profile_id:"},
		"quality.language_profile":       {"QualityProfiles.tsx", "language_profile"},
		"tagging.write_ids_to_tags":      {"LibraryNaming.tsx", "taggingDraft.write_ids"},
		"tagging.replace_ids_in_tags":    {"LibraryNaming.tsx", "taggingDraft.replace_ids"},
		"tagging.write_metadata_to_tags": {"LibraryNaming.tsx", "taggingDraft.write_metadata"},
		"tagging.fill_empty_tags":        {"LibraryNaming.tsx", "taggingDraft.fill_empty"},
		"tagging.embed_cover_in_tags":    {"LibraryNaming.tsx", "taggingDraft.embed_cover"},
		"tagging.navidrome_profile":      {"LibraryNaming.tsx", "taggingDraft.navidrome"},
		"tagging.tag_copy_linked_files":  {"LibraryNaming.tsx", "taggingDraft.copy_linked_files"},
		"tagging.verify_audio":           {"LibraryNaming.tsx", "taggingDraft.verify_audio"},
		"tagging.classical_mode":         {"LibraryNaming.tsx", "taggingDraft.classical_mode"},
		"tagging.names":                  {"LibraryNaming.tsx", "taggingDraft.names"},
	}
	for _, module := range []media.LibrarySettings{movie.Module{}, tv.Module{}, music.Module{}, book.Module{}, comic.Module{}} {
		settings.RegisterLibrarySettings(module.LibrarySettings()...)
	}
	for _, def := range settings.LibrarySettingDefs() {
		editor, own := bespoke[def.Key]
		switch {
		case own:
		case def.Section == "files":
			editor = [2]string{"LibraryFileManagement.tsx", `"` + def.Card + `"`}
		case def.Card == settings.CardLibrary:
			editor = [2]string{"Categories.tsx", `.get("` + def.Card + `")`}
		default:
			editor = [2]string{"QualityProfiles.tsx", `section="` + def.Section + `"`}
		}
		page, err := os.ReadFile("../../web/src/app/" + editor[0])
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(page), editor[1]) {
			t.Errorf("%s (%s): %s has no %s", def.Key, def.Section, editor[0], editor[1])
		}
	}
}
