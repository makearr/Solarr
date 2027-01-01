package book

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/media"
)

// Every key an add is declared to take is one Add reads and one a book is stored under.
func TestAddIDsAreStoredAndRead(t *testing.T) {
	ids := IDs{
		ASIN: "B000000001", OpenLibrary: "OL1W", GoogleBooks: "g1", ISBN: "9780000000002", Goodreads: "5", Hardcover: "6",
		ITunes: "7", FantLab: "8", BookBrainz: "9", DNB: "10", MusicBrainz: "00000000-0000-0000-0000-000000000001",
	}
	for _, format := range Formats {
		written := map[string]string{}
		for _, write := range format.idWrites(ids) {
			written[write.Provider] = write.ExternalID
		}
		for _, one := range format.addIDs() {
			if _, ok := format.NamedIDs(one.Key, written[one.Key]); !ok || written[one.Key] == "" {
				t.Errorf("%s: %q is stored as %q and not read", format.MediaType, one.Key, written[one.Key])
			}
		}
		taken := func(key string) bool {
			return slices.ContainsFunc(format.addIDs(), func(one media.AddID) bool { return one.Key == key })
		}
		if taken("audible") != format.ByFolder {
			t.Errorf("%s: an ASIN names a reading alone", format.MediaType)
		}
	}
}
