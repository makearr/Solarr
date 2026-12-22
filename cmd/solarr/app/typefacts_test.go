package app

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/book"
	"github.com/makearr/Solarr/internal/media/comic"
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
