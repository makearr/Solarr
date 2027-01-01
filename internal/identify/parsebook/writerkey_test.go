package parsebook_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/identify/parsebook"
)

func TestWriterKeyKeepsPeopleApart(t *testing.T) {
	apart := [][2]string{
		{"A. L. Stone", "Al Stone"}, {"A.B. Marrow", "Ab Marrow"}, {"J. K. Marrow", "J. Marrow"}, {"J. K. Marrow", "K. J. Marrow"},
		{"John Quell", "John Quell Jr."}, {"John Quell Sr.", "John Quell Jr."}, {"John Quell III", "John Quell"},
		{"Joan Quell", "J. Quell"}, {"Mara Quell", "Mara Quill"}, {"Mara Quell", "Mara A. Quell"}, {"AL STONE", "A. L. Stone"},
	}
	for _, pair := range apart {
		if a, b := parsebook.WriterKey(pair[0]), parsebook.WriterKey(pair[1]); a == b {
			t.Errorf("%q and %q share the key %q", pair[0], pair[1], a)
		}
	}
	same := [][2]string{
		{"J. K. Marrow", "JK Marrow"}, {"J.K. Marrow", "Marrow, J.K."}, {"J K Marrow", "J. K. Marrow"}, {"Mara Quell", "Quell, Mara"},
		{"John Quell Jr.", "John Quell, Jr."}, {"Mara Quell PhD", "Mara Quell"}, {"Mara Quell, Ph.D.", "Mara Quell"}, {"MARA QUELL", "Mara Quell"},
		{"Rene Quell", "René Quell"}, {"Jane LEE", "Jane Lee"},
	}
	for _, pair := range same {
		if a, b := parsebook.WriterKey(pair[0]), parsebook.WriterKey(pair[1]); a != b || a == "" {
			t.Errorf("%q = %q, %q = %q", pair[0], a, pair[1], b)
		}
	}
	if key := parsebook.WriterKey("Marrow"); key != "" {
		t.Errorf("one word has the key %q", key)
	}
}
