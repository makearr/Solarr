package book_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media/book"
	"github.com/makearr/Solarr/internal/metadata/podcast"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

func TestEpisodeOf_ReadsTheTagsAndFallsBackOnTheFolderAndTheFileName(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	got := book.EpisodeOf("The Lantern Hour/2023-03-07 The Second Wick.mp3", mediatool.Tags{
		"album": "The Lantern Hour", "title": "The Second Wick", "artist": "Mara Quell", "date": "2023-03-07T06:00:00Z", "track": "2/120", "comment": "Told by lamplight.",
	}, now)
	want := book.EpisodeInfo{Show: "The Lantern Hour", Title: "The Second Wick", Author: "Mara Quell", Description: "Told by lamplight.", Date: "2023-03-07", Number: 2, File: "2023-03-07 The Second Wick"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tagged = %+v, want %+v", got, want)
	}
	bare := book.EpisodeOf("The Lantern Hour/The First Wick.mp3", nil, now)
	if bare.Show != "The Lantern Hour" || bare.Title != "The First Wick" || bare.Date != "" {
		t.Errorf("untagged = %+v, want the folder as the show and the file as the episode", bare)
	}
	for name, want := range map[string]string{
		"Daily Lantern/Daily Lantern - 2024.03.07 - Wick.mp3": "2024-03-07",
		"Daily Lantern/Daily Lantern 2024-03-07.mp3":          "2024-03-07",
		"Daily Lantern/Daily Lantern - Wick.mp3":              "",
	} {
		if got := book.EpisodeOf(name, nil, now).Date; got != want {
			t.Errorf("date of %q = %q, want %q", name, got, want)
		}
	}
	if year := book.EpisodeOf("S/E.mp3", mediatool.Tags{"year": "2021"}, now); year.Date != "2021" {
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
		book.EpisodeOfFile(book.EpisodeInfo{Show: "The Lantern Hour", Title: fmt.Sprintf("Episode %d", episode)}, cache.For(t.Context(), "The Lantern Hour"))
	}
	if source.searches != 1 || source.feeds != 1 {
		t.Errorf("searches %d, feed reads %d; want one of each for 4900 episodes", source.searches, source.feeds)
	}
	if (&book.ShowCache{}).For(t.Context(), "Any") != nil {
		t.Error("a cache without a source claimed to know a show")
	}
}

func TestEpisodeOfFile_TheFeedFillsWhatTheTagsLackAndTheSeasonOrTheYearIsTheGroup(t *testing.T) {
	cache := &book.ShowCache{Source: &countingShows{}}
	known := cache.For(t.Context(), "The Lantern Hour")
	fed := book.EpisodeOfFile(book.EpisodeInfo{Show: "The Lantern Hour", Title: "The Second Wick", TitleUnique: true}, known)
	if fed.Group != "y2023" || fed.Date != "2023-03-07" || fed.Description != "From the feed." || fed.GUID != "ep-2" || !strings.HasPrefix(fed.Ref, "y2023:e0002.") {
		t.Errorf("fed episode = %+v, want the feed's day, text, guid and number 2 in the year 2023", fed)
	}
	seasoned := book.EpisodeOfFile(book.EpisodeInfo{Show: "Odd Show", Title: "One", Date: "2020-01-02", Season: 3, Seconds: 90.5}, nil)
	if seasoned.Group != "s03" || !strings.HasPrefix(seasoned.Ref, "s03:e0000.") || seasoned.RuntimeMs != 90500 || seasoned.SortKey[:15] != "s03|2020-01-02|" {
		t.Errorf("seasoned episode = %+v, want season 3, no number, 90.5 s", seasoned)
	}
	undated := book.EpisodeOfFile(book.EpisodeInfo{Show: "Odd Show", Title: "Two", File: "two"}, nil)
	if undated.Group != "y0000" {
		t.Errorf("undated group = %q, want y0000", undated.Group)
	}
	again := book.EpisodeOfFile(book.EpisodeInfo{Show: "Odd Show", Title: "One", Date: "2020-01-02", Season: 3}, nil)
	if again.Ref != seasoned.Ref {
		t.Errorf("one episode got two refs: %q and %q", seasoned.Ref, again.Ref)
	}
}

func TestShowBook_IsTheWorkWithItsEpisodesAsPartsAndTheShowsFactsAsIds(t *testing.T) {
	cache := &book.ShowCache{Source: &countingShows{}}
	episode := book.EpisodeOfFile(book.EpisodeInfo{Show: "The Lantern Hour", Title: "The Second Wick"}, nil)
	got := book.ShowBook("The Lantern Hour", "", cache.For(t.Context(), "The Lantern Hour"), []book.Episode{episode})
	if got.Title != "The Lantern Hour" || got.IDs.Podcast != "the lantern hour" || !got.IsShow || len(got.Episodes) != 1 {
		t.Errorf("show = %+v, want the show's title, key and one episode", got)
	}
	if len(got.Credits) != 1 || got.Credits[0].Name != "Mara Quell" || len(got.Images) != 1 {
		t.Errorf("credits %+v images %+v, want the show's author and its cover", got.Credits, got.Images)
	}
	write := book.ToWrite(book.Audiobook, got, time.Unix(1700000000, 0))
	if write.Work.Subtype != book.ShowSubtype || write.Franchise != nil || len(write.Parts) != 1 || write.Parts[0].MediaRef != episode.Ref || write.Parts[0].MonitoredIfNew {
		t.Errorf("stored as %+v with franchise %+v and parts %+v, want a show subtype, no series and one unwanted part", write.Work, write.Franchise, write.Parts)
	}
	wantIDs := []library.ExternalIDWrite{{Provider: "podcast:audiobook", ExternalID: "the lantern hour"}, {Provider: "podcast:show", ExternalID: "1"}, {Provider: "podcast:feed", ExternalID: "https://feeds.example/lantern"}}
	if !reflect.DeepEqual(write.IDs, wantIDs) {
		t.Errorf("ids = %+v, want %+v", write.IDs, wantIDs)
	}
}

// A show the directory did not know is asked again after a day, so a feed found later reaches the shows already scanned.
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
	shown := book.ShowBook("The Lantern Hour", "", known, nil)
	if source.searches != 2 || shown.Show == nil || shown.Overview != "Stories told by lamplight." || shown.Show.DirectoryID != "42" ||
		shown.Show.FeedURL != "https://feeds.example/lantern" || shown.Images[0].URL != "https://img.example/lantern.jpg" || shown.Credits[0].Name != "Mara Quell" {
		t.Errorf("after a day: %d searches, show %+v; want the show found with its description, ids, cover and author", source.searches, shown)
	}
	again := cache.For(t.Context(), "The Lantern Hour")
	if again != known || source.searches != 2 {
		t.Errorf("a found show was asked again: %d searches", source.searches)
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

// The shapes real podcast files carry: one tag in an RFC 1123 text must not hide a day another tag states.
func TestEpisodeOf_ReadsTheDayFromWhicheverDateTagStatesIt(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for name, tags := range map[string]mediatool.Tags{
		"rfc 1123 with a zone name":    {"date": "Sun, 03 Aug 2025 17:25:59 PDT", "year": "2025"},
		"rfc beside a plain day":       {"releasedate": "Sun, 03 Aug 2025 17:25:59 PDT", "TRDA": "2025-08-03", "year": "2025"},
		"rfc alone":                    {"releasedate": "Sun, 03 Aug 2025 17:25:59 PDT"},
		"an id3 timestamp":             {"TDAT": "2025-08-03T09:00:00.000Z", "year": "2025"},
		"slashes":                      {"date": "2025/08/03"},
		"the tag the year is the last": {"year": "2025", "TDRL": "2025-08-03"},
	} {
		if got := book.EpisodeOf("Show/e.mp3", tags, now).Date; got != "2025-08-03" {
			t.Errorf("%s: date = %q, want 2025-08-03", name, got)
		}
	}
	if got := book.EpisodeOf("Show/e.mp3", mediatool.Tags{"year": "2025"}, now).Date; got != "2025" {
		t.Errorf("a year alone gave %q", got)
	}
}

// A date that cannot exist is no date: the next tag, then the file name, decide instead.
func TestEpisodeOf_AnImpossibleDateTagFallsThrough(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for name, tags := range map[string]mediatool.Tags{
		"iso month and day 99":    {"date": "2025-99-99", "TRDA": "2025-08-03"},
		"iso with letters":        {"date": "2025-ab-cd", "TRDA": "2025-08-03"},
		"slash zero":              {"date": "2025/00/00", "TRDA": "2025-08-03"},
		"rfc 31 Feb":              {"date": "31 Feb 2025", "TRDA": "2025-08-03"},
		"rfc day 00":              {"date": "0 Jan 2025", "TRDA": "2025-08-03"},
		"iso 29 Feb, not a leap":  {"date": "2025-02-29", "TRDA": "2025-08-03"},
		"month 13 in a timestamp": {"date": "2025-13-01T00:00:00Z", "TRDA": "2025-08-03"},
	} {
		if got := book.EpisodeOf("Show/e.mp3", tags, now).Date; got != "2025-08-03" {
			t.Errorf("%s: date = %q, want the later tag's 2025-08-03", name, got)
		}
	}
	if got := book.EpisodeOf("Show/e.mp3", mediatool.Tags{"date": "2024-02-29"}, now).Date; got != "2024-02-29" {
		t.Errorf("a leap day gave %q", got)
	}
	if got := book.EpisodeOf("Show/2025-08-03 Title.mp3", mediatool.Tags{"date": "2025-99-99"}, now).Date; got != "2025-08-03" {
		t.Errorf("an impossible tag with a dated file name gave %q, want the file name's day", got)
	}
}
