package batch_test

import (
	"testing"

	importbatch "github.com/makearr/Solarr/internal/importing/batch"
)

func TestFolderName_AFolderThatOnlySortsFilesIsNoName(t *testing.T) {
	for source, want := range map[string]string{"/d/a": "", "/d/downloads": "", "/d/Zorblat Quest": "Zorblat Quest"} {
		if got := (importbatch.MatchRequest{SourcePath: source}).FolderName(); got != want {
			t.Errorf("FolderName(%q) = %q, want %q", source, got, want)
		}
	}
}
