// Package openlibrary reads Open Library (openlibrary.org): works, their editions and their authors, keyless. It is
// what Audiobookshelf and LazyLibrarian ask for books, and the book libraries' lead provider: its work id names a book.
package openlibrary

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

// ErrNotFound means Open Library knows nothing under that id.
var ErrNotFound = errors.New("openlibrary: not found")

const (
	baseURL          = "https://openlibrary.org"
	coversURL        = "https://covers.openlibrary.org"
	maxResponseBytes = 8 << 20
	// searchFields are what a search answers of each work: enough to add one without asking again.
	searchFields = "key,title,subtitle,author_name,author_key,first_publish_year,isbn,publisher,number_of_pages_median," +
		"language,cover_i,subject,edition_count,ratings_average,ratings_count,id_goodreads,id_google,id_amazon,ia"
)

// workPattern, authorPattern and editionPattern are the only id shapes that reach a request.
var (
	workPattern    = regexp.MustCompile(`^OL[0-9]+W$`)
	authorPattern  = regexp.MustCompile(`^OL[0-9]+A$`)
	editionPattern = regexp.MustCompile(`^OL[0-9]+M$`)
	isbnPattern    = regexp.MustCompile(`^(?:[0-9]{9}[0-9X]|[0-9]{13})$`)
)

// Getter is the one method of httpx.Client this package needs.
type Getter interface {
	GetJSON(ctx context.Context, address string, limit int64, into any) error
}

// Client asks Open Library.
type Client struct {
	http Getter
	base string
}

// New builds a client over an httpx client carrying Open Library's own rate bucket.
func New(client Getter) Client { return Client{http: client, base: baseURL} }

// Doc is one work a search found, with what its editions say together.
type Doc struct {
	Key              string   `json:"key"`
	Title            string   `json:"title"`
	Subtitle         string   `json:"subtitle"`
	AuthorNames      []string `json:"author_name"`
	AuthorKeys       []string `json:"author_key"`
	FirstPublishYear int      `json:"first_publish_year"`
	ISBN             []string `json:"isbn"`
	Publishers       []string `json:"publisher"`
	Pages            int      `json:"number_of_pages_median"`
	Languages        []string `json:"language"`
	CoverID          int64    `json:"cover_i"`
	Subjects         []string `json:"subject"`
	EditionCount     int      `json:"edition_count"`
	RatingsAverage   float64  `json:"ratings_average"`
	RatingsCount     int64    `json:"ratings_count"`
	Goodreads        []string `json:"id_goodreads"`
	Google           []string `json:"id_google"`
	Amazon           []string `json:"id_amazon"`
	Archive          []string `json:"ia"`
}

// WorkID is the doc's work id, "OL27482W".
func (d Doc) WorkID() string { return strings.TrimPrefix(d.Key, "/works/") }

// Text is Open Library's description or bio, which is a string or an object holding one.
type Text string

// UnmarshalJSON implements json.Unmarshaler.
func (t *Text) UnmarshalJSON(raw []byte) error {
	var plain string
	if err := json.Unmarshal(raw, &plain); err == nil {
		*t = Text(plain)
		return nil
	}
	var typed struct {
		Value string `json:"value"`
	}
	if err := json.Unmarshal(raw, &typed); err != nil {
		return err
	}
	*t = Text(typed.Value)
	return nil
}

// Work is one work as Open Library describes it.
type Work struct {
	Key            string   `json:"key"`
	Title          string   `json:"title"`
	Subtitle       string   `json:"subtitle"`
	Description    Text     `json:"description"`
	Subjects       []string `json:"subjects"`
	Covers         []int64  `json:"covers"`
	FirstPublished string   `json:"first_publish_date"`
	Authors        []struct {
		Author struct {
			Key string `json:"key"`
		} `json:"author"`
	} `json:"authors"`
}

// AuthorIDs are the work's authors' ids, "OL26320A", in Open Library's order.
func (w Work) AuthorIDs() []string {
	var ids []string
	for _, author := range w.Authors {
		if id := strings.TrimPrefix(author.Author.Key, "/authors/"); authorPattern.MatchString(id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// Author is one author.
type Author struct {
	Key       string            `json:"key"`
	Name      string            `json:"name"`
	BirthDate string            `json:"birth_date"`
	DeathDate string            `json:"death_date"`
	Bio       Text              `json:"bio"`
	Photos    []int64           `json:"photos"`
	RemoteIDs map[string]string `json:"remote_ids"`
}

// Edition is one printing of a work.
type Edition struct {
	Key         string   `json:"key"`
	Title       string   `json:"title"`
	Publishers  []string `json:"publishers"`
	PublishDate string   `json:"publish_date"`
	ISBN13      []string `json:"isbn_13"`
	ISBN10      []string `json:"isbn_10"`
	Pages       int      `json:"number_of_pages"`
	Format      string   `json:"physical_format"`
	Covers      []int64  `json:"covers"`
	Works       []struct {
		Key string `json:"key"`
	} `json:"works"`
	Languages []struct {
		Key string `json:"key"`
	} `json:"languages"`
	// TranslationOf is the title of the book this edition translates, empty for an original.
	TranslationOf string `json:"translation_of"`
	// TranslatedFrom are the languages the edition is translated from; present on a translation that names no original title.
	TranslatedFrom []struct {
		Key string `json:"key"`
	} `json:"translated_from"`
}

// IsTranslation says whether the edition states it is a translation.
func (e Edition) IsTranslation() bool { return e.TranslationOf != "" || len(e.TranslatedFrom) > 0 }

// WorkID is the edition's work id, empty when it names none.
func (e Edition) WorkID() string {
	for _, work := range e.Works {
		if id := strings.TrimPrefix(work.Key, "/works/"); workPattern.MatchString(id) {
			return id
		}
	}
	return ""
}

// SearchPageSize is how many works one search answers at most.
const SearchPageSize = 20

// Search finds works by title and, when given, author; an empty answer is not an error.
func (c Client) Search(ctx context.Context, title, author string, limit int) ([]Doc, error) {
	query := url.Values{"fields": {searchFields}}
	if limit <= 0 || limit > SearchPageSize {
		limit = SearchPageSize
	}
	query.Set("limit", strconv.Itoa(limit))
	switch {
	case isbnPattern.MatchString(strings.ReplaceAll(title, "-", "")):
		query.Set("isbn", strings.ReplaceAll(title, "-", ""))
	case author != "":
		query.Set("title", title)
		query.Set("author", author)
	default:
		query.Set("q", title)
	}
	var found struct {
		Docs []Doc `json:"docs"`
	}
	if err := c.get(ctx, "/search.json?"+query.Encode(), &found); err != nil {
		return nil, err
	}
	return found.Docs, nil
}

// ChartPageSize is how many works one chart page answers.
const ChartPageSize = 20

// Trending reads one page of the works read, borrowed and rated most this week; more says whether another page follows.
func (c Client) Trending(ctx context.Context, page int) (docs []Doc, more bool, err error) {
	query := url.Values{"limit": {strconv.Itoa(ChartPageSize)}, "page": {strconv.Itoa(max(page, 1))}}
	var found struct {
		Works []Doc `json:"works"`
	}
	if err := c.get(ctx, "/trending/weekly.json?"+query.Encode(), &found); err != nil {
		return nil, false, err
	}
	return found.Works, len(found.Works) == ChartPageSize, nil
}

// RatedBefore reads one page of the best-rated works first published in or before the year (0 for any year) that at least
// minRatings readers rated, so a handful of votes cannot top the chart.
func (c Client) RatedBefore(ctx context.Context, year int, minRatings int64, page int) (docs []Doc, more bool, err error) {
	filter := "ratings_count:[" + strconv.FormatInt(minRatings, 10) + " TO *]"
	if year > 0 {
		filter += " AND first_publish_year:[* TO " + strconv.Itoa(year) + "]"
	}
	query := url.Values{
		"fields": {searchFields}, "q": {filter}, "sort": {"rating"}, "limit": {strconv.Itoa(ChartPageSize)}, "page": {strconv.Itoa(max(page, 1))},
	}
	var found struct {
		NumFound int   `json:"numFound"`
		Docs     []Doc `json:"docs"`
	}
	if err := c.get(ctx, "/search.json?"+query.Encode(), &found); err != nil {
		return nil, false, err
	}
	return found.Docs, max(page, 1)*ChartPageSize < found.NumFound, nil
}

// marcLanguages are the catalogue codes Open Library files languages under, by two letter code.
var marcLanguages = map[string]string{"en": "eng", "de": "ger", "fr": "fre", "es": "spa", "it": "ita", "nl": "dut", "pt": "por", "ru": "rus",
	"sv": "swe", "pl": "pol", "ja": "jpn", "zh": "chi", "ko": "kor", "da": "dan", "no": "nor", "fi": "fin", "cs": "cze", "hu": "hun", "tr": "tur"}

func marcLanguage(code string) string {
	if marc, known := marcLanguages[code]; known {
		return marc
	}
	return code
}

// RowQuery narrows a chart of works: zero fields leave their filter off. Sort is "rating", "new" or "" for the most rated.
type RowQuery struct {
	Subject, Author, Publisher, Language, Sort string
	YearFrom, YearTo                           int
	MinRatings                                 int64
}

// Filtered reads one page of the works a row asks for.
func (c Client) Filtered(ctx context.Context, row RowQuery, page int) (docs []Doc, more bool, err error) {
	var terms []string
	quoted := func(field, value string) {
		if value = strings.TrimSpace(strings.ReplaceAll(value, `"`, " ")); value != "" {
			terms = append(terms, field+`:"`+value+`"`)
		}
	}
	quoted("subject", row.Subject)
	quoted("author", row.Author)
	quoted("publisher", row.Publisher)
	quoted("language", marcLanguage(row.Language))
	if row.YearFrom > 0 || row.YearTo > 0 {
		from, to := "*", "*"
		if row.YearFrom > 0 {
			from = strconv.Itoa(row.YearFrom)
		}
		if row.YearTo > 0 {
			to = strconv.Itoa(row.YearTo)
		}
		terms = append(terms, "first_publish_year:["+from+" TO "+to+"]")
	}
	// Ranking by rating needs readers behind it, or one vote tops the chart.
	minimum := row.MinRatings
	if minimum <= 0 {
		minimum = 1
	}
	terms = append(terms, "ratings_count:["+strconv.FormatInt(minimum, 10)+" TO *]")
	sort := row.Sort
	if sort == "" {
		sort = "readinglog"
	}
	query := url.Values{
		"fields": {searchFields}, "q": {strings.Join(terms, " AND ")}, "sort": {sort}, "limit": {strconv.Itoa(ChartPageSize)}, "page": {strconv.Itoa(max(page, 1))},
	}
	var found struct {
		NumFound int   `json:"numFound"`
		Docs     []Doc `json:"docs"`
	}
	if err := c.get(ctx, "/search.json?"+query.Encode(), &found); err != nil {
		return nil, false, err
	}
	return found.Docs, max(page, 1)*ChartPageSize < found.NumFound, nil
}

// ByAuthor finds the works an author wrote, the most published first.
func (c Client) ByAuthor(ctx context.Context, author string, limit int) ([]Doc, error) {
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	query := url.Values{"fields": {searchFields}, "limit": {strconv.Itoa(limit)}, "sort": {"editions"}, "author": {author}}
	var found struct {
		Docs []Doc `json:"docs"`
	}
	if err := c.get(ctx, "/search.json?"+query.Encode(), &found); err != nil {
		return nil, err
	}
	return found.Docs, nil
}

// ByAuthorKey finds one page of the works of the author Open Library keys so, the newest first, with how many there are.
func (c Client) ByAuthorKey(ctx context.Context, authorID string, limit, offset int) ([]Doc, int, error) {
	if !authorPattern.MatchString(authorID) {
		return nil, 0, ErrNotFound
	}
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	query := url.Values{"fields": {searchFields}, "limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(max(offset, 0))},
		"sort": {"new"}, "author_key": {authorID}}
	var found struct {
		NumFound int   `json:"numFound"`
		Docs     []Doc `json:"docs"`
	}
	if err := c.get(ctx, "/search.json?"+query.Encode(), &found); err != nil {
		return nil, 0, err
	}
	return found.Docs, found.NumFound, nil
}

// Doc reads what the search index says of one work: its editions' ids, publishers and pages in one request.
func (c Client) Doc(ctx context.Context, workID string) (Doc, error) {
	if !workPattern.MatchString(workID) {
		return Doc{}, ErrNotFound
	}
	query := url.Values{"q": {"key:/works/" + workID}, "fields": {searchFields}, "limit": {"1"}}
	var found struct {
		Docs []Doc `json:"docs"`
	}
	if err := c.get(ctx, "/search.json?"+query.Encode(), &found); err != nil {
		return Doc{}, err
	}
	if len(found.Docs) == 0 {
		return Doc{}, ErrNotFound
	}
	return found.Docs[0], nil
}

// Work reads one work by id.
func (c Client) Work(ctx context.Context, workID string) (Work, error) {
	if !workPattern.MatchString(workID) {
		return Work{}, ErrNotFound
	}
	var work Work
	if err := c.record(ctx, "/works/"+workID, &work); err != nil {
		return Work{}, err
	}
	return work, nil
}

// Author reads one author by id.
func (c Client) Author(ctx context.Context, authorID string) (Author, error) {
	if !authorPattern.MatchString(authorID) {
		return Author{}, ErrNotFound
	}
	var author Author
	if err := c.record(ctx, "/authors/"+authorID, &author); err != nil {
		return Author{}, err
	}
	return author, nil
}

// ByISBN reads the edition an ISBN names, which names its work.
func (c Client) ByISBN(ctx context.Context, isbn string) (Edition, error) {
	isbn = strings.ReplaceAll(strings.TrimSpace(isbn), "-", "")
	if !isbnPattern.MatchString(isbn) {
		return Edition{}, ErrNotFound
	}
	var edition Edition
	if err := c.get(ctx, "/isbn/"+isbn+".json", &edition); err != nil {
		return Edition{}, err
	}
	return edition, nil
}

// Edition reads one edition by id.
func (c Client) Edition(ctx context.Context, editionID string) (Edition, error) {
	if !editionPattern.MatchString(editionID) {
		return Edition{}, ErrNotFound
	}
	var edition Edition
	if err := c.record(ctx, "/books/"+editionID, &edition); err != nil {
		return Edition{}, err
	}
	return edition, nil
}

// CoverURL is the large picture of a cover id, empty for none.
func CoverURL(coverID int64) string {
	if coverID <= 0 {
		return ""
	}
	return coversURL + "/b/id/" + strconv.FormatInt(coverID, 10) + "-L.jpg"
}

// AuthorPhotoURL is an author's photo by the author's id; default=false answers 404 rather than a blank picture.
func AuthorPhotoURL(authorID string) string {
	if !authorPattern.MatchString(authorID) {
		return ""
	}
	return coversURL + "/a/olid/" + authorID + "-M.jpg?default=false"
}

// Seed is one entry of a reader's list: a work ("/works/OL1W"), an edition, an author or a subject.
type Seed struct {
	URL   string `json:"url"`
	Title string `json:"title"`
}

// WorkID is the Open Library work id the seed names, empty for anything but a work.
func (s Seed) WorkID() string {
	id, found := strings.CutPrefix(s.URL, "/works/")
	if !found {
		return ""
	}
	return id
}

// ListSeeds reads a public list by its path ("/people/<user>/lists/OL1L"), up to limit entries; ErrNotFound for one that is not there or private.
func (c Client) ListSeeds(ctx context.Context, listPath string, limit int) ([]Seed, error) {
	var answer struct {
		Entries []Seed `json:"entries"`
	}
	if err := c.get(ctx, listPath+"/seeds.json?limit="+strconv.Itoa(limit), &answer); err != nil {
		return nil, err
	}
	return answer.Entries, nil
}

// maxRedirects bounds the merged records followed for one id.
const maxRedirects = 3

// record reads one record by its key ("/works/OL1W"); Open Library answers a merged one with where it went and a deleted
// one with its type alone, both as a 200.
func (c Client) record(ctx context.Context, key string, into any) error {
	kind := key[:strings.LastIndexByte(key, '/')+1]
	for range maxRedirects {
		var raw json.RawMessage
		if err := c.get(ctx, key+".json", &raw); err != nil {
			return err
		}
		var marker struct {
			Type struct {
				Key string `json:"key"`
			} `json:"type"`
			Location string `json:"location"`
		}
		if err := json.Unmarshal(raw, &marker); err != nil {
			return fmt.Errorf("openlibrary: %s: %w", key, err)
		}
		switch {
		case marker.Type.Key == "/type/delete":
			return ErrNotFound
		case marker.Type.Key != "/type/redirect":
			if err := json.Unmarshal(raw, into); err != nil {
				return fmt.Errorf("openlibrary: %s: %w", key, err)
			}
			return nil
		case !strings.HasPrefix(marker.Location, kind):
			return ErrNotFound
		}
		key = kind + url.PathEscape(strings.TrimPrefix(marker.Location, kind))
	}
	return ErrNotFound
}

func (c Client) get(ctx context.Context, path string, into any) error {
	return httpx.ProviderError("openlibrary", c.http.GetJSON(ctx, c.base+path, maxResponseBytes, into), ErrNotFound)
}
