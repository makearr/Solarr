// Package book is the books and audiobooks media types over one implementation, differing only in Format; core sees works and items only (ADR-23).
package book

import "strings"

// Provider names, as stored in work_external_id and person_external_id.
const (
	ProviderOpenLibrary = "openlibrary"
	// ProviderOpenLibraryAuthor is a person's Open Library author id, "OL26320A", beside the name they are kept under.
	ProviderOpenLibraryAuthor = "openlibrary:author"
	ProviderGoogleBooks       = "googlebooks"
	ProviderAudible           = "audible"
	ProviderISBN              = "isbn"
	ProviderGoodreads         = "goodreads"
	ProviderHardcover         = "hardcover"
	ProviderITunes            = "itunes"
	ProviderFantLab           = "fantlab"
	ProviderBookBrainz        = "bookbrainz"
	ProviderDNB               = "dnb"
	// ProviderMusicBrainz is the release group an audio drama episode is, under the name the music library knows it by.
	ProviderMusicBrainz = "musicbrainz:release-group"
	ProviderWikidata    = "wikidata"
	ProviderPodcast     = "podcast"
	ProviderPodcastShow = "podcast:show"
	ProviderPodcastFeed = "podcast:feed"
	// ProviderSeries keeps a book series on its collection row, by Wikidata's item or the provider's own name for it.
	ProviderSeries = "book:series"
	// ProviderPerson names an author or narrator by their name, so one writer is one person in every book library.
	ProviderPerson = "book:person"
)

// Roles a book stores, in the credit table's vocabulary.
const (
	RoleAuthor     = "author"
	RoleNarrator   = "narrator"
	RoleTranslator = "translator"
)

// Status is where a book stands before it is out.
type Status string

// A book is announced until its publication date, then published.
const (
	StatusAnnounced Status = "announced"
	StatusPublished Status = "published"
)

// IDs are the identifiers one book carries at the providers; empty means unknown.
type IDs struct {
	OpenLibrary string
	// Wikidata is the item (Q...) Wikidata records for the book.
	Wikidata    string
	GoogleBooks string
	ASIN        string
	ISBN        string
	Goodreads   string
	Hardcover   string
	ITunes      string
	FantLab     string
	BookBrainz  string
	// DNB is the Deutsche Nationalbibliothek's record of one edition.
	DNB string
	// MusicBrainz is a release group (audio drama episodes are listed only there); only an audiobook library writes it.
	MusicBrainz string
	// Podcast names an episode by its show and its feed guid or title; only a podcast library writes it.
	Podcast string
	// Archive is the Internet Archive item an Open Library doc names; it is learnt per fetch, never stored.
	Archive string
}

// Empty says no provider id is known.
func (ids IDs) Empty() bool { return ids == IDs{} }

// Credit is one person's part in a book.
// OpenLibrary is the person's Open Library author id when the source pairs names with ids.
type Credit struct {
	Name        string
	Image       string
	Role        string
	Order       int
	OpenLibrary string
}

// Image is one picture of a book: its cover, kept as a "poster" as every work's picture is.
type Image struct {
	Kind   string `json:"kind"`
	URL    string `json:"url"`
	Source string `json:"source,omitempty"`
}

// Rating is one provider's score, on a scale of 0 to 10.
type Rating struct {
	Provider string
	Score    float64
	Votes    int64
}

// ShowFacts is what the directory and the feed say of a show itself, kept on its series.
type ShowFacts struct {
	Description, Author, Cover string
	DirectoryID, FeedURL       string
}

// Episode is one episode of a show: a part of its work, in the group of its season or year.
type Episode struct {
	// Group is the season or year item the part sits under ("s03", "y2023"); Ref is "<group>:e<number>.<hash of its key>".
	Group, Ref, SortKey            string
	Title, Date, Description, GUID string
	RuntimeMs                      int64
}

// Series is the series a book belongs to, with the book's place in it ("1", "2.5").
type Series struct {
	// Key is Wikidata's item when it names the series, else the provider's id or the name itself.
	Key      string
	Name     string
	Position string
}

// Book is one book, merged from every source that knew it. Published is yyyy-MM-dd, yyyy-MM or yyyy, or empty.
type Book struct {
	// Failed lists the sources that were asked and answered an error, not "no such book".
	Failed []string
	IDs    IDs
	// Show is what the directory and the feed know of a show; nil for a book.
	Show *ShowFacts
	// IsShow says the work is a podcast or news show, whose episodes are its parts.
	IsShow bool
	// Episodes are a show's parts, one per episode file.
	Episodes []Episode
	Title    string
	Subtitle string
	Aliases  []string
	Overview string
	Year     int
	// Published is when this edition or reading came out; Year is the work's first publication.
	Published string
	Language  string
	Publisher string
	Pages     int
	// RuntimeMin is an audiobook's length.
	RuntimeMin int
	Abridged   bool
	Genres     []string
	Ratings    []Rating
	Images     []Image
	Credits    []Credit
	Series     *Series
	// Sources names the providers that supplied it, in the order they were read.
	Sources []string
	// spareGenres are genres to fall back on when no provider names any: Wikidata's.
	spareGenres []string
	// spareLanguage is one of several Wikidata names, for a book no provider names the language of.
	spareLanguage string
}

// Authors are the book's authors' names, in credit order.
func (b Book) Authors() []string {
	var names []string
	for _, credit := range b.Credits {
		if credit.Role == RoleAuthor {
			names = append(names, credit.Name)
		}
	}
	return names
}

// PersonKey is the id a person is kept under: their name, lower case, its words single spaced and its dots gone, so
// "J.R.R. Tolkien" and "J. R. R. Tolkien" are one writer.
func PersonKey(name string) string {
	cleaned := strings.NewReplacer(".", " ", ",", " ").Replace(strings.ToLower(name))
	return strings.Join(strings.Fields(cleaned), " ")
}
