package book

import (
	"context"
	"path"
	"strconv"
	"strings"
	"sync"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/parsebook"
	"github.com/makearr/Solarr/internal/metadata/podcast"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// ShowSource is the podcast directory and feed reader a library of shows asks, once per show.
type ShowSource interface {
	Search(ctx context.Context, title string, limit int) ([]podcast.Show, error)
	ReadFeed(ctx context.Context, feedURL string) (podcast.Feed, error)
}

// EpisodeInfo is what a podcast file says of itself: the show, the episode and what the tags add.
type EpisodeInfo struct {
	Show, Title, Author, Description string
	// Date is YYYY-MM-DD or YYYY, empty when the file gives none.
	Date   string
	Number int
}

// EpisodeOf reads an episode from its tags, falling back on <show>/<episode> in its path: the show is the album tag, else
// its folder, the episode the title tag, else its file name.
func EpisodeOf(relPath string, tags mediatool.Tags) EpisodeInfo {
	info := EpisodeInfo{
		Show:        strings.TrimSpace(tags.First("album", "podcast", "show")),
		Title:       strings.TrimSpace(tags.First("title")),
		Author:      strings.TrimSpace(tags.First("albumartist", "artist", "author")),
		Description: strings.TrimSpace(tags.First("description", "comment", "synopsis")),
		Date:        dayOf(tags.First("date", "originaldate", "year", "releasedate")),
	}
	info.Number, _ = strconv.Atoi(strings.TrimSpace(strings.SplitN(tags.First("track", "episode"), "/", 2)[0]))
	if info.Show == "" {
		info.Show = path.Base(path.Dir(relPath))
	}
	if info.Title == "" {
		info.Title = strings.TrimSuffix(path.Base(relPath), path.Ext(relPath))
	}
	return info
}

// dayOf keeps the date's year, month and day when the tag has them, else the year alone.
func dayOf(text string) string {
	text = strings.TrimSpace(text)
	if len(text) >= 10 && text[4] == '-' && text[7] == '-' {
		return text[:10]
	}
	if len(text) >= 4 {
		if _, err := strconv.Atoi(text[:4]); err == nil {
			return text[:4]
		}
	}
	return ""
}

// showKnowledge is what the directory and the feed said of one show, or that they said nothing.
type showKnowledge struct {
	show     *podcast.Show
	feed     *podcast.Feed
	episodes map[string]podcast.Episode
}

// maxKnownShows bounds what a long scan remembers of shows.
const maxKnownShows = 500

// ShowCache remembers each show's lookup so that a show of thousands of episodes costs one search and one feed read.
type ShowCache struct {
	Source ShowSource
	mu     sync.Mutex
	known  map[string]*showKnowledge
}

// For answers what is known of a show, asking the directory and the feed once; nil for a cache without a source.
func (c *ShowCache) For(ctx context.Context, title string) *showKnowledge {
	if c == nil || c.Source == nil {
		return nil
	}
	key := PersonKey(title)
	c.mu.Lock()
	defer c.mu.Unlock()
	if known, found := c.known[key]; found {
		return known
	}
	if c.known == nil || len(c.known) >= maxKnownShows {
		c.known = map[string]*showKnowledge{}
	}
	known := &showKnowledge{}
	c.known[key] = known
	shows, err := c.Source.Search(ctx, title, 5)
	if err != nil {
		return known
	}
	for index, one := range shows {
		if PersonKey(one.Title) == key {
			known.show = &shows[index]
			break
		}
	}
	if known.show == nil || known.show.FeedURL == "" {
		return known
	}
	feed, err := c.Source.ReadFeed(ctx, known.show.FeedURL)
	if err != nil {
		return known
	}
	known.feed = &feed
	known.episodes = map[string]podcast.Episode{}
	for _, episode := range feed.Episodes {
		known.episodes[parsebook.CleanTitle(episode.Title)] = episode
	}
	return known
}

// EpisodeBook is the book an episode is stored as: the show is its series, the feed's words fill what the tags lack.
func EpisodeBook(info EpisodeInfo, known *showKnowledge) Book {
	showKey := PersonKey(info.Show)
	episodeKey := parsebook.CleanTitle(info.Title) + "|" + info.Date
	book := Book{
		Title: info.Title, Overview: info.Description, Published: info.Date, Sources: []string{"podcast-tags"},
		Series: &Series{Key: showKey, Name: info.Show},
	}
	if info.Number > 0 {
		book.Series.Position = strconv.Itoa(info.Number)
	}
	if info.Author != "" {
		book.Credits = []Credit{{Name: info.Author, Role: RoleAuthor}}
	}
	if known != nil {
		if known.show != nil {
			book.Sources = append(book.Sources, "podcast-directory")
			if book.Credits == nil && known.show.Author != "" {
				book.Credits = []Credit{{Name: known.show.Author, Role: RoleAuthor}}
			}
			if known.show.Artwork != "" {
				book.Images = []Image{{Kind: "poster", URL: known.show.Artwork}}
			}
		}
		if episode, found := known.episodes[parsebook.CleanTitle(info.Title)]; found {
			book.Sources = append(book.Sources, "podcast-feed")
			if episode.GUID != "" {
				episodeKey = episode.GUID
			}
			if book.Overview == "" {
				book.Overview = episode.Description
			}
			if book.Published == "" || len(book.Published) < 10 {
				book.Published = episode.Date
			}
			if book.Series.Position == "" && episode.Number > 0 {
				book.Series.Position = strconv.Itoa(episode.Number)
			}
		}
	}
	if len(book.Published) >= 4 {
		book.Year, _ = strconv.Atoi(book.Published[:4])
	}
	book.IDs.Podcast = showKey + "|" + episodeKey
	return book
}

// ResolveEpisode is the work an episode file is: the one the library holds under its id, else it is added unmonitored
// and without a search, since nothing is downloaded for a show. 0 when it cannot be stored.
func (r Resolver) ResolveEpisode(ctx context.Context, categoryID int64, info EpisodeInfo) int64 {
	if strings.TrimSpace(info.Title) == "" || strings.TrimSpace(info.Show) == "" {
		return 0
	}
	book := EpisodeBook(info, r.Service.Shows.For(ctx, info.Show))
	if id, held := r.Service.WorkByIDs(ctx, book.IDs); held {
		return id
	}
	if r.Service.IsExcluded(ctx, book.IDs) {
		return Excluded
	}
	profile := r.DefaultProfileID
	if category, ok := r.Categories.Category(categoryID); ok {
		profile = r.Categories.ProfileFor(category, profile)
	}
	added, err := r.Service.AddStored(ctx, AddRequest{CategoryID: categoryID, ProfileID: profile, Monitor: MonitorNone}, book)
	if err != nil {
		r.warn("episode could not be added", book.IDs.Podcast, err)
		return 0
	}
	return added.WorkID
}

// isEpisodeLibrary says the category holds the episodes of shows.
func isEpisodeLibrary(category settings.Category) bool {
	for _, kind := range episodeKinds {
		if category.Kind == kind {
			return true
		}
	}
	return false
}
