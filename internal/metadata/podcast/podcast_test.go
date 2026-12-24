package podcast_test

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/metadata/podcast"
)

const feedXML = `<?xml version="1.0"?>
<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd"><channel>
  <title>The Lantern Hour</title><description> Stories told by lamplight. </description>
  <itunes:author>Mara Quell</itunes:author><itunes:image href="https://img.example/lantern.jpg"/>
  <item><guid>ep-2</guid><title>The Second Wick</title><pubDate>Tue, 07 Mar 2023 06:00:00 +0000</pubDate><itunes:season>1</itunes:season><itunes:episode>2</itunes:episode></item>
  <item><guid>ep-1</guid><title>The First Wick</title><description>Opening.</description><pubDate>Tue, 28 Feb 2023 06:00:00 GMT</pubDate></item>
  <item><guid>x</guid><title></title></item>
</channel></rss>`

func TestParseFeed_ReadsTheShowAndItsEpisodes(t *testing.T) {
	got, err := podcast.ParseFeed(strings.NewReader(feedXML))
	if err != nil {
		t.Fatal(err)
	}
	want := podcast.Feed{
		Title: "The Lantern Hour", Description: "Stories told by lamplight.", Author: "Mara Quell", Image: "https://img.example/lantern.jpg",
		Episodes: []podcast.Episode{
			{GUID: "ep-2", Title: "The Second Wick", Date: "2023-03-07", Season: 1, Number: 2},
			{GUID: "ep-1", Title: "The First Wick", Description: "Opening.", Date: "2023-02-28"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("feed = %+v, want %+v", got, want)
	}
	if _, err := podcast.ParseFeed(strings.NewReader("<rss><channel></channel></rss>")); err == nil {
		t.Error("a feed without a title was accepted")
	}
}

type fakeDirectory struct{ answer string }

func (f fakeDirectory) GetJSON(_ context.Context, _ string, _ int64, into any) error {
	return decode(f.answer, into)
}

type fakeFeeds struct{ body string }

func (f fakeFeeds) Get(context.Context, string) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(f.body))}, nil
}

func TestClient_SearchesTheDirectoryAndReadsTheFeed(t *testing.T) {
	client := podcast.New(fakeDirectory{`{"results":[{"collectionId":42,"collectionName":"The Lantern Hour","artistName":"Mara Quell","feedUrl":"https://feeds.example/lantern","artworkUrl600":"https://img.example/a.jpg","trackCount":120}]}`}, fakeFeeds{feedXML})
	shows, err := client.Search(t.Context(), "Lantern Hour", 3)
	want := []podcast.Show{{ID: 42, Title: "The Lantern Hour", Author: "Mara Quell", FeedURL: "https://feeds.example/lantern", Artwork: "https://img.example/a.jpg", Episodes: 120}}
	if err != nil || !reflect.DeepEqual(shows, want) {
		t.Fatalf("shows = %+v (%v), want %+v", shows, err, want)
	}
	feed, err := client.ReadFeed(t.Context(), shows[0].FeedURL)
	if err != nil || len(feed.Episodes) != 2 {
		t.Errorf("feed = %+v (%v), want two episodes", feed, err)
	}
}

func TestPlainText_StripsMarkupKeepsParagraphsAndDecodesEntities(t *testing.T) {
	got := podcast.PlainText("<p><em>Weekly tech &amp; gadgets.</em></p>\n<p>Hosted by   Mara<br/>and Quill &#8211; live.</p>")
	want := "Weekly tech & gadgets.\n\nHosted by Mara\nand Quill – live."
	if got != want {
		t.Errorf("PlainText = %q, want %q", got, want)
	}
}

func TestParseFeed_ReadsALatin1FeedAndTheDateSpellingsInUse(t *testing.T) {
	feed := "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><rss><channel><title>Caf\xe9 Lantern</title>" +
		"<item><guid>1</guid><title>One</title><pubDate>Tue, 7 Mar 2023 06:00 GMT</pubDate></item>" +
		"<item><guid>2</guid><title>Two</title><pubDate>08 Mar 2023 06:00:00 GMT</pubDate></item></channel></rss>"
	got, err := podcast.ParseFeed(strings.NewReader(feed))
	want := podcast.Feed{Title: "Café Lantern", Episodes: []podcast.Episode{
		{GUID: "1", Title: "One", Date: "2023-03-07"}, {GUID: "2", Title: "Two", Date: "2023-03-08"},
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("feed = %+v, %v; want %+v", got, err, want)
	}
}
