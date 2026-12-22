package app

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/adult"
	"github.com/makearr/Solarr/internal/media/book"
	"github.com/makearr/Solarr/internal/media/comic"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/media/tv"
)

// The provider order a library starts with is the one its module and kind declare.
func TestTypeFactsCarryEachModulesProviderOrder(t *testing.T) {
	audio := append(slices.Clone(settings.DefaultAudiobookSources), settings.SourceMusicBrainz)
	for _, c := range []struct {
		module media.Module
		kind   string
		want   []string
	}{
		{tv.Module{}, "", settings.DefaultSeriesSources},
		{tv.Module{}, "anime", settings.DefaultAnimeSources},
		{comic.Module{}, "comics", settings.DefaultComicSources},
		{comic.Module{}, "hentai", settings.DefaultMangaSources},
		{book.Module{Format: book.Ebook}, "kids", settings.DefaultBookSources},
		{book.Module{Format: book.Audiobook}, "general", settings.DefaultAudiobookSources},
		{book.Module{Format: book.Audiobook}, "kids", audio},
		{book.Module{Format: book.Audiobook}, "audio_drama", audio},
		{music.Module{}, "", append([]string{settings.SourceWikidata}, settings.DefaultMetadataSourceOrder...)},
	} {
		facts := typeFactsOf(c.module.Descriptor())
		got, found := facts.KindMetadataSources[c.kind]
		if !found {
			got = facts.MetadataSources
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s %q = %v, want %v", c.module.Descriptor().Key, c.kind, got, c.want)
		}
	}
}

func TestTypeFactsCarryWhatCoreAsksOfAType(t *testing.T) {
	modules := []media.Module{music.Module{}, tv.Module{}, comic.Module{}, book.Module{Format: book.Ebook}, book.Module{Format: book.Audiobook}, adult.Module{}}
	var noLanguages, spoken, ownPictures []media.Key
	for _, module := range modules {
		descriptor := module.Descriptor()
		facts := typeFactsOf(descriptor)
		if facts.NoStartingLanguages {
			noLanguages = append(noLanguages, descriptor.Key)
		}
		if facts.TakesSpokenRecordings {
			spoken = append(spoken, descriptor.Key)
		}
		if descriptor.FetchesOwnPictures {
			ownPictures = append(ownPictures, descriptor.Key)
		}
	}
	if !slices.Equal(noLanguages, []media.Key{music.MediaType, adult.MediaType}) || !slices.Equal(spoken, []media.Key{"audiobook"}) ||
		!slices.Equal(ownPictures, []media.Key{music.MediaType}) {
		t.Errorf("no languages %v, spoken %v, own pictures %v", noLanguages, spoken, ownPictures)
	}
}

// Every compiled-in provider is declared by some type, and no type declares one that is not compiled in.
func TestModulesDeclareEveryCompiledProvider(t *testing.T) {
	declared := map[string]bool{}
	facts := map[string]settings.TypeFacts{}
	for _, module := range []media.Module{music.Module{}, tv.Module{}, movie.Module{}, comic.Module{}, book.Module{Format: book.Ebook}, book.Module{Format: book.Audiobook}, adult.Module{}} {
		descriptor := module.Descriptor()
		facts[string(descriptor.Key)] = typeFactsOf(descriptor)
		for _, key := range slices.Concat(descriptor.Providers, descriptor.ExtraProviders) {
			declared[key] = true
		}
	}
	settings.SetTypeFacts(facts)
	for _, provider := range settings.AllMetadataProviders() {
		if len(provider.MediaTypes)+len(provider.AlsoFor) == 0 {
			t.Errorf("%s: no media type declares it", provider.Key)
		}
		delete(declared, provider.Key)
	}
	if len(declared) != 0 {
		t.Errorf("declared but not compiled in: %v", declared)
	}
}
