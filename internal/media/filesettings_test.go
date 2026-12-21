package media_test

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

// The files page draws a type's controls from the registry, so every control a type declares needs a key that offers it.
func TestFileSettings_EveryDeclaredControlHasARegistryKey(t *testing.T) {
	// These are choices of one type, kept in the library's module options and drawn from the declaration itself.
	moduleOptions := []media.FileSettingKey{media.FileDateType, media.FileEditionSatisfies, media.FileReaderFiles, media.FileLyrics}
	settings.RegisterLibrarySettings((tv.Module{}).LibrarySettings()...)
	offered := map[string]bool{}
	for _, def := range settings.LibrarySettingDefs() {
		offered[def.Declared] = true
	}
	modules := []media.Module{music.Module{}, tv.Module{}, movie.Module{}, adult.Module{}, book.Module{}, comic.Module{}}
	for _, module := range modules {
		descriptor := module.Descriptor()
		for _, declared := range descriptor.FileSettings {
			if !offered[string(declared.Key)] && !slices.Contains(moduleOptions, declared.Key) {
				t.Errorf("%s declares %s, which no registry key offers", descriptor.Key, declared.Key)
			}
		}
	}
}
