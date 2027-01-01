package workcatalog

import (
	"testing"

	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/adult"
	"github.com/makearr/Solarr/internal/media/book"
	"github.com/makearr/Solarr/internal/media/comic"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/media/tv"
)

func TestNothingToPlace_IsEveryTypesOwn(t *testing.T) {
	modules := []media.Module{music.Module{}, tv.Module{}, movie.Module{}, adult.Module{}, book.Module{Format: book.Ebook}, comic.Module{}}
	registry, err := media.NewRegistry(modules...)
	if err != nil {
		t.Fatal(err)
	}
	types := MediaTypes{Registry: registry}
	generic := types.NothingToPlace("")
	seen := map[string]bool{generic: true}
	for _, module := range modules {
		words := types.NothingToPlace(string(module.Descriptor().Key))
		if seen[words] {
			t.Errorf("%s says %q, another type's words", module.Descriptor().Key, words)
		}
		seen[words] = true
	}
}
