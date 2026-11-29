package book_test

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media/book"
	"github.com/makearr/Solarr/internal/metadata/podcast"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

func TestEpisodeOf_ReadsTheTagsAndFallsBackOnTheFolderAndTheFileName(t *testing.T) {
	got := book.EpisodeOf("The Lantern Hour/2023-03-07 The Second Wick.mp3", mediatool.Tags{
		"album": "The Lantern Hour", "title": "The Second Wick", "artist": "Mara Quell", "date": "2023-03-07T06:00:00Z", "track": "2/120", "comment": "Told by lamplight.",
	})
	want := book.EpisodeInfo{Show: "The Lantern Hour", Title: "The Second Wick", Author: "Mara Quell", Description: "Told by lamplight.", Date: "2023-03-07", Number: 2, File: "2023-03-07 The Second Wick"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tagged = %+v, want %+v", got, want)
	}
	bare := book.EpisodeOf("The Lantern Hour/The First Wick.mp3", nil)
	if bare.Show != "The Lantern Hour" || bare.Title != "The First Wick" || bare.Date != "" {
		t.Errorf("untagged = %+v, want the folder as the show and the file as the episode", bare)
	}
	if year := book.EpisodeOf("S/E.mp3", mediatool.Tags{"year": "2021"}); year.Date != "2021" {
		t.Errorf("a year tag gave %q, want 2021", year.Date)
	}
}

type countingShows struct {
	searches, feeds int
}

func (c *countingShows) Search(_ context.Context, title string, _ int) ([]podcast.Show, error) {
	c.searches++
	return []podcast.Show{{ID: 1, Title: title, Author: "Mara Quell", FeedURL: "https://feeds.example/lantern", Artwork: "https://img.example/a.jpg"}}, nil
}

func (c *countingShows) ReadFeed(context.Context, string) (podcast.Feed, error) {
	c.feeds++
	return podcast.Feed{Title: "The Lantern Hour", Episodes: []podcast.Episode{
		{GUID: "ep-2", Title: "The Second Wick", Description: "From the feed.", Date: "2023-03-07", Number: 2},
	}}, nil
}

// A show of thousands of episodes costs one directory search and one feed read, not one per episode.
func TestShowCache_AsksOncePerShowHoweverManyEpisodes(t *testing.T) {
	source := &countingShows{}
	cache := &book.ShowCache{Source: source}
	for episode := range 4900 {
		book.EpisodeBook(book.EpisodeInfo{Show: "The Lantern Hour", Title: fmt.Sprintf("Episode %d", episode)}, cache.For(t.Context(), "The Lantern Hour"))
	}
	if source.searches != 1 || source.feeds != 1 {
		t.Errorf("searches %d, feed reads %d; want one of each for 4900 episodes", source.searches, source.feeds)
	}
	if (&book.ShowCache{}).For(t.Context(), "Any") != nil {
		t.Error("a cache without a source claimed to know a show")
	}
}

func TestEpisodeBook_TheFeedFillsWhatTheTagsLackAndTheShowIsTheSeries(t *testing.T) {
	cache := &book.ShowCache{Source: &countingShows{}}
	got := book.EpisodeBook(book.EpisodeInfo{Show: "The Lantern Hour", Title: "The Second Wick", TitleUnique: true}, cache.For(t.Context(), "The Lantern Hour"))
	if got.Overview != "From the feed." || got.Published != "2023-03-07" || got.Year != 2023 || got.Series == nil || got.Series.Name != "The Lantern Hour" || got.Series.Position != "2" {
		t.Errorf("episode = %+v, want the feed's description and date, the show as series, number 2", got)
	}
	if got.IDs.Podcast != "the lantern hour|ep-2" {
		t.Errorf("id = %q, want the show and the feed's guid", got.IDs.Podcast)
	}
	if len(got.Credits) != 1 || got.Credits[0].Name != "Mara Quell" || len(got.Images) != 1 {
		t.Errorf("credits %+v images %+v, want the show's author and its cover", got.Credits, got.Images)
	}
	plain := book.EpisodeBook(book.EpisodeInfo{Show: "Odd Show", Title: "One", Date: "2020-01-02"}, nil)
	if plain.IDs.Podcast != "odd show|day:2020-01-02|one" || !reflect.DeepEqual(plain.Sources, []string{"podcast-tags"}) {
		t.Errorf("without a feed: id %q sources %v, want the title and date as the key and tags as the only source", plain.IDs.Podcast, plain.Sources)
	}
	write := book.ToWrite(book.Audiobook, plain, time.Unix(1700000000, 0))
	if len(write.IDs) != 1 || write.IDs[0].Provider != "podcast:audiobook" || write.Franchise == nil || write.Franchise.Name != "Odd Show" {
		t.Errorf("stored as ids %+v franchise %+v, want the podcast id and the show as the series", write.IDs, write.Franchise)
	}
}

// A show the directory did not know is asked again after a day, so a feed found later reaches the episodes already scanned.
func TestShowCache_AShowTheDirectoryDidNotKnowIsAskedAgainAfterADay(t *testing.T) {
	source := &lateShow{}
	now := time.Unix(1_700_000_000, 0)
	cache := &book.ShowCache{Source: source, Now: func() time.Time { return now }}
	if cache.For(t.Context(), "The Lantern Hour") == nil || source.searches != 1 {
		t.Fatalf("first ask: %d searches", source.searches)
	}
	cache.For(t.Context(), "The Lantern Hour")
	if source.searches != 1 {
		t.Errorf("asked again at once: %d searches", source.searches)
	}
	now = now.Add(25 * time.Hour)
	source.known = true
	known := cache.For(t.Context(), "The Lantern Hour")
	episode := book.EpisodeBook(book.EpisodeInfo{Show: "The Lantern Hour", Title: "The Second Wick"}, known)
	if source.searches != 2 || episode.Show == nil || episode.Show.Description != "Stories told by lamplight." || episode.Show.DirectoryID != "42" ||
		episode.Show.FeedURL != "https://feeds.example/lantern" || episode.Show.Cover != "https://img.example/lantern.jpg" || episode.Show.Author != "Mara Quell" {
		t.Errorf("after a day: %d searches, show %+v; want the show found with its description, ids, cover and author", source.searches, episode.Show)
	}
	again := cache.For(t.Context(), "The Lantern Hour")
	if again != known || source.searches != 2 {
		t.Errorf("a found show was asked again: %d searches", source.searches)
	}
	write := book.ToWrite(book.Audiobook, episode, now)
	if write.Franchise == nil || write.Franchise.Description != "Stories told by lamplight." || write.Franchise.PosterURL != "https://img.example/lantern.jpg" ||
		!reflect.DeepEqual(write.Franchise.ExtraIDs, []library.ExternalIDWrite{{Provider: "podcast:show", ExternalID: "42"}, {Provider: "podcast:feed", ExternalID: "https://feeds.example/lantern"}}) {
		t.Errorf("series write = %+v, want the show's facts and both ids", write.Franchise)
	}
}

type lateShow struct {
	known    bool
	searches int
}

func (l *lateShow) Search(_ context.Context, title string, _ int) ([]podcast.Show, error) {
	l.searches++
	if !l.known {
		return nil, nil
	}
	return []podcast.Show{{ID: 42, Title: title, Author: "A. Host", FeedURL: "https://feeds.example/lantern", Artwork: "https://img.example/a.jpg"}}, nil
}

func (l *lateShow) ReadFeed(context.Context, string) (podcast.Feed, error) {
	return podcast.Feed{Title: "The Lantern Hour", Description: "Stories told by lamplight.", Author: "Mara Quell", Image: "https://img.example/lantern.jpg"}, nil
}

func TestShowsByFolder_TheFolderIsOneShowAndAMinorityTagIsOutvoted(t *testing.T) {
	tagged := map[string]string{"Weekly Tech/a.mp3": "Weekly Tech", "Weekly Tech/b.mp3": "Weekly Tech", "Weekly Tech/c.mp3": "Weekly Tech (Audio)",
		"Pair/a.mp3": "Pair Show", "Pair/b.mp3": "Pair"}
	got := book.ShowsByFolder(tagged)
	want := map[string]string{"Weekly Tech": "Weekly Tech", "Pair": "Pair"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ShowsByFolder = %v, want %v", got, want)
	}
}
