package book

import (
	"cmp"
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/metadata/audible"
	"github.com/makearr/Solarr/internal/metadata/bookbrainz"
	"github.com/makearr/Solarr/internal/metadata/dnb"
	"github.com/makearr/Solarr/internal/metadata/fantlab"
	"github.com/makearr/Solarr/internal/metadata/googlebooks"
	"github.com/makearr/Solarr/internal/metadata/hardcover"
	"github.com/makearr/Solarr/internal/metadata/internetarchive"
	"github.com/makearr/Solarr/internal/metadata/itunes"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
	"github.com/makearr/Solarr/internal/metadata/wikidata"
	"github.com/makearr/Solarr/internal/platform/language"
)

// Source names, as listed in Book.Sources.
const (
	sourceOpenLibrary = "openlibrary"
	sourceGoogleBooks = "googlebooks"
	sourceArchive     = "internetarchive"
	sourceAudible     = "audible"
	sourceWikidata    = "wikidata"
	sourceITunes      = "itunes"
	sourceFantLab     = "fantlab"
	sourceBookBrainz  = "bookbrainz"
	sourceDNB         = "dnb"
	sourceHardcover   = "hardcover"
)

const (
	// maxGenres bounds the subjects kept: Open Library lists hundreds for a classic.
	maxGenres = 12
	maxAlias  = 10
)

// languageCode is a provider's language as ISO 639-1, the code itself when it is already two letters.
func languageCode(name string) string {
	if code := language.Code(name); code != "" {
		return code
	}
	if lowered := strings.ToLower(strings.TrimSpace(name)); len(lowered) == 2 {
		return lowered
	}
	return ""
}

// FromOpenLibrary turns Open Library's work and its search document into a book; authors name the work's writers with
// their Open Library ids, for their photos.
func FromOpenLibrary(work openlibrary.Work, doc openlibrary.Doc) Book {
	book := Book{
		IDs:   IDs{OpenLibrary: cmp.Or(strings.TrimPrefix(work.Key, "/works/"), doc.WorkID())},
		Title: cmp.Or(work.Title, doc.Title), Subtitle: cmp.Or(work.Subtitle, doc.Subtitle), Overview: cleanText(string(work.Description)),
		Year: doc.FirstPublishYear, Pages: doc.Pages, Sources: []string{sourceOpenLibrary},
	}
	if book.Year == 0 {
		book.Year = yearOf(work.FirstPublished)
	}
	if len(doc.Languages) > 0 {
		book.Language = languageCode(doc.Languages[0])
	}
	if len(doc.Publishers) > 0 {
		book.Publisher = doc.Publishers[0]
	}
	if len(doc.Goodreads) > 0 {
		book.IDs.Goodreads = doc.Goodreads[0]
	}
	if len(doc.Google) > 0 {
		book.IDs.GoogleBooks = doc.Google[0]
	}
	if len(doc.Archive) > 0 {
		book.IDs.Archive = doc.Archive[0]
	}
	book.IDs.ISBN = firstISBN13(doc.ISBN)
	subjects := work.Subjects
	if len(subjects) == 0 {
		subjects = doc.Subjects
	}
	book.Genres = genresOf(subjects)
	if doc.RatingsAverage > 0 {
		book.Ratings = []Rating{{Provider: sourceOpenLibrary, Score: doc.RatingsAverage * 2, Votes: doc.RatingsCount}}
	}
	covers := slices.Clone(work.Covers)
	if doc.CoverID > 0 && !slices.Contains(covers, doc.CoverID) {
		covers = append([]int64{doc.CoverID}, covers...)
	}
	for _, cover := range covers {
		if url := openlibrary.CoverURL(cover); url != "" && len(book.Images) < 6 {
			book.Images = append(book.Images, Image{Kind: "poster", URL: url, Source: sourceOpenLibrary})
		}
	}
	// The names are the document's, so an id is an author's only from a list as long as theirs.
	keys := doc.AuthorKeys
	if len(keys) != len(doc.AuthorNames) {
		keys = work.AuthorIDs()
	}
	for index, name := range doc.AuthorNames {
		credit := Credit{Name: name, Role: RoleAuthor, Order: index}
		if len(keys) == len(doc.AuthorNames) {
			credit.Image = openlibrary.AuthorPhotoURL(keys[index])
		}
		if len(doc.AuthorKeys) == len(doc.AuthorNames) {
			credit.OpenLibrary = doc.AuthorKeys[index]
		}
		book.Credits = append(book.Credits, credit)
	}
	return book
}

// FromGoogleBooks turns a Google Books volume into a book.
func FromGoogleBooks(volume googlebooks.Volume) Book {
	info := volume.VolumeInfo
	book := Book{
		IDs:   IDs{GoogleBooks: volume.ID, ISBN: volume.ISBN()},
		Title: info.Title, Subtitle: info.Subtitle, Overview: cleanText(info.Description), Year: volume.Year(),
		Published: info.PublishedDate, Language: languageCode(info.Language), Publisher: info.Publisher, Pages: info.PageCount,
		Genres: genresOf(info.Categories), Sources: []string{sourceGoogleBooks},
	}
	if len(book.IDs.ISBN) != 13 {
		book.IDs.ISBN = ""
	}
	if info.AverageRating > 0 {
		book.Ratings = []Rating{{Provider: sourceGoogleBooks, Score: info.AverageRating * 2, Votes: info.RatingsCount}}
	}
	if cover := volume.Cover(); cover != "" {
		book.Images = []Image{{Kind: "poster", URL: cover, Source: sourceGoogleBooks}}
	}
	for index, name := range info.Authors {
		book.Credits = append(book.Credits, Credit{Name: name, Role: RoleAuthor, Order: index})
	}
	return book
}

// FromAudible turns Audnexus's audiobook into a book: the reading, with its narrators, length and series.
func FromAudible(in audible.Book) Book {
	book := Book{
		IDs:   IDs{ASIN: in.ASIN},
		Title: in.Title, Subtitle: in.Subtitle, Overview: cleanText(cmp.Or(in.Summary, in.Description)), Year: in.Year(),
		Language: languageCode(in.Language), Publisher: in.Publisher, RuntimeMin: in.RuntimeLengthMin, Abridged: in.Abridged(),
		Sources: []string{sourceAudible},
	}
	if len(in.ReleaseDate) >= 10 {
		book.Published = in.ReleaseDate[:10]
	}
	if isbn := strings.ReplaceAll(in.ISBN, "-", ""); len(isbn) == 13 {
		book.IDs.ISBN = isbn
	}
	for _, genre := range in.Genres {
		if genre.Type == "genre" && !slices.Contains(book.Genres, genre.Name) {
			book.Genres = append(book.Genres, genre.Name)
		}
	}
	if score, err := strconv.ParseFloat(in.Rating, 64); err == nil && score > 0 {
		book.Ratings = []Rating{{Provider: sourceAudible, Score: score * 2}}
	}
	if in.Image != "" {
		book.Images = []Image{{Kind: "poster", URL: in.Image, Source: sourceAudible}}
	}
	if in.SeriesPrimary != nil && in.SeriesPrimary.Name != "" {
		book.Series = &Series{Key: cmp.Or(in.SeriesPrimary.ASIN, in.SeriesPrimary.Name), Name: in.SeriesPrimary.Name, Position: cleanPosition(in.SeriesPrimary.Position)}
	}
	for index, author := range in.Authors {
		book.Credits = append(book.Credits, Credit{Name: author.Name, Role: RoleAuthor, Order: index})
	}
	for index, narrator := range in.Narrators {
		book.Credits = append(book.Credits, Credit{Name: narrator.Name, Role: RoleNarrator, Order: index})
	}
	return book
}

// FromITunes turns an iTunes audiobook into a book: the reading's author, description, genre and cover.
func FromITunes(in itunes.Audiobook) Book {
	book := Book{
		IDs:   IDs{ITunes: strconv.FormatInt(in.CollectionID, 10)},
		Title: in.Title(), Overview: cleanText(in.Description), Year: in.Year(), Abridged: in.Abridged(), Sources: []string{sourceITunes},
	}
	if len(in.ReleaseDate) >= 10 {
		book.Published = in.ReleaseDate[:10]
	}
	if in.Genre != "" {
		book.Genres = genresOf([]string{in.Genre})
	}
	if cover := in.Cover(); cover != "" {
		book.Images = []Image{{Kind: "poster", URL: cover, Source: sourceITunes}}
	}
	if in.Author != "" {
		book.Credits = []Credit{{Name: in.Author, Role: RoleAuthor}}
	}
	return book
}

// FromFantLab turns a FantLab work into a book. Its title is the original's where it has one, as Russian names match
// no release; the Russian name is kept as another name.
func FromFantLab(in fantlab.Work) Book {
	book := Book{
		IDs:   IDs{FantLab: strconv.FormatInt(in.ID, 10)},
		Title: cmp.Or(in.Original, in.Name), Overview: cleanText(in.Description), Year: in.Year, Sources: []string{sourceFantLab},
	}
	if in.Original != "" && in.Name != "" {
		book.Aliases = []string{in.Name}
	}
	if score, err := strconv.ParseFloat(in.Rating.Rating, 64); err == nil && score > 0 {
		book.Ratings = []Rating{{Provider: sourceFantLab, Score: score, Votes: in.Rating.Voters}}
	}
	if cover := in.Cover(); cover != "" {
		book.Images = []Image{{Kind: "poster", URL: cover, Source: sourceFantLab}}
	}
	for index, author := range in.Authors {
		book.Credits = append(book.Credits, Credit{Name: cmp.Or(author.Original, author.Name), Role: RoleAuthor, Order: index})
	}
	return book
}

// FromBookBrainz turns a BookBrainz work into a book; the annotation is its overview.
func FromBookBrainz(in bookbrainz.Work) Book {
	book := Book{IDs: IDs{BookBrainz: in.BBID}, Title: in.Name, Overview: cleanText(in.Annotation), Language: in.Language, Sources: []string{sourceBookBrainz}}
	for index, author := range in.Authors {
		book.Credits = append(book.Credits, Credit{Name: author, Role: RoleAuthor, Order: index})
	}
	return book
}

// FromDNB turns the Deutsche Nationalbibliothek's record of an edition into a book. Its year is the edition's, so an
// earlier first publication from another source wins.
func FromDNB(in dnb.Record) Book {
	book := Book{
		IDs:   IDs{DNB: in.ID, ISBN: firstISBN13(in.ISBNs)},
		Title: in.Title, Subtitle: in.Subtitle, Year: in.Year, Language: languageCode(in.Language), Publisher: in.Publisher, Pages: in.Pages,
		RuntimeMin: in.Minutes, Sources: []string{sourceDNB},
	}
	if in.OriginalTitle != "" {
		book.Aliases = []string{in.OriginalTitle}
	}
	for role, names := range map[string][]string{RoleAuthor: in.Authors, RoleTranslator: in.Translators, RoleNarrator: in.Narrators} {
		for index, name := range names {
			book.Credits = append(book.Credits, Credit{Name: name, Role: role, Order: index})
		}
	}
	slices.SortStableFunc(book.Credits, func(a, b Credit) int { return cmp.Compare(a.Role, b.Role) })
	return book
}

// FromHardcover turns a Hardcover book into a book.
func FromHardcover(in hardcover.Book) Book {
	book := Book{
		IDs:   IDs{Hardcover: in.ID, ISBN: firstISBN13(in.ISBNs)},
		Title: in.Title, Subtitle: in.Subtitle, Overview: cleanText(in.Description), Year: in.ReleaseYear, Pages: in.Pages,
		Genres: genresOf(in.Genres), Sources: []string{sourceHardcover},
	}
	if in.Rating > 0 {
		book.Ratings = []Rating{{Provider: sourceHardcover, Score: in.Rating * 2, Votes: in.RatingsCount}}
	}
	if cover := in.Cover(); cover != "" {
		book.Images = []Image{{Kind: "poster", URL: cover, Source: sourceHardcover}}
	}
	for index, name := range in.Authors {
		book.Credits = append(book.Credits, Credit{Name: name, Role: RoleAuthor, Order: index})
	}
	return book
}

// FromWikidata turns what Wikidata's item says of a book into one: the Wikipedia lead, the first publication, its series
// and its writers, never a title.
func FromWikidata(in wikidata.WorkFacts) Book {
	book := Book{
		IDs:      IDs{OpenLibrary: in.IDs.OpenLibrary, GoogleBooks: in.IDs.GoogleBooks, ISBN: in.IDs.ISBN, Goodreads: in.IDs.Goodreads, Wikidata: in.QID},
		Overview: in.Summary, Year: yearOf(in.Date), spareGenres: in.Genres, Sources: []string{sourceWikidata},
	}
	if in.OriginalTitle != "" {
		// The title in the language it was written in names folders and matches releases badly; it is another name.
		book.Aliases = []string{in.OriginalTitle}
	}
	// Several are in no order, so none of them may lead a provider that names one.
	switch len(in.Languages) {
	case 0:
	case 1:
		book.Language = in.Languages[0]
	default:
		book.spareLanguage = in.Languages[0]
	}
	if in.Series != nil {
		book.Series = &Series{Key: in.Series.QID, Name: in.Series.Name, Position: cleanPosition(in.Series.Position)}
	}
	for index, name := range in.Makers {
		book.Credits = append(book.Credits, Credit{Name: name, Role: RoleAuthor, Order: index})
	}
	return book
}

// Merge fills what the first book lacks from the second: the first is the preferred source, so a value it holds is
// never replaced. Lists it has stay its own, except ratings and pictures, which are the union, and credits, where a
// role it lacks (an audiobook's narrators) is taken from the second.
func Merge(first, second Book) Book {
	merged := first
	merged.IDs = IDs{
		OpenLibrary: cmp.Or(first.IDs.OpenLibrary, second.IDs.OpenLibrary), GoogleBooks: cmp.Or(first.IDs.GoogleBooks, second.IDs.GoogleBooks),
		ASIN: cmp.Or(first.IDs.ASIN, second.IDs.ASIN), ISBN: cmp.Or(first.IDs.ISBN, second.IDs.ISBN), Goodreads: cmp.Or(first.IDs.Goodreads, second.IDs.Goodreads),
		Wikidata: cmp.Or(first.IDs.Wikidata, second.IDs.Wikidata), Hardcover: cmp.Or(first.IDs.Hardcover, second.IDs.Hardcover), ITunes: cmp.Or(first.IDs.ITunes, second.IDs.ITunes), FantLab: cmp.Or(first.IDs.FantLab, second.IDs.FantLab), MusicBrainz: cmp.Or(first.IDs.MusicBrainz, second.IDs.MusicBrainz), BookBrainz: cmp.Or(first.IDs.BookBrainz, second.IDs.BookBrainz), DNB: cmp.Or(first.IDs.DNB, second.IDs.DNB), Archive: cmp.Or(first.IDs.Archive, second.IDs.Archive),
	}
	merged.Title = cmp.Or(first.Title, second.Title)
	merged.Subtitle = cmp.Or(first.Subtitle, second.Subtitle)
	merged.Overview = cmp.Or(first.Overview, second.Overview)
	merged.Year = cmp.Or(first.Year, second.Year)
	merged.Published = cmp.Or(first.Published, second.Published)
	merged.Language = cmp.Or(first.Language, second.Language)
	merged.Publisher = cmp.Or(first.Publisher, second.Publisher)
	merged.Pages = cmp.Or(first.Pages, second.Pages)
	merged.RuntimeMin = cmp.Or(first.RuntimeMin, second.RuntimeMin)
	merged.Abridged = first.Abridged || second.Abridged
	if len(merged.Genres) == 0 {
		merged.Genres = second.Genres
	}
	merged.spareLanguage = cmp.Or(first.spareLanguage, second.spareLanguage)
	if len(merged.spareGenres) == 0 {
		merged.spareGenres = second.spareGenres
	}
	if merged.Series == nil {
		merged.Series = second.Series
	} else if second.Series != nil && merged.Series.Position == "" && strings.EqualFold(merged.Series.Name, second.Series.Name) {
		series := *merged.Series
		series.Position = second.Series.Position
		merged.Series = &series
	}
	merged.Credits = mergeCredits(first.Credits, second.Credits)
	for _, rating := range second.Ratings {
		if !slices.ContainsFunc(merged.Ratings, func(have Rating) bool { return have.Provider == rating.Provider }) {
			merged.Ratings = append(slices.Clone(merged.Ratings), rating)
		}
	}
	for _, image := range second.Images {
		if !slices.ContainsFunc(merged.Images, func(have Image) bool { return have.URL == image.URL }) {
			merged.Images = append(slices.Clone(merged.Images), image)
		}
	}
	merged.Aliases = aliasesOf(merged.Title, append(slices.Clone(first.Aliases), append(slices.Clone(second.Aliases), second.Title)...))
	merged.Sources = append(slices.Clone(first.Sources), second.Sources...)
	return merged
}

// mergeCredits keeps the first's credits of each role it has, and takes the second's of a role it lacks; a picture or
// author id the first lacks for someone the second names is taken too.
func mergeCredits(first, second []Credit) []Credit {
	merged := slices.Clone(first)
	for index, credit := range merged {
		if credit.Image == "" {
			if at := slices.IndexFunc(second, func(other Credit) bool { return PersonKey(other.Name) == PersonKey(credit.Name) && other.Image != "" }); at >= 0 {
				merged[index].Image = second[at].Image
			}
		}
		if credit.OpenLibrary == "" {
			if at := slices.IndexFunc(second, func(other Credit) bool {
				return PersonKey(other.Name) == PersonKey(credit.Name) && other.OpenLibrary != ""
			}); at >= 0 {
				merged[index].OpenLibrary = second[at].OpenLibrary
			}
		}
	}
	for _, credit := range second {
		if !slices.ContainsFunc(first, func(have Credit) bool { return have.Role == credit.Role }) {
			merged = append(merged, credit)
		}
	}
	return merged
}

// aliasesOf is the book's other names, each once, never the title itself.
func aliasesOf(title string, names []string) []string {
	var aliases []string
	seen := map[string]bool{strings.ToLower(title): true}
	for _, name := range names {
		name = strings.TrimSpace(name)
		key := strings.ToLower(name)
		if name == "" || seen[key] || len(aliases) >= maxAlias {
			continue
		}
		seen[key] = true
		aliases = append(aliases, name)
	}
	return aliases
}

// genreNoise are subjects Open Library files a book under that say nothing of its genre.
var genreNoise = regexp.MustCompile(`(?i)^(?:accessible book|protected daisy|in library|lending library|overdrive|nyt:|large type books|` +
	`open_syllabus_project|internet archive wishlist|reading level|fiction, general|general)`)

// genresOf keeps a provider's first subjects that read as genres: short, not a bookkeeping tag, "Fiction / Fantasy"
// taken as its last part.
func genresOf(subjects []string) []string {
	var genres []string
	for _, subject := range subjects {
		if parts := strings.Split(subject, "/"); len(parts) > 1 {
			subject = parts[len(parts)-1]
		}
		subject = strings.TrimSpace(subject)
		if subject == "" || len(subject) > 40 || genreNoise.MatchString(subject) || strings.ContainsAny(subject, "()=:") {
			continue
		}
		if !slices.ContainsFunc(genres, func(have string) bool { return strings.EqualFold(have, subject) }) {
			genres = append(genres, subject)
		}
		if len(genres) >= maxGenres {
			break
		}
	}
	return genres
}

var (
	tagPattern        = regexp.MustCompile(`<[^>]*>`)
	blankLinesPattern = regexp.MustCompile(`\n{3,}`)
	yearWordPattern   = regexp.MustCompile(`\b(1[5-9]|20)[0-9]{2}\b`)
)

// cleanText is a description without its HTML, as Audible and Google send it.
func cleanText(text string) string {
	text = strings.NewReplacer("<br>", "\n", "<br/>", "\n", "<br />", "\n", "</p>", "\n\n").Replace(text)
	text = html.UnescapeString(tagPattern.ReplaceAllString(text, ""))
	lines := strings.Split(text, "\n")
	for index, line := range lines {
		lines[index] = strings.TrimSpace(line)
	}
	return strings.TrimSpace(blankLinesPattern.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}

var positionPattern = regexp.MustCompile(`[0-9]*\.?[0-9]+`)

// cleanPosition is a place in a series as a number: Audible sends "Book 1" and "2, Dramatized Adaptation".
func cleanPosition(position string) string {
	if found := positionPattern.FindString(position); found != "" {
		return found
	}
	return strings.TrimSpace(position)
}

func firstISBN13(isbns []string) string {
	for _, isbn := range isbns {
		if len(isbn) == 13 && (strings.HasPrefix(isbn, "978") || strings.HasPrefix(isbn, "979")) {
			return isbn
		}
	}
	return ""
}

func yearOf(day string) int {
	if len(day) < 4 {
		return 0
	}
	year, err := strconv.Atoi(day[:4])
	if err != nil {
		// Open Library writes "May 1987" as often as "1987".
		if found := yearWordPattern.FindString(day); found != "" {
			year, _ = strconv.Atoi(found)
		}
	}
	return year
}

// FromArchive is what the Internet Archive holds of a book it has by ISBN: a description, subjects, language, publisher and a cover.
func FromArchive(in internetarchive.Item) Book {
	book := Book{Title: in.Title, Overview: cleanText(in.Description), Language: languageCode(in.Language), Publisher: in.Publisher, Published: in.Date,
		Genres: genresOf(in.Subjects), Sources: []string{sourceArchive}}
	if in.Cover != "" {
		book.Images = []Image{{Kind: "poster", URL: in.Cover, Source: sourceArchive}}
	}
	return book
}
