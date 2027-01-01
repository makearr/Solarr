package book_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media/book"
)

// No library of this type holds video, so a Best match asks it about none.
func TestImporter_HoldsNoVideo(t *testing.T) {
	var importer any = book.Importer{}
	if _, ok := importer.(batch.VideoHolder); ok {
		t.Error("the importer claims to hold video")
	}
}
