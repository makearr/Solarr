package discogs

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/metadata/catalogue"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// releasePages bounds the pages read of one artist's list; a page is 100 entries.
const releasePages, releasePageSize = 5, 100

// An Entry's ID is a master's number, or a release's negated: Discogs numbers the two apart, and many releases have no master.

func (c Client) get(ctx context.Context, path string, values url.Values, into any) error {
	token := ""
	if c.key != nil {
		token = c.key()
	}
	if token == "" {
		return ErrNoKey
	}
	if values == nil {
		values = url.Values{}
	}
	values.Set("token", token)
	if err := c.http.GetJSON(ctx, baseURL+path+"?"+values.Encode(), maxResponseBytes, into); err != nil {
		return httpx.ProviderError("discogs", err, ErrNotFound)
	}
	return nil
}

// SearchArtists answers the artists a name finds, best first, without the number Discogs tells namesakes apart by.
func (c Client) SearchArtists(ctx context.Context, name string) ([]catalogue.ArtistHit, error) {
	var found struct {
		Results []struct {
			ID    int64  `json:"id"`
			Title string `json:"title"`
		} `json:"results"`
	}
	if err := c.get(ctx, "/database/search", url.Values{"type": {"artist"}, "q": {name}, "per_page": {"10"}}, &found); err != nil {
		return nil, err
	}
	hits := make([]catalogue.ArtistHit, len(found.Results))
	for i, hit := range found.Results {
		hits[i] = catalogue.ArtistHit{ID: hit.ID, Name: plainArtist(hit.Title)}
	}
	return hits, nil
}

// ArtistAlbums answers the artist's own releases, not those they only appear on; a failed page fails the whole list.
func (c Client) ArtistAlbums(ctx context.Context, artistID int64) ([]catalogue.Entry, error) {
	var entries []catalogue.Entry
	for page := 1; page <= releasePages; page++ {
		var found struct {
			Pagination struct {
				Pages int `json:"pages"`
			} `json:"pagination"`
			Releases []struct {
				ID     int64  `json:"id"`
				Type   string `json:"type"`
				Role   string `json:"role"`
				Title  string `json:"title"`
				Format string `json:"format"`
				Year   int    `json:"year"`
			} `json:"releases"`
		}
		values := url.Values{"sort": {"year"}, "per_page": {strconv.Itoa(releasePageSize)}, "page": {strconv.Itoa(page)}}
		if err := c.get(ctx, "/artists/"+strconv.FormatInt(artistID, 10)+"/releases", values, &found); err != nil {
			return nil, err
		}
		for _, one := range found.Releases {
			formats := strings.Split(one.Format, ", ")
			if one.Role != "Main" || unofficial(formats) {
				continue
			}
			entry := catalogue.Entry{ID: one.ID, Title: one.Title, RecordType: recordType(formats)}
			if one.Type != "master" {
				entry.ID = -one.ID
			}
			if one.Year > 0 {
				entry.ReleaseDate = strconv.Itoa(one.Year)
			}
			entries = append(entries, entry)
		}
		if page >= found.Pagination.Pages {
			break
		}
	}
	return entries, nil
}

func unofficial(formats []string) bool {
	for _, format := range formats {
		if strings.HasPrefix(format, "Unofficial") {
			return true
		}
	}
	return false
}

// recordType reads a release's format words, empty when none names a kind.
func recordType(formats []string) string {
	kind := ""
	for _, format := range formats {
		switch format {
		case "Single", "Maxi-Single":
			return "single"
		case "EP", "Mini-Album":
			return "ep"
		case "Comp", "Compilation":
			return "compile"
		case "Album", "LP":
			kind = "album"
		}
	}
	return kind
}

type wireRelease struct {
	Title    string `json:"title"`
	Released string `json:"released"`
	Artists  []struct {
		Name string `json:"name"`
	} `json:"artists"`
	Formats []struct {
		Name         string   `json:"name"`
		Descriptions []string `json:"descriptions"`
	} `json:"formats"`
	Identifiers []struct {
		Type  string `json:"type"`
		Value string `json:"value"`
	} `json:"identifiers"`
	Tracklist []struct {
		Position string `json:"position"`
		Kind     string `json:"type_"`
		Title    string `json:"title"`
		Duration string `json:"duration"`
	} `json:"tracklist"`
}

// Pressing reads a release, or a master's main release, with its track list; a master dates it by its first issue.
func (c Client) Pressing(ctx context.Context, id int64) (catalogue.Pressing, error) {
	release, year := -id, 0
	if id > 0 {
		var master struct {
			MainRelease int64 `json:"main_release"`
			Year        int   `json:"year"`
		}
		if err := c.get(ctx, "/masters/"+strconv.FormatInt(id, 10), nil, &master); err != nil {
			return catalogue.Pressing{}, err
		}
		release, year = master.MainRelease, master.Year
	}
	var page wireRelease
	if err := c.get(ctx, "/releases/"+strconv.FormatInt(release, 10), nil, &page); err != nil {
		return catalogue.Pressing{}, err
	}
	var formats []string
	for _, format := range page.Formats {
		formats = append(append(formats, format.Name), format.Descriptions...)
	}
	pressing := catalogue.Pressing{Entry: catalogue.Entry{ID: id, Title: page.Title, RecordType: recordType(formats), ReleaseDate: date(page.Released)}}
	if year > 0 && !strings.HasPrefix(pressing.ReleaseDate, strconv.Itoa(year)) {
		pressing.ReleaseDate = strconv.Itoa(year)
	}
	if len(page.Artists) > 0 {
		pressing.Artist = plainArtist(page.Artists[0].Name)
	}
	for _, identifier := range page.Identifiers {
		if identifier.Type == "Barcode" {
			pressing.UPC = digits(identifier.Value)
			break
		}
	}
	perDisc := map[int]int{}
	for _, track := range page.Tracklist {
		if track.Kind != "" && track.Kind != "track" {
			continue
		}
		disc := discOf(track.Position)
		perDisc[disc]++
		pressing.Tracks = append(pressing.Tracks, catalogue.Track{Disc: disc, Position: perDisc[disc], Title: track.Title, Seconds: seconds(track.Duration)})
	}
	return pressing, nil
}

// date drops the unknown month and day Discogs writes as zeros.
func date(released string) string {
	for strings.HasSuffix(released, "-00") {
		released = strings.TrimSuffix(released, "-00")
	}
	return released
}

func digits(value string) string {
	return strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, value)
}

// discPosition is a position that names its disc: "2-7", "CD2-7" or "2.7". Sides of a record ("B1") are one disc.
var discPosition = regexp.MustCompile(`^(?:[A-Za-z]{2,}\s?)?([0-9]{1,2})[-.][0-9]+$`)

func discOf(position string) int {
	if parts := discPosition.FindStringSubmatch(position); parts != nil {
		disc, _ := strconv.Atoi(parts[1])
		return max(disc, 1)
	}
	return 1
}

// seconds reads "3:45" or "1:02:03", 0 when unstated.
func seconds(duration string) int64 {
	var total int64
	for _, part := range strings.Split(duration, ":") {
		number, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return 0
		}
		total = total*60 + number
	}
	return total
}
