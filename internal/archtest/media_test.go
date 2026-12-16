package archtest

import (
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// mediaRegistration is the file that may import a media module: it registers them. Its per-type
// companions, registered_<what>.go beside it, build one registration each.
const mediaRegistration = "cmd/solarr/app/registered.go"

// mediaRegistrationCompanions name the files that wire one media type: the app's registrations and the adapters that
// connect a type to the API's ports.
var mediaRegistrationCompanions = []string{"cmd/solarr/app/registered_", "cmd/solarr/adapters/registered_"}

func isMediaRegistration(path string) bool {
	return path == mediaRegistration || slices.ContainsFunc(mediaRegistrationCompanions, func(prefix string) bool { return strings.HasPrefix(path, prefix) })
}

// mediaModulePrefix is where media types live; internal/media itself is the registry everyone may ask.
const mediaModulePrefix = "internal/media/"

// directWiredMediaFiles still import a media module directly. The list only shrinks: each entry
// goes when its file asks the registry instead, and nothing is ever added.
var directWiredMediaFiles = []string{
	"cmd/solarr/adapters/artistactions.go",
	"cmd/solarr/adapters/artwork.go",
	"cmd/solarr/adapters/candidatesearch.go",
	"cmd/solarr/adapters/worksmonitor.go",
	"cmd/solarr/app/artwork_choice.go",
	"cmd/solarr/app/fingerprint_retry.go",
	"cmd/solarr/app/job_categorycounts.go",
	"cmd/solarr/app/job_import.go",
	"cmd/solarr/app/job_search.go",
	"cmd/solarr/app/providers.go",
	"cmd/solarr/app/serve.go",
}

func TestMediaModules_AreImportedOnlyByTheRegistration(t *testing.T) {
	root := repoRoot(t)
	module := modulePath(t, root)

	var importers []string
	err := filepath.WalkDir(root, func(fullPath string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, relErr := filepath.Rel(root, fullPath)
		if relErr != nil {
			return relErr
		}
		relative = filepath.ToSlash(relative)
		if entry.IsDir() {
			if relative != "." && (strings.HasPrefix(entry.Name(), ".") || slices.Contains(skippedDirs, entry.Name())) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(relative, ".go") || strings.HasSuffix(relative, "_test.go") || strings.HasPrefix(relative, mediaModulePrefix) {
			return nil
		}
		for _, imported := range internalImportsOf(t, fullPath, module) {
			if strings.HasPrefix(imported, mediaModulePrefix) {
				importers = append(importers, relative)
				break
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", root, err)
	}

	for _, importer := range importers {
		if !isMediaRegistration(importer) && !slices.Contains(directWiredMediaFiles, importer) {
			t.Errorf("%s imports a media module; ask the media registry instead (internal/media)", importer)
		}
	}
	for _, listed := range directWiredMediaFiles {
		if !slices.Contains(importers, listed) {
			t.Errorf("%s no longer imports a media module; remove it from directWiredMediaFiles", listed)
		}
	}
}
