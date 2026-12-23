package workcatalog_test

import (
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/adult"
	"github.com/makearr/Solarr/internal/media/book"
	"github.com/makearr/Solarr/internal/media/comic"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/media/tv"
)

// A global add of any type is suggested the library whose kind claims what the looked-up work is, beside a general one.
func TestSuggester_SuggestsALibraryForEveryMediaType(t *testing.T) {
	registry, err := media.NewRegistry(music.Module{}, tv.Module{}, movie.Module{}, adult.Module{}, book.Module{Format: book.Ebook}, book.Module{Format: book.Formats[1]}, comic.Module{})
	if err != nil {
		t.Fatal(err)
	}
	cache := adaptertest.NewSettings(t)
	people := library.NewPeople(adaptertest.NewLibrary(t))
	var converted func([]media.GenreTreeTag) []library.GenreTreeTag
	converted = func(tags []media.GenreTreeTag) []library.GenreTreeTag {
		var out []library.GenreTreeTag
		for _, tag := range tags {
			out = append(out, library.GenreTreeTag{Name: tag.Name, Aliases: tag.Aliases, Children: converted(tag.Children)})
		}
		return out
	}
	for _, descriptor := range registry.Descriptors() {
		if err := people.SeedGenreTree(t.Context(), descriptor.GenreTree.Key, descriptor.GenreTree.Version, converted(descriptor.GenreTree.Tags)); err != nil {
			t.Fatal(err)
		}
	}
	suggester := workcatalog.Suggester{Registry: registry, Settings: cache, People: people}
	for _, descriptor := range registry.Descriptors() {
		mediaType := string(descriptor.Key)
		general, err := cache.CreateCategory(t.Context(), mediaType, "General "+mediaType, 1)
		if err != nil {
			t.Fatal(err)
		}
		ruled := 0
		for _, kind := range descriptor.Kinds {
			if len(kind.Rules) == 0 {
				continue
			}
			ruled++
			special, err := cache.CreateCategory(t.Context(), mediaType, mediaType+" "+kind.Key, 10)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := cache.SetCategoryKind(t.Context(), special.ID, kind.Key); err != nil {
				t.Fatal(err)
			}
			var traits media.Traits
			for _, condition := range kind.Rules[0].Conditions {
				switch condition.Field {
				case settings.RuleGenre:
					traits.Genres = append(traits.Genres, condition.Value)
				case settings.RuleLanguage:
					traits.OriginalLanguage = condition.Value
				case settings.RuleCountry:
					traits.OriginCountries = append(traits.OriginCountries, condition.Value)
				case settings.RuleAniList:
					traits.AniList = true
				}
			}
			got, found, err := suggester.ForCandidate(t.Context(), mediaType, traits)
			if err != nil || !found || got.Reason == "" {
				t.Errorf("%s %s: suggestion = %+v, %v, %v", mediaType, kind.Key, got, found, err)
				continue
			}
			// Several kinds may claim the same traits; the general library never does.
			if got.CategoryID == general.ID {
				t.Errorf("%s %s: the general library was suggested", mediaType, kind.Key)
			}
		}
		if ruled == 0 {
			t.Logf("%s: no kind has rules", mediaType)
		}
		if _, found, err := suggester.ForCandidate(t.Context(), mediaType, media.Traits{}); err != nil || found {
			t.Errorf("%s: a work no rule claims got a suggestion (%v, %v)", mediaType, found, err)
		}
	}
}
