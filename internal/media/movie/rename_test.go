package movie_test

import (
	"context"
	"maps"
	"path"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/moving/renamejob"
)

type oneMovie library.WorkBasics

func (m oneMovie) Basics(context.Context, int64) (library.WorkBasics, error) {
	return library.WorkBasics(m), nil
}
func (oneMovie) ProviderIDs(context.Context, int64) (map[string]string, error) {
	return map[string]string{movie.ProviderTMDB: "603"}, nil
}

func (oneMovie) NamingFacts(context.Context, int64, string) (library.NamingFacts, error) {
	return library.NamingFacts{Certification: "PG", Franchise: "Kelvaro Series"}, nil
}

func (oneMovie) NameFacts(context.Context, []int64) (map[int64]library.NameFacts, error) {
	return map[int64]library.NameFacts{8: {VideoCodec: "h265", AudioLanguages: []string{"en", "de"}, SubtitleLanguages: []string{"de"}}}, nil
}

// The languages come from the probe, and so does a codec the file's name does not claim.
func TestNameFiles_NamesTheMeasuredLanguages(t *testing.T) {
	cfg := movie.RenameConfig{Movies: oneMovie{Title: "Kelvaro Run", Year: 2001}}
	profile := movie.DefaultNamingProfile()
	profile.RenameFiles = true
	profile.Formats = maps.Clone(profile.Formats)
	profile.Formats["standard_movie"] = "{Movie Title} {MediaInfo VideoCodec} {MediaInfo AudioLanguages} {MediaInfo SubtitleLanguages}"
	named, err := cfg.NameFiles(t.Context(), settings.Category{ID: 1, MediaType: "movie", Naming: &profile}, 4, []renamejob.File{{
		FileOnRoot: library.FileOnRoot{MediaObjectID: 8, RelPath: "in/Kelvaro.Run.2001.mkv"}, WorkID: 4,
	}})
	if err != nil || len(named) != 1 || path.Base(named[0].RelPath) != "Kelvaro Run H265 [EN+DE] [DE].mkv" {
		t.Errorf("named = %+v, %v", named, err)
	}
}

func TestNameFiles_FillsTheOriginalTitleCertificationAndCollection(t *testing.T) {
	cfg := movie.RenameConfig{Movies: oneMovie{Title: "Kelvaro Run", Year: 2001, Fields: map[string]string{"original_title": "Kelvaros Lauf"}}}
	profile := movie.DefaultNamingProfile()
	profile.RenameFiles = true
	profile.Formats = maps.Clone(profile.Formats)
	profile.Formats["standard_movie"] = "{Movie OriginalTitle} {Movie Certification} {Movie Collection}"
	named, err := cfg.NameFiles(t.Context(), settings.Category{ID: 1, MediaType: "movie", Naming: &profile}, 4, []renamejob.File{{
		FileOnRoot: library.FileOnRoot{MediaObjectID: 8, RelPath: "in/Kelvaro.Run.2001.mkv"}, WorkID: 4,
	}})
	if err != nil || len(named) != 1 || path.Base(named[0].RelPath) != "Kelvaros Lauf PG Kelvaro Series.mkv" {
		t.Errorf("named = %+v, %v", named, err)
	}
}

// A movie's file is named from the movie's facts under the library's naming.
func TestNameFiles_NamesTheMoviesFile(t *testing.T) {
	cfg := movie.RenameConfig{Movies: oneMovie{Title: "Kelvaro Run", Year: 2001}}
	named, err := cfg.NameFiles(t.Context(), settings.Category{ID: 1, MediaType: "movie"}, 4, []renamejob.File{{
		FileOnRoot: library.FileOnRoot{MediaObjectID: 8, RelPath: "incoming/Kelvaro.Run.2001.Directors.Cut.1080p.BluRay.x264-GRP.mkv"}, WorkID: 4,
	}})
	if err != nil {
		t.Fatalf("NameFiles: %v", err)
	}
	if len(named) != 1 || named[0].MediaObjectID != 8 || named[0].RelPath != "Kelvaro Run (2001)/Kelvaro Run (2001).mkv" {
		t.Errorf("named = %+v, want the movie's folder and name", named)
	}
}
