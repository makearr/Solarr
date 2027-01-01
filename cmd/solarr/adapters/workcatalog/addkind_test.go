package workcatalog_test

import (
	"context"
	"errors"
	"testing"

	"github.com/makearr/Solarr/cmd/solarr/adapters/adaptertest"
	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/music"
)

type kindsAsked struct {
	fixedAdding
	asked []string
}

func (k *kindsAsked) LookupWorks(_ context.Context, lookup media.AddLookup) ([]media.AddCandidate, error) {
	k.asked = append(k.asked, "lookup "+lookup.Kind)
	return []media.AddCandidate{{Title: "Blue Harbor"}}, nil
}

func (k *kindsAsked) DescribeWork(_ context.Context, request media.DescribeRequest) (media.WorkPreview, error) {
	k.asked = append(k.asked, "describe "+request.Kind)
	return media.WorkPreview{Title: "Blue Harbor"}, nil
}

// A card of a person's page names a title's type ("tv"), not what the library adds ("series").
func TestAddKind_ATitlesTypeIsTheTypesDefaultKind(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	category, err := cache.CreateCategory(t.Context(), "tv", "Series", 1)
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}
	asked := &kindsAsked{}
	adding := workcatalog.WorkAdding{
		Categories: settingsview.Categories{Cache: cache},
		Adding:     func(string) (media.Adding, bool) { return asked, true },
		Describing: func(string) (media.Describing, bool) { return asked, true },
		AddKinds:   func(string) []media.Choice { return []media.Choice{{Key: "series"}} },
	}
	if _, err := adding.Lookup(t.Context(), category.ID, "tv", "blue harbor", 5, false); err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if row, err := adding.Describe(t.Context(), category.ID, "tv", "tmdb", "4"); err != nil || row.Title != "Blue Harbor" {
		t.Fatalf("Describe = %+v, %v", row, err)
	}
	if want := []string{"lookup series", "describe series"}; len(asked.asked) != 2 || asked.asked[0] != want[0] || asked.asked[1] != want[1] {
		t.Errorf("asked %v, want %v", asked.asked, want)
	}
	if _, err := adding.Lookup(t.Context(), category.ID, "movie", "blue harbor", 5, false); !errors.Is(err, apiserver.ErrInvalidChoice) {
		t.Errorf("a kind of another type: %v, want refused", err)
	}
}

// An artist has no preview, which is not an error: the page adds from what the search answered.
func TestDescribe_AKindWithoutAPreviewAnswersAnEmptyOne(t *testing.T) {
	cache := adaptertest.NewSettings(t)
	category, err := cache.CreateCategory(t.Context(), "music", "Music", 1)
	if err != nil {
		t.Fatalf("CreateCategory: %v", err)
	}
	asked := &kindsAsked{}
	for name, describing := range map[string]media.Describing{"music's own": music.Adder{}, "one that would answer": asked} {
		adding := workcatalog.WorkAdding{
			Categories: settingsview.Categories{Cache: cache},
			Adding:     func(string) (media.Adding, bool) { return asked, true },
			Describing: func(string) (media.Describing, bool) { return describing, true },
			AddKinds:   func(string) []media.Choice { return []media.Choice{{Key: "album"}, {Key: "artist"}} },
		}
		row, err := adding.Describe(t.Context(), category.ID, "artist", "musicbrainz:artist", "id")
		if err != nil || row.Title != "" {
			t.Errorf("%s: Describe = %+v, %v; want an empty preview", name, row, err)
		}
	}
	// A type whose source cannot describe its works answers the same way.
	adding := workcatalog.WorkAdding{
		Categories: settingsview.Categories{Cache: cache},
		Adding:     func(string) (media.Adding, bool) { return asked, true },
		Describing: func(string) (media.Describing, bool) { return media.Wiring{}, true },
		AddKinds:   func(string) []media.Choice { return []media.Choice{{Key: "album"}} },
	}
	if row, err := adding.Describe(t.Context(), category.ID, "album", "p", "id"); err != nil || row.Title != "" {
		t.Errorf("a source that cannot describe: %+v, %v; want an empty preview", row, err)
	}
	if len(asked.asked) != 0 {
		t.Errorf("an artist was described as a work: %v", asked.asked)
	}
}
