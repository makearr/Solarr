package book

import "testing"

func TestABookWrittenDifferentlyStillNeedsItsAuthor(t *testing.T) {
	w := wanted{title: "Harbour Tales", authors: []string{"Mara Quell"}}
	if !w.byItsAuthor("Mara.Quell.-.HarbourTales.EPUB") {
		t.Error("the author is named")
	}
	if w.byItsAuthor("Tobin Reyes - HarbourTales [EPUB]") {
		t.Error("another author's book")
	}
}
