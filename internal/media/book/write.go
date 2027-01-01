package book

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
)

// MonitorOption is Readarr's "Monitor" choice when a book is added.
type MonitorOption string

// The book alone, the book and the rest of its series, or nothing.
const (
	MonitorBook          MonitorOption = "book_only"
	MonitorBookAndSeries MonitorOption = "book_and_series"
	MonitorNone          MonitorOption = "none"
)

// Valid reports whether the option is one of the three.
func (o MonitorOption) Valid() bool {
	return o == MonitorBook || o == MonitorBookAndSeries || o == MonitorNone
}

// releaseKind is the work_date kind the planner, the calendar and "Not out yet" read; one date per book.
const releaseKind = "release"

// Fields of a book other than the base ones, as stored in work_field.
const (
	FieldStatus         = "status"
	FieldSubtitle       = "subtitle"
	FieldPublisher      = "publisher"
	FieldPages          = "pages"
	FieldSeriesPosition = "series_position"
	FieldSeries         = "series"
	FieldAbridged       = "abridged"
	FieldPublished      = "published"
	FieldImages         = "images"
)

// ToWrite turns a merged book into what the library stores; now decides whether it is out yet.
func ToWrite(format Format, book Book, now time.Time) library.SeriesWrite {
	var yearPtr, runtimePtr *int64
	if book.Year > 0 {
		year := int64(book.Year)
		yearPtr = &year
	}
	if book.RuntimeMin > 0 {
		runtime := int64(book.RuntimeMin) * 60_000
		runtimePtr = &runtime
	}
	source := ""
	if len(book.Sources) > 0 {
		source = book.Sources[0]
	}
	write := library.SeriesWrite{
		Mark:             library.MarkOf(settings.OnlyProvisional(book.Sources)),
		Work:             library.WorkIdentity{MediaType: format.MediaType, CanonicalTitle: book.Title, SortTitle: library.SortTitleIn(book.Title, book.Language), Subtype: showSubtypeOf(book)},
		Year:             yearPtr,
		OriginalLanguage: book.Language,
		RuntimeMs:        runtimePtr,
		Description:      book.Overview,
		IDs:              format.idWrites(book.IDs),
		Aliases:          book.Aliases,
		AliasSource:      "book-merge",
		Genres:           subjectGenres(book.Genres),
		GenreSource:      source,
		GenreTree:        GenreTree.Key,
		KnownGenresOnly:  true,
		Network:          book.Publisher,
		OrganisationKind: "publisher",
		// A book carries no certification Solarr can read: the rating limit leaves it alone.
		CertificationAge: -1,
		Fields:           fieldWrites(book, source, now),
		LeadRole:         RoleAuthor,
	}
	for i, rating := range book.Ratings {
		entry := library.SeriesRatingWrite{Provider: rating.Provider, Score: rating.Score, Votes: rating.Votes}
		if i == 0 {
			write.Rating = &entry
		} else {
			write.MoreRatings = append(write.MoreRatings, entry)
		}
	}
	if day := releaseDay(book); day != "" {
		write.Dates = append(write.Dates, library.SeriesDateWrite{Kind: releaseKind, Date: day, Source: source})
	}
	for _, credit := range book.Credits {
		key := PersonKey(credit.Name)
		if key == "" {
			continue
		}
		entry := library.SeriesCreditWrite{
			Provider: ProviderPerson, ExternalID: key, Name: strings.TrimSpace(credit.Name), ImageURL: credit.Image, Role: credit.Role, Ord: credit.Order,
		}
		entry.SortName = library.AuthorSort(entry.Name)
		if credit.OpenLibrary != "" {
			entry.ExternalIDs = []library.ExternalIDWrite{{Provider: ProviderOpenLibraryAuthor, ExternalID: credit.OpenLibrary}}
		}
		write.Credits = append(write.Credits, entry)
	}
	if book.Series != nil && book.Series.Name != "" {
		// Keyed by name: Audible gives one series several ASINs, which made it several collections.
		write.Franchise = &library.SeriesFranchiseWrite{Provider: ProviderSeries, ExternalID: PersonKey(book.Series.Name), Name: book.Series.Name}
	}
	if show := book.Show; show != nil {
		if show.DirectoryID != "" {
			write.IDs = append(write.IDs, library.ExternalIDWrite{Provider: ProviderPodcastShow, ExternalID: show.DirectoryID})
		}
		if show.FeedURL != "" {
			write.IDs = append(write.IDs, library.ExternalIDWrite{Provider: ProviderPodcastFeed, ExternalID: show.FeedURL})
		}
	}
	for _, episode := range book.Episodes {
		write.Parts = append(write.Parts, episodePartWrite(episode))
	}
	return write
}

// releaseDay is the day the book is out: this reading's or edition's date when it is a full one, else the first of its
// year of first publication. A book with no date is wanted at once.
func releaseDay(book Book) string {
	if len(book.Published) >= 10 {
		return book.Published[:10]
	}
	if book.Year > 0 {
		return strconv.Itoa(book.Year) + "-01-01"
	}
	return ""
}

// StatusOn says whether the book is out at now.
func (b Book) StatusOn(now time.Time) Status {
	day := releaseDay(b)
	if day == "" {
		return StatusPublished
	}
	at, err := time.Parse("2006-01-02", day)
	if err != nil || !at.After(now) {
		return StatusPublished
	}
	return StatusAnnounced
}

// Provider is the key a work id of the format is stored under. A book's work ids name the writing, which its audiobook
// shares, and an id belongs to one work: an audiobook keeps them under keys of its own, as TMDB's films do
// ("tmdb:movie"). An ASIN names the reading itself.
func (f Format) Provider(base string) string {
	if !f.ByFolder || base == ProviderAudible {
		return base
	}
	return base + ":" + f.MediaType
}

// addIDs are the keys NamedIDs takes for this format, under the names the metadata sources go by.
func (f Format) addIDs() []media.AddID {
	bases := []struct{ source, base string }{
		{ProviderOpenLibrary, ProviderOpenLibrary}, {ProviderHardcover, ProviderHardcover}, {ProviderGoogleBooks, ProviderGoogleBooks},
		{ProviderGoodreads, ProviderGoodreads}, {ProviderFantLab, ProviderFantLab}, {ProviderBookBrainz, ProviderBookBrainz}, {ProviderDNB, ProviderDNB},
	}
	if f.ByFolder {
		bases = append(bases, []struct{ source, base string }{
			{ProviderAudible, ProviderAudible}, {ProviderITunes, ProviderITunes}, {"musicbrainz", ProviderMusicBrainz},
		}...)
	}
	bases = append(bases, struct{ source, base string }{ProviderISBN, ProviderISBN})
	out := make([]media.AddID, 0, len(bases))
	for _, one := range bases {
		out = append(out, media.AddID{Source: one.source, Key: f.Provider(one.base)})
	}
	return out
}

func (f Format) idWrites(ids IDs) []library.ExternalIDWrite {
	var writes []library.ExternalIDWrite
	add := func(provider, id string) {
		if id != "" {
			writes = append(writes, library.ExternalIDWrite{Provider: f.Provider(provider), ExternalID: id})
		}
	}
	add(ProviderAudible, ids.ASIN)
	add(ProviderOpenLibrary, ids.OpenLibrary)
	add(ProviderGoogleBooks, ids.GoogleBooks)
	add(ProviderISBN, ids.ISBN)
	add(ProviderWikidata, ids.Wikidata)
	add(ProviderGoodreads, ids.Goodreads)
	add(ProviderHardcover, ids.Hardcover)
	add(ProviderITunes, ids.ITunes)
	add(ProviderFantLab, ids.FantLab)
	add(ProviderBookBrainz, ids.BookBrainz)
	add(ProviderDNB, ids.DNB)
	add(ProviderMusicBrainz, ids.MusicBrainz)
	add(ProviderPodcast, ids.Podcast)
	return writes
}

// idsOf reads a stored work's ids back.
func (f Format) idsOf(provider map[string]string) IDs {
	return IDs{
		OpenLibrary: provider[f.Provider(ProviderOpenLibrary)], ASIN: provider[ProviderAudible], GoogleBooks: provider[f.Provider(ProviderGoogleBooks)],
		ISBN: provider[f.Provider(ProviderISBN)], Goodreads: provider[f.Provider(ProviderGoodreads)],
		Hardcover: provider[f.Provider(ProviderHardcover)], ITunes: provider[f.Provider(ProviderITunes)], FantLab: provider[f.Provider(ProviderFantLab)],
		BookBrainz: provider[f.Provider(ProviderBookBrainz)], DNB: provider[f.Provider(ProviderDNB)], MusicBrainz: provider[f.Provider(ProviderMusicBrainz)], Podcast: provider[f.Provider(ProviderPodcast)],
	}
}

func fieldWrites(book Book, source string, now time.Time) []library.SeriesFieldWrite {
	var fields []library.SeriesFieldWrite
	add := func(field, value string) {
		if strings.TrimSpace(value) != "" {
			fields = append(fields, library.SeriesFieldWrite{Field: field, Provider: source, Value: value})
		}
	}
	add(FieldStatus, string(book.StatusOn(now)))
	add(FieldSubtitle, book.Subtitle)
	add(FieldPublisher, book.Publisher)
	add(FieldPublished, book.Published)
	if book.Pages > 0 {
		add(FieldPages, strconv.Itoa(book.Pages))
	}
	if book.Abridged {
		add(FieldAbridged, "true")
	}
	if book.Series != nil {
		add(FieldSeries, book.Series.Name)
		add(FieldSeriesPosition, book.Series.Position)
	}
	if len(book.Images) > 0 {
		if encoded, err := json.Marshal(book.Images); err == nil {
			add(FieldImages, string(encoded))
		}
	}
	return fields
}

// ShowSubtype is the work subtype of a podcast or news show, which its own library level lists.
const ShowSubtype = "Show"

func showSubtypeOf(book Book) string {
	if book.IsShow {
		return ShowSubtype
	}
	return ""
}

// episodePartWrite is an episode as a part; episodes are never wanted, since nothing is downloaded for a show.
func episodePartWrite(episode Episode) library.SeriesPartWrite {
	part := library.SeriesPartWrite{MediaRef: episode.Ref, SortKey: episode.SortKey, Title: episode.Title, Date: episode.Date}
	if episode.RuntimeMs > 0 {
		part.RuntimeMs = &episode.RuntimeMs
	}
	if episode.GUID != "" {
		part.ExternalIDs = []library.ExternalIDWrite{{Provider: ProviderPodcast + ":guid", ExternalID: episode.GUID}}
	}
	return part
}
