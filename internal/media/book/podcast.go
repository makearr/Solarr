package book

import (
	"context"
	"errors"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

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
	// GUID is the feed guid or id the file carries (a tag, or an id in parentheses in its name); File is its name without extension.
	GUID, File string
	// TitleUnique says no other file of the folder has this title, so a feed item may be matched by it.
	TitleUnique bool
	// Seconds is the running time, which tells a duplicate download from another episode of the same title.
	Seconds float64
	// Variant keeps two files of one key apart when their running times differ; the scan sets it.
	Variant string
}

// EpisodeOf reads an episode from its tags, falling back on <show>/<episode> in its path: the show is the album tag, else
// its folder, the episode the title tag, else its file name.
func EpisodeOf(relPath string, tags mediatool.Tags) EpisodeInfo {
	info := EpisodeInfo{
		Show:        strings.TrimSpace(tags.First("album", "podcast", "show")),
		Title:       strings.TrimSpace(tags.First("title")),
		Author:      strings.TrimSpace(tags.First("albumartist", "artist", "author")),
		Description: podcast.PlainText(tags.First("description", "comment", "synopsis")),
		Date:        dayOf(tags.First("date", "originaldate", "year", "releasedate")),
	}
	info.File = strings.TrimSuffix(path.Base(relPath), path.Ext(relPath))
	info.GUID = strings.TrimSpace(tags.First("guid", "episodeguid", "podcastguid"))
	if info.GUID == "" {
		if match := idInParentheses.FindStringSubmatch(info.File); match != nil {
			info.GUID = match[1]
		}
	}
	if len(info.Date) < 10 {
		if day := dateInName(info.File); day != "" {
			info.Date = day
		}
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

var (
	idInParentheses = regexp.MustCompile(`\(([0-9A-Za-z_-]*[0-9][0-9A-Za-z_-]{7,})\)`)
	dayInName       = regexp.MustCompile(`(?:^|[^0-9])((?:19|20)[0-9]{2})[-._]?([01][0-9])[-._]?([0-3][0-9])(?:[^0-9]|$)`)
)

// dateInName reads a day from a file name (2024-03-07, 2024.03.07 or 20240307), empty when it has none.
func dateInName(name string) string {
	match := dayInName.FindStringSubmatch(name)
	if match == nil {
		return ""
	}
	month, _ := strconv.Atoi(match[2])
	day, _ := strconv.Atoi(match[3])
	if month < 1 || month > 12 || day < 1 || day > 31 {
		return ""
	}
	return match[1] + "-" + match[2] + "-" + match[3]
}

// ShowsByFolder names each folder's show once: the folder is the show, so the album tag every file shares names it, and
// a minority of files carrying another tag is outvoted; a tie goes to the tag that spells the folder, else the smaller.
func ShowsByFolder(tagged map[string]string) map[string]string {
	votes := map[string]map[string]int{}
	for relPath, tag := range tagged {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		folder := path.Dir(relPath)
		if votes[folder] == nil {
			votes[folder] = map[string]int{}
		}
		votes[folder][tag]++
	}
	shows := make(map[string]string, len(votes))
	for folder, counts := range votes {
		best, bestCount := "", 0
		for tag, count := range counts {
			switch {
			case count > bestCount:
				best, bestCount = tag, count
			case count == bestCount && (strings.EqualFold(tag, path.Base(folder)) || (!strings.EqualFold(best, path.Base(folder)) && tag < best)):
				best = tag
			}
		}
		shows[folder] = best
	}
	return shows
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
	// asked is when the directory was asked; a show it did not know is asked again after retryAfter.
	asked    time.Time
	show     *podcast.Show
	feed     *podcast.Feed
	episodes map[string]podcast.Episode
	// byGUID and byDate find an episode by what is stable in it; titles counts how often each title occurs in the feed.
	byGUID map[string]podcast.Episode
	byDate map[string][]podcast.Episode
	titles map[string]int
}

// facts are the show's own words: the feed's description, author and cover where it has them, else the directory's.
func (k *showKnowledge) facts() *ShowFacts {
	if k.show == nil && k.feed == nil {
		return nil
	}
	facts := &ShowFacts{}
	if k.show != nil {
		facts.Author, facts.Cover, facts.FeedURL = k.show.Author, k.show.Artwork, k.show.FeedURL
		if k.show.ID > 0 {
			facts.DirectoryID = strconv.FormatInt(k.show.ID, 10)
		}
	}
	if k.feed != nil {
		facts.Description = k.feed.Description
		if k.feed.Author != "" {
			facts.Author = k.feed.Author
		}
		if k.feed.Image != "" {
			facts.Cover = k.feed.Image
		}
	}
	return facts
}

// maxKnownShows bounds what a long scan remembers of shows; a show the directory did not know is asked again after retryAfter.
const (
	maxKnownShows = 500
	retryAfter    = 24 * time.Hour
)

// ShowCache remembers each show's lookup so that a show of thousands of episodes costs one search and one feed read.
type ShowCache struct {
	Source ShowSource
	// Now is the clock; nil never expires an answer.
	Now   func() time.Time
	mu    sync.Mutex
	known map[string]*showKnowledge
}

// For answers what is known of a show, asking the directory and the feed once; nil for a cache without a source.
func (c *ShowCache) For(ctx context.Context, title string) *showKnowledge {
	if c == nil || c.Source == nil {
		return nil
	}
	key := PersonKey(title)
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Time{}
	if c.Now != nil {
		now = c.Now()
	}
	if known, found := c.known[key]; found && (known.show != nil || c.Now == nil || now.Sub(known.asked) < retryAfter) {
		return known
	}
	if c.known == nil || len(c.known) >= maxKnownShows {
		c.known = map[string]*showKnowledge{}
	}
	known := &showKnowledge{asked: now}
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
	known.byGUID = map[string]podcast.Episode{}
	known.byDate = map[string][]podcast.Episode{}
	known.titles = map[string]int{}
	for _, episode := range feed.Episodes {
		title := parsebook.CleanTitle(episode.Title)
		known.episodes[title] = episode
		known.titles[title]++
		if episode.GUID != "" {
			known.byGUID[strings.ToLower(episode.GUID)] = episode
		}
		if len(episode.Date) >= 10 {
			known.byDate[episode.Date[:10]] = append(known.byDate[episode.Date[:10]], episode)
		}
	}
	return known
}

// EpisodeBook is the book an episode is stored as: the show is its series, the feed's words fill what the tags lack.
func EpisodeBook(info EpisodeInfo, known *showKnowledge) Book {
	showKey := PersonKey(info.Show)
	var matched podcast.Episode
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
		if episode, found := known.episodeOf(info); found {
			book.Sources = append(book.Sources, "podcast-feed")
			matched = episode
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
	if known != nil {
		book.Show = known.facts()
	}
	if len(book.Published) >= 4 {
		book.Year, _ = strconv.Atoi(book.Published[:4])
	}
	book.IDs.Podcast = showKey + "|" + episodeKey(info, matched)
	return book
}

// episodeOf finds the feed item a file is: by guid, else by its title when that title is unique in the feed and among
// the folder's files, else by its full date when the feed has one episode that day.
func (k *showKnowledge) episodeOf(info EpisodeInfo) (podcast.Episode, bool) {
	if k == nil {
		return podcast.Episode{}, false
	}
	if info.GUID != "" {
		if episode, found := k.byGUID[strings.ToLower(info.GUID)]; found {
			return episode, true
		}
	}
	title := parsebook.CleanTitle(info.Title)
	if episode, found := k.episodes[title]; found && info.TitleUnique && k.titles[title] == 1 {
		return episode, true
	}
	if len(info.Date) >= 10 {
		if same := k.byDate[info.Date[:10]]; len(same) == 1 {
			return same[0], true
		}
	}
	return podcast.Episode{}, false
}

// episodeKey is what makes an episode this one and no other: the feed's guid, else the guid the file carries, else its
// day and title, else its own file name. A title shared by several files never decides it.
func episodeKey(info EpisodeInfo, matched podcast.Episode) string {
	var key string
	switch {
	case matched.GUID != "":
		key = matched.GUID
	case info.GUID != "":
		key = "guid:" + strings.ToLower(info.GUID)
	case len(info.Date) >= 10:
		key = "day:" + info.Date[:10] + "|" + parsebook.CleanTitle(info.Title)
	default:
		key = "file:" + strings.ToLower(info.File)
	}
	if info.Variant != "" {
		key += "|v:" + strings.ToLower(info.Variant)
	}
	return key
}

// KeyOf is the key an episode file gets, for the scan to tell duplicates from episodes.
func (r Resolver) KeyOf(ctx context.Context, info EpisodeInfo) string {
	known := r.Service.Shows.For(ctx, info.Show)
	matched, _ := known.episodeOf(info)
	return episodeKey(info, matched)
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

// refreshEpisode reads an episode the library holds again: its show is asked of the directory and the feed once (the
// cache answers every other episode of it), and what the feed says is laid over what the tags gave. No provider is
// asked about the episode itself.
func (s Service) refreshEpisode(ctx context.Context, categoryID, workID int64, stored IDs, now time.Time) (Book, error) {
	detail, err := s.Reader.GetOf(ctx, s.Format.MediaType, categoryID, workID, now)
	if err != nil {
		return Book{}, err
	}
	facts, err := NamingFacts(ctx, s.Reader, s.Format, categoryID, workID, now)
	if err != nil {
		return Book{}, err
	}
	info := EpisodeInfo{
		Show: facts.Series, Title: facts.Title, Description: detail.Summary.Description, Date: detail.Summary.Fields[FieldPublished],
		// The scan already kept a title shared by several files apart, and the feed must hold the title once to match.
		TitleUnique: true,
	}
	if _, key, found := strings.Cut(stored.Podcast, "|guid:"); found {
		info.GUID, _, _ = strings.Cut(key, "|v:")
	}
	if facts.Author != unknownAuthor {
		info.Author = facts.Author
	}
	if info.Show == "" {
		return Book{}, errors.New("book: the episode names no show")
	}
	if number, err := strconv.Atoi(detail.Summary.Fields[FieldSeriesPosition]); err == nil {
		info.Number = number
	}
	book := EpisodeBook(info, s.Shows.For(ctx, info.Show))
	// The work keeps the id it was stored under, whatever the feed now calls the episode.
	book.IDs.Podcast = stored.Podcast
	if _, err := s.Series.Upsert(ctx, now, ToWrite(s.Format, book, now)); err != nil {
		return Book{}, err
	}
	return book, nil
}
