package parsebook_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/parsebook"
)

func TestParsePath_ALoneSortingFolderNamesNothing(t *testing.T) {
	// byFolder is how an audiobook is read, the other how a book is.
	for _, byFolder := range []bool{true, false} {
		for path, want := range map[string][2]string{
			"a/Saltwind Atlas.m4b":         {"Saltwind Atlas", ""},
			"downloads/Saltwind Atlas.m4b": {"Saltwind Atlas", ""},
		} {
			info, _ := parsebook.ParsePath(path, byFolder)
			if info.Title != want[0] || info.Author != want[1] {
				t.Errorf("ParsePath(%q, %t) = %q by %q", path, byFolder, info.Title, info.Author)
			}
		}
	}
	// Under an author's folder a short name is the book's.
	if info, _ := parsebook.ParsePath("Mara Quill/Ox/01.mp3", true); info.Title != "Ox" || info.Author != "Mara Quill" {
		t.Errorf("a short title under its author = %q by %q", info.Title, info.Author)
	}
}
