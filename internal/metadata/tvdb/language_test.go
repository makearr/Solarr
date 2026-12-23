package tvdb_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/language"
)

func TestEveryMetadataLanguageHasATVDBCode(t *testing.T) {
	for _, code := range settings.MetadataLanguages {
		if three, ok := language.Three(code); !ok || len(three) != 3 {
			t.Errorf("%s: %q, %v", code, three, ok)
		}
	}
}
