// Package dnb reads the catalogue of the Deutsche Nationalbibliothek over SRU, keyless; its records are CC0. Covers are
// not read: they are their publishers' and not part of that licence.
package dnb

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

const (
	baseURL          = "https://services.dnb.de/sru/dnb"
	maxResponseBytes = 8 << 20
	// SearchPageSize is the most records one search asks for.
	SearchPageSize = 20
)

// ErrNotFound is a lookup the catalogue holds nothing for.
var ErrNotFound = errors.New("dnb: no such record")

// Getter is the one method of httpx.Client this package needs.
type Getter interface {
	Get(ctx context.Context, address string) (*http.Response, error)
}

// Client asks the catalogue.
type Client struct {
	http Getter
	base string
}

// New builds a client over an httpx client carrying the catalogue's own rate bucket.
func New(client Getter) Client { return Client{http: client, base: baseURL} }

// Record is one published edition.
type Record struct {
	// ID is the catalogue's own identifier (IDN).
	ID                             string
	Title, Subtitle, OriginalTitle string
	Authors, Translators           []string
	Narrators                      []string
	// Language is the catalogue's three letter code ("ger"). Its series field is mostly a publisher's, and not read.
	Language, Publisher  string
	ISBNs                []string
	Year, Pages, Minutes int
	// Spoken is a recording read aloud.
	Spoken bool
}

// URL is the record's page.
func (r Record) URL() string { return "https://d-nb.info/" + r.ID }

// Search answers the editions of a title, of one writer when given; spoken asks for recordings, else for books.
func (c Client) Search(ctx context.Context, title, author string, spoken bool, limit int) ([]Record, error) {
	query := "tit=" + phrase(title)
	if author != "" {
		query += " and per=" + phrase(author)
	}
	if !spoken {
		query += " and mat=books"
	}
	records, err := c.ask(ctx, query, SearchPageSize)
	if err != nil {
		return nil, err
	}
	records = slices.DeleteFunc(records, func(r Record) bool { return r.Spoken != spoken })
	return records[:min(len(records), max(limit, 0))], nil
}

// ByISBN answers the edition of an ISBN.
func (c Client) ByISBN(ctx context.Context, isbn string) (Record, error) {
	return c.one(ctx, "num="+phrase(isbn))
}

// ByID answers the record of the catalogue's identifier.
func (c Client) ByID(ctx context.Context, id string) (Record, error) {
	return c.one(ctx, "idn="+phrase(id))
}

func (c Client) one(ctx context.Context, query string) (Record, error) {
	records, err := c.ask(ctx, query, 1)
	if err != nil {
		return Record{}, err
	}
	if len(records) == 0 {
		return Record{}, ErrNotFound
	}
	return records[0], nil
}

// phrase quotes a term of the query language, which has no escape for a quote.
func phrase(text string) string {
	return `"` + strings.Join(strings.Fields(strings.ReplaceAll(text, `"`, " ")), " ") + `"`
}

type response struct {
	Diagnostics []string `xml:"diagnostics>diagnostic>message"`
	Records     []struct {
		Control []struct {
			Tag   string `xml:"tag,attr"`
			Value string `xml:",chardata"`
		} `xml:"recordData>record>controlfield"`
		Fields []field `xml:"recordData>record>datafield"`
	} `xml:"records>record"`
}

type field struct {
	Tag       string `xml:"tag,attr"`
	Subfields []struct {
		Code  string `xml:"code,attr"`
		Value string `xml:",chardata"`
	} `xml:"subfield"`
}

// first is the field's first subfield of a code, without the marks the catalogue sets around a leading article.
func (f field) first(code string) string {
	for _, sub := range f.Subfields {
		if sub.Code == code {
			return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
				if r >= 0x80 && r <= 0x9f {
					return -1
				}
				return r
			}, sub.Value)), " ")
		}
	}
	return ""
}

func (c Client) ask(ctx context.Context, query string, limit int) ([]Record, error) {
	values := url.Values{"version": {"1.1"}, "operation": {"searchRetrieve"}, "recordSchema": {"MARC21-xml"}, "query": {query}, "maximumRecords": {strconv.Itoa(limit)}}
	answer, err := c.http.Get(ctx, c.base+"?"+values.Encode())
	if err != nil {
		return nil, httpx.ProviderError("dnb", err, ErrNotFound)
	}
	defer func() { _ = answer.Body.Close() }()
	body, err := httpx.ReadLimited(answer.Body, maxResponseBytes)
	if err != nil {
		return nil, fmt.Errorf("dnb: read: %w", err)
	}
	return parse(body)
}

func parse(body []byte) ([]Record, error) {
	var decoded response
	if err := xml.Unmarshal(body, &decoded); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("dnb: decode: %w", err)
	}
	if len(decoded.Diagnostics) > 0 && len(decoded.Records) == 0 {
		return nil, fmt.Errorf("dnb: %s", decoded.Diagnostics[0])
	}
	records := make([]Record, 0, len(decoded.Records))
	for _, raw := range decoded.Records {
		var record Record
		for _, control := range raw.Control {
			if control.Tag == "001" {
				record.ID = strings.TrimSpace(control.Value)
			}
		}
		for _, f := range raw.Fields {
			record.read(f)
		}
		if record.ID != "" && record.Title != "" {
			records = append(records, record)
		}
	}
	return records, nil
}

var (
	yearRe    = regexp.MustCompile(`\b(1[5-9]\d\d|20\d\d)\b`)
	pagesRe   = regexp.MustCompile(`(\d+)\s*(?:Seiten|S\.)`)
	minutesRe = regexp.MustCompile(`(\d+)\s*min`)
)

// read takes one MARC 21 field into the record.
func (r *Record) read(f field) {
	number := func(re *regexp.Regexp, text string) int {
		found := re.FindStringSubmatch(text)
		if found == nil {
			return 0
		}
		n, _ := strconv.Atoi(found[len(found)-1])
		return n
	}
	switch f.Tag {
	case "020":
		if isbn := strings.ReplaceAll(f.first("a"), "-", ""); isbn != "" {
			r.ISBNs = append(r.ISBNs, isbn)
		}
	case "041":
		if r.Language == "" {
			r.Language = f.first("a")
		}
	case "100", "700":
		name := natural(f.first("a"))
		switch role := f.first("4"); {
		case name == "":
		case role == "aut" || role == "" && f.Tag == "100":
			if !slices.Contains(r.Authors, name) {
				r.Authors = append(r.Authors, name)
			}
		case role == "trl":
			r.Translators = append(r.Translators, name)
		case role == "nrt":
			r.Narrators = append(r.Narrators, name)
		}
	case "240":
		r.OriginalTitle = f.first("a")
	case "245":
		r.Title, r.Subtitle = f.first("a"), f.first("b")
	case "264":
		if r.Publisher == "" {
			r.Publisher = f.first("b")
		}
		if r.Year == 0 {
			r.Year = number(yearRe, f.first("c"))
		}
	case "300":
		text := f.first("a")
		r.Pages, r.Minutes = number(pagesRe, text), number(minutesRe, text)
	case "336":
		r.Spoken = r.Spoken || strings.EqualFold(f.first("a"), "gesprochenes Wort")
	}
}

// natural turns the catalogue's "Surname, Given (dates)" round.
func natural(name string) string {
	parts := strings.Split(name, ",")
	if len(parts) < 2 {
		return name
	}
	return strings.TrimSpace(strings.TrimSpace(parts[1]) + " " + strings.TrimSpace(parts[0]))
}
