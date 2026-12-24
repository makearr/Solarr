// Package podcast reads what a show says of itself: Apple's podcast directory (keyless search and lookup) for its feed
// address, and the show's own RSS feed for its description, cover and episode dates. It subscribes to nothing and
// downloads no episode; one search and one feed read serve every episode of a show.
package podcast

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html/charset"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

// ErrNotFound means the directory knows no show under that name.
var ErrNotFound = errors.New("podcast: no such show")

const (
	directoryURL = "https://itunes.apple.com"
	// maxFeedBytes bounds a feed read: a show of thousands of episodes is a few megabytes.
	maxFeedBytes = 32 << 20
	maxJSONBytes = 2 << 20
)

// JSONGetter is the one method of httpx.Client the directory needs.
type JSONGetter interface {
	GetJSON(ctx context.Context, address string, limit int64, into any) error
}

// Fetcher reads a feed; httpx.Client has this shape, so the destination is checked before it is asked.
type Fetcher interface {
	Get(ctx context.Context, address string) (*http.Response, error)
}

// Client asks the directory and reads feeds.
type Client struct {
	directory JSONGetter
	feeds     Fetcher
	base      string
}

// New builds a client; both parts go through httpx.
func New(directory JSONGetter, feeds Fetcher) Client {
	return Client{directory: directory, feeds: feeds, base: directoryURL}
}

// Show is one show as the directory describes it.
type Show struct {
	ID       int64  `json:"collectionId"`
	Title    string `json:"collectionName"`
	Author   string `json:"artistName"`
	FeedURL  string `json:"feedUrl"`
	Artwork  string `json:"artworkUrl600"`
	Genre    string `json:"primaryGenreName"`
	Episodes int    `json:"trackCount"`
}

type directoryAnswer struct {
	Results []Show `json:"results"`
}

// Search finds shows by their title, best first.
func (c Client) Search(ctx context.Context, title string, limit int) ([]Show, error) {
	query := url.Values{"term": {strings.TrimSpace(title)}, "media": {"podcast"}, "entity": {"podcast"}, "limit": {strconv.Itoa(max(1, limit))}}
	var found directoryAnswer
	if err := c.directory.GetJSON(ctx, c.base+"/search?"+query.Encode(), maxJSONBytes, &found); err != nil {
		return nil, httpx.ProviderError("podcast", err, ErrNotFound)
	}
	return found.Results, nil
}

// Lookup reads one show by its directory id.
func (c Client) Lookup(ctx context.Context, id int64) (Show, error) {
	var found directoryAnswer
	if err := c.directory.GetJSON(ctx, c.base+"/lookup?id="+strconv.FormatInt(id, 10)+"&entity=podcast", maxJSONBytes, &found); err != nil {
		return Show{}, httpx.ProviderError("podcast", err, ErrNotFound)
	}
	if len(found.Results) == 0 {
		return Show{}, ErrNotFound
	}
	return found.Results[0], nil
}

// Episode is one entry of a feed, read for what it says and never fetched.
type Episode struct {
	GUID, Title, Description string
	// Date is the day it was published, YYYY-MM-DD, empty when the feed gives none.
	Date           string
	Season, Number int
}

// Feed is a show's own description and its episodes.
type Feed struct {
	Title, Description, Author, Image string
	Episodes                          []Episode
}

// ReadFeed fetches a show's feed and reads it.
func (c Client) ReadFeed(ctx context.Context, feedURL string) (Feed, error) {
	response, err := c.feeds.Get(ctx, feedURL)
	if err != nil {
		return Feed{}, err
	}
	defer func() { _ = response.Body.Close() }()
	return ParseFeed(io.LimitReader(response.Body, maxFeedBytes))
}

type rssDocument struct {
	Channel struct {
		Title       string `xml:"title"`
		Description string `xml:"description"`
		Author      string `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd author"`
		Image       struct {
			Href string `xml:"href,attr"`
		} `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd image"`
		Items []struct {
			GUID        string `xml:"guid"`
			Title       string `xml:"title"`
			Description string `xml:"description"`
			PubDate     string `xml:"pubDate"`
			Season      string `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd season"`
			Number      string `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd episode"`
		} `xml:"item"`
	} `xml:"channel"`
}

// ParseFeed reads an RSS document.
func ParseFeed(reader io.Reader) (Feed, error) {
	var document rssDocument
	decoder := xml.NewDecoder(reader)
	decoder.CharsetReader = charset.NewReaderLabel
	if err := decoder.Decode(&document); err != nil {
		return Feed{}, fmt.Errorf("podcast: read the feed: %w", err)
	}
	feed := Feed{
		Title: strings.TrimSpace(document.Channel.Title), Description: PlainText(document.Channel.Description),
		Author: strings.TrimSpace(document.Channel.Author), Image: strings.TrimSpace(document.Channel.Image.Href),
	}
	if feed.Title == "" {
		return Feed{}, errors.New("podcast: the feed has no title")
	}
	for _, item := range document.Channel.Items {
		episode := Episode{
			GUID: strings.TrimSpace(item.GUID), Title: strings.TrimSpace(item.Title), Description: PlainText(item.Description),
			Date: publishedDay(item.PubDate),
		}
		episode.Season, _ = strconv.Atoi(strings.TrimSpace(item.Season))
		episode.Number, _ = strconv.Atoi(strings.TrimSpace(item.Number))
		if episode.Title != "" {
			feed.Episodes = append(feed.Episodes, episode)
		}
	}
	return feed, nil
}

var (
	blockBreak = regexp.MustCompile(`(?i)</p>|<br\s*/?>|</li>|</div>`)
	anyTag     = regexp.MustCompile(`<[^>]*>`)
	blankRuns  = regexp.MustCompile(`\n{3,}`)
)

// PlainText turns the markup a feed puts in a description into text: paragraphs and breaks stay as line breaks, tags go, entities decode.
func PlainText(markup string) string {
	text := anyTag.ReplaceAllString(blockBreak.ReplaceAllString(markup, "\n"), "")
	lines := strings.Split(html.UnescapeString(text), "\n")
	for index, line := range lines {
		lines[index] = strings.Join(strings.Fields(line), " ")
	}
	return strings.TrimSpace(blankRuns.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
}
