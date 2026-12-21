package media_test

import (
	"os"
	"regexp"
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

// The server names words by catalogue key only, so a key the web catalogue lacks would show as nothing.
func TestSettingWords_EveryDeclaredKeyIsInTheCatalogue(t *testing.T) {
	source, err := os.ReadFile("../../web/src/lib/i18n.ts")
	if err != nil {
		t.Fatal(err)
	}
	catalogue := map[string]bool{}
	for _, match := range regexp.MustCompile(`(?m)^  "([\w.]+)": `).FindAllStringSubmatch(string(source), -1) {
		catalogue[match[1]] = true
	}
	want := func(key string) {
		if !catalogue[key] {
			t.Errorf("web/src/lib/i18n.ts has no %q", key)
		}
	}
	settings.RegisterLibrarySettings((tv.Module{}).LibrarySettings()...)
	for _, def := range settings.LibrarySettingDefs() {
		want("librarySetting." + def.Key + ".name")
		want("librarySetting." + def.Key + ".help")
	}
	modules := []media.Module{music.Module{}, tv.Module{}, movie.Module{}, adult.Module{}, comic.Module{}}
	for _, format := range book.Formats {
		modules = append(modules, book.Module{Format: format})
	}
	for _, module := range modules {
		descriptor := module.Descriptor()
		for _, declared := range descriptor.FileSettings {
			want(declared.Text + ".name")
			want(declared.Text + ".help")
			for _, option := range declared.Options {
				want(declared.Text + ".option." + option)
			}
		}
		if monitor := descriptor.ScanMonitor; monitor.Setting != "" {
			want(monitor.Text + ".name")
			for _, option := range monitor.Options {
				want(monitor.Text + ".option." + option)
			}
		}
	}
}
