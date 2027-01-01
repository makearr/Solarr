// Package audible reads audiobooks as Audiobookshelf does: Audible's own catalog to search (api.audible.com, keyless)
// and Audnexus (api.audnex.us), the community service over it, for a book or an author by ASIN: narrators, runtime,
// series and position, publisher, genres, covers. It is the audiobook libraries' lead provider.
package audible

import (
	"cmp"
	"context"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

// ErrNotFound means no book or author goes by that ASIN.
var ErrNotFound = errors.New("audible: not found")

const (
	catalogURL       = "https://api.audible"
	audnexusURL      = "https://api.audnex.us"
	maxResponseBytes = 8 << 20
	// SearchPageSize is the most one search answers.
	SearchPageSize = 20
	// searchGroups are the parts of each product the catalog sends.
	searchGroups = "contributors,product_attrs,product_desc,media,series"
)

// asinPattern is the only ASIN shape that reaches a request.
var asinPattern = regexp.MustCompile(`^[A-Z0-9]{10}$`)

// regionDomains are Audible's stores by region, as Audiobookshelf lists them.
var regionDomains = map[string]string{
	"us": ".com", "ca": ".ca", "uk": ".co.uk", "au": ".com.au", "fr": ".fr", "de": ".de", "jp": ".co.jp", "it": ".it", "in": ".in", "es": ".es",
}

// Getter is the one method of httpx.Client this package needs.
type Getter interface {
	GetJSON(ctx context.Context, address string, limit int64, into any) error
}

// Client asks both services; region picks the Audible store ("us" when it answers nothing).
type Client struct {
	catalog, audnexus Getter
	region            func() string
	catalogBase       string
	audnexusBase      string
}

// New builds a client over each service's own client, as each is its own rate bucket.
func New(catalog, audnexus Getter, region func() string) Client {
	return Client{catalog: catalog, audnexus: audnexus, region: region, catalogBase: catalogURL, audnexusBase: audnexusURL}
}

// IsASIN says value is shaped as an ASIN.
func IsASIN(value string) bool { return asinPattern.MatchString(strings.ToUpper(value)) }

// Person is an author or a narrator; ASIN is empty for most narrators.
type Person struct {
	ASIN string `json:"asin"`
	Name string `json:"name"`
}

// SeriesRef is a series a book belongs to, with its place in it ("1", "2.5").
type SeriesRef struct {
	ASIN     string `json:"asin"`
	Name     string `json:"name"`
	Position string `json:"position"`
}

// Genre is one of Audible's genres or tags.
type Genre struct {
	ASIN string `json:"asin"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// Book is one audiobook as Audnexus describes it; dates are RFC 3339.
type Book struct {
	ASIN             string     `json:"asin"`
	Title            string     `json:"title"`
	Subtitle         string     `json:"subtitle"`
	Authors          []Person   `json:"authors"`
	Narrators        []Person   `json:"narrators"`
	Publisher        string     `json:"publisherName"`
	Summary          string     `json:"summary"`
	Description      string     `json:"description"`
	ReleaseDate      string     `json:"releaseDate"`
	Image            string     `json:"image"`
	Genres           []Genre    `json:"genres"`
	SeriesPrimary    *SeriesRef `json:"seriesPrimary"`
	SeriesSecondary  *SeriesRef `json:"seriesSecondary"`
	Language         string     `json:"language"`
	RuntimeLengthMin int        `json:"runtimeLengthMin"`
	FormatType       string     `json:"formatType"`
	ISBN             string     `json:"isbn"`
	Rating           string     `json:"rating"`
	IsAdult          bool       `json:"isAdult"`
}

// Abridged says the reading is abridged.
func (b Book) Abridged() bool { return strings.EqualFold(b.FormatType, "abridged") }

// Year is the year the reading came out, 0 when unknown.
func (b Book) Year() int {
	if len(b.ReleaseDate) < 4 {
		return 0
	}
	year, _ := strconv.Atoi(b.ReleaseDate[:4])
	return year
}

// Author is one author as Audnexus describes them.
type Author struct {
	ASIN        string `json:"asin"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Image       string `json:"image"`
}

// Product is one book a catalog search found, in the catalog's own words.
type Product struct {
	ASIN        string            `json:"asin"`
	Title       string            `json:"title"`
	Subtitle    string            `json:"subtitle"`
	Authors     []Person          `json:"authors"`
	Narrators   []Person          `json:"narrators"`
	Publisher   string            `json:"publisher_name"`
	ReleaseDate string            `json:"release_date"`
	RuntimeMin  int               `json:"runtime_length_min"`
	Language    string            `json:"language"`
	FormatType  string            `json:"format_type"`
	Summary     string            `json:"merchandising_summary"`
	Images      map[string]string `json:"-"`
	Series      []struct {
		ASIN     string `json:"asin"`
		Title    string `json:"title"`
		Sequence string `json:"sequence"`
	} `json:"series"`
	Rating struct {
		Distribution struct {
			Average float64 `json:"average_rating"`
			Count   int64   `json:"num_ratings"`
		} `json:"overall_distribution"`
	} `json:"rating"`
}

// Year is the year the product came out, 0 when unknown.
func (p Product) Year() int {
	if len(p.ReleaseDate) < 4 {
		return 0
	}
	year, _ := strconv.Atoi(p.ReleaseDate[:4])
	return year
}

// Cover is the product's largest picture.
func (p Product) Cover() string {
	best, size := "", 0
	for key, address := range p.Images {
		if width, err := strconv.Atoi(key); err == nil && width > size && address != "" {
			best, size = address, width
		}
	}
	return best
}

type productJSON struct {
	Product
	ProductImages map[string]string `json:"product_images"`
}

// Search finds audiobooks by title and, when given, author, in Audible's store; an empty answer is not an error.
func (c Client) Search(ctx context.Context, title, author string, limit int) ([]Product, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, nil
	}
	if limit <= 0 || limit > SearchPageSize {
		limit = SearchPageSize
	}
	query := url.Values{"num_results": {strconv.Itoa(limit)}, "products_sort_by": {"Relevance"}, "response_groups": {searchGroups + ",rating"}}
	if IsASIN(title) {
		query.Set("keywords", strings.ToUpper(title))
	} else {
		query.Set("title", title)
		if author != "" {
			query.Set("author", author)
		}
	}
	var found struct {
		Products []productJSON `json:"products"`
	}
	address := c.catalogBase + c.domain() + "/1.0/catalog/products?" + query.Encode()
	if err := get(ctx, c.catalog, address, &found); err != nil {
		return nil, err
	}
	products := productsOf(found.Products)
	// Relevance put book 1 of a series eighth, and the catalog's Title sort sixth (2026-11-02): the exact title leads here instead.
	slices.SortStableFunc(products, func(a, b Product) int {
		return cmp.Compare(exactTitle(b, title), exactTitle(a, title))
	})
	return products, nil
}

// maxAuthorPages bounds a name the store matches loosely: most of its products are then someone else's.
const maxAuthorPages = 40

// AuthorProducts lists the store's audiobooks that name the author exactly, newest first, up to limit: the catalog's
// author filter is a text match, so a namesake's or a co-credited title is kept out by the credit itself.
func (c Client) AuthorProducts(ctx context.Context, name string, limit int) ([]Product, error) {
	name = strings.TrimSpace(name)
	if name == "" || limit <= 0 {
		return nil, nil
	}
	var products []Product
	for page := 0; page < maxAuthorPages && len(products) < limit; page++ {
		query := url.Values{
			"author": {name}, "num_results": {strconv.Itoa(SearchPageSize)}, "page": {strconv.Itoa(page)},
			"products_sort_by": {"-ReleaseDate"}, "response_groups": {searchGroups},
		}
		var found struct {
			Products []productJSON `json:"products"`
		}
		if err := get(ctx, c.catalog, c.catalogBase+c.domain()+"/1.0/catalog/products?"+query.Encode(), &found); err != nil {
			if len(products) > 0 {
				break
			}
			return nil, err
		}
		for _, product := range productsOf(found.Products) {
			if slices.ContainsFunc(product.Authors, func(person Person) bool { return strings.EqualFold(person.Name, name) }) {
				products = append(products, product)
			}
		}
		if len(found.Products) < SearchPageSize {
			break
		}
	}
	return products[:min(len(products), limit)], nil
}

// ChartSort is one of the catalog's own orderings, named as its API spells them.
type ChartSort string

// The orderings the Discover charts read.
const (
	SortBestSellers   ChartSort = "BestSellers"
	SortAverageRating ChartSort = "AvgRating"
	SortNewestFirst   ChartSort = "-ReleaseDate"
)

// Chart reads one page (1-based) of the catalog in one ordering; more says whether the page was full.
func (c Client) Chart(ctx context.Context, sort ChartSort, page int) (products []Product, more bool, err error) {
	query := url.Values{
		"num_results": {strconv.Itoa(SearchPageSize)}, "products_sort_by": {string(sort)}, "page": {strconv.Itoa(max(page, 1) - 1)},
		"response_groups": {searchGroups + ",rating"},
	}
	var found struct {
		Products []productJSON `json:"products"`
	}
	if err := get(ctx, c.catalog, c.catalogBase+c.domain()+"/1.0/catalog/products?"+query.Encode(), &found); err != nil {
		return nil, false, err
	}
	return productsOf(found.Products), len(found.Products) == SearchPageSize, nil
}

func productsOf(found []productJSON) []Product {
	products := make([]Product, len(found))
	for i, product := range found {
		products[i] = product.Product
		products[i].Images = product.ProductImages
	}
	return products
}

// exactTitle is 1 for a product of exactly that title, for sorting.
func exactTitle(product Product, title string) int {
	if strings.EqualFold(product.Title, title) {
		return 1
	}
	return 0
}

// translatorSuffix is how Audible marks a translator among a book's authors: "Ken Liu - translator".
var translatorSuffix = regexp.MustCompile(`(?i)\s*[-\x{2013}]\s*(?:translator|[\p{L} ]*übersetzer[\p{L}]*|traducteur|traductor)\s*$`)

// Credits splits a product's listed authors into its authors and its translators, in credit order.
func (p Product) Credits() (authors, translators []string) {
	for _, person := range p.Authors {
		if translatorSuffix.MatchString(person.Name) {
			translators = append(translators, translatorSuffix.ReplaceAllString(person.Name, ""))
		} else {
			authors = append(authors, person.Name)
		}
	}
	return authors, translators
}

// Book reads one audiobook by ASIN from Audnexus.
func (c Client) Book(ctx context.Context, asin string) (Book, error) {
	asin = strings.ToUpper(strings.TrimSpace(asin))
	if !asinPattern.MatchString(asin) {
		return Book{}, ErrNotFound
	}
	var book Book
	err := get(ctx, c.audnexus, c.audnexusBase+"/books/"+asin+c.regionQuery(), &book)
	if err == nil && book.ASIN != "" {
		return book, nil
	}
	// Audnexus lacks podcast episodes and other-store titles that the stores' own catalogs still list.
	found, catalogErr := c.catalogBook(ctx, asin)
	if catalogErr != nil && err != nil && !errors.Is(err, ErrNotFound) {
		return Book{}, err
	}
	return found, catalogErr
}

// storeOrder is the order the other stores are asked after the configured one.
var storeOrder = []string{"us", "de", "uk", "fr", "ca", "au", "it", "es", "in", "jp"}

// catalogBook reads one product by ASIN from the first store that lists it; a store that failed makes "none has it" that failure.
func (c Client) catalogBook(ctx context.Context, asin string) (Book, error) {
	regions := append([]string{c.regionCode()}, storeOrder...)
	asked := map[string]bool{}
	missing := ErrNotFound
	for _, region := range regions {
		if asked[region] {
			continue
		}
		asked[region] = true
		var found struct {
			Product productJSON `json:"product"`
		}
		address := c.catalogBase + regionDomains[region] + "/1.0/catalog/products/" + asin + "?" + url.Values{"response_groups": {searchGroups}}.Encode()
		err := get(ctx, c.catalog, address, &found)
		if ctx.Err() != nil {
			return Book{}, err
		}
		if err != nil && !errors.Is(err, ErrNotFound) {
			missing = err
		}
		if err != nil || found.Product.Title == "" {
			continue
		}
		found.Product.Images = found.Product.ProductImages
		return found.Product.asBook(), nil
	}
	return Book{}, missing
}

// asBook is the product in Audnexus's shape, for what a catalog lookup by ASIN can fill.
func (p Product) asBook() Book {
	book := Book{
		ASIN: p.ASIN, Title: p.Title, Subtitle: p.Subtitle, Authors: p.Authors, Narrators: p.Narrators, Publisher: p.Publisher,
		Summary: p.Summary, ReleaseDate: p.ReleaseDate, Image: p.Cover(), Language: p.Language, RuntimeLengthMin: p.RuntimeMin, FormatType: p.FormatType,
	}
	if len(p.Series) > 0 {
		book.SeriesPrimary = &SeriesRef{ASIN: p.Series[0].ASIN, Name: p.Series[0].Title, Position: p.Series[0].Sequence}
	}
	return book
}

// Author reads one author by ASIN from Audnexus.
func (c Client) Author(ctx context.Context, asin string) (Author, error) {
	asin = strings.ToUpper(strings.TrimSpace(asin))
	if !asinPattern.MatchString(asin) {
		return Author{}, ErrNotFound
	}
	var author Author
	if err := get(ctx, c.audnexus, c.audnexusBase+"/authors/"+asin+c.regionQuery(), &author); err != nil {
		return Author{}, err
	}
	if author.ASIN == "" {
		return Author{}, ErrNotFound
	}
	return author, nil
}

func (c Client) regionCode() string {
	if c.region != nil {
		if region := strings.ToLower(c.region()); regionDomains[region] != "" {
			return region
		}
	}
	return "us"
}

func (c Client) domain() string { return regionDomains[c.regionCode()] }

func (c Client) regionQuery() string { return "?" + url.Values{"region": {c.regionCode()}}.Encode() }

func get(ctx context.Context, client Getter, address string, into any) error {
	return httpx.ProviderError("audible", client.GetJSON(ctx, address, maxResponseBytes, into), ErrNotFound)
}
