package book

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsebook"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/identify/titlekey"
	"github.com/makearr/Solarr/internal/media"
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
	// Season is the season the tags state, 0 when they give none.
	Season int
	// GUID is the feed guid or id the file carries (a tag, or an id in parentheses in its name); File is its name without extension.
	GUID, File string
	// TitleUnique says no other file of the folder has this title, so a feed item may be matched by it.
	TitleUnique bool
	// Seconds is the running time, which tells a duplicate download from another episode of the same title.
	Seconds float64
	// Variant keeps two files of one key apart when their running times differ; the scan sets it.
	Variant string
	// Podcast says the tags mark the file as a podcast episode (a feed guid, the podcast flag or genre), which no album carries.
	Podcast bool
}

// EpisodeOf reads an episode from its tags, falling back on <show>/<episode> in its path: the show is the album tag, else
// its folder, the episode the title tag, else its file name.
func EpisodeOf(relPath string, tags mediatool.Tags, now time.Time) EpisodeInfo {
	info := EpisodeInfo{
		Show:        strings.TrimSpace(tags.First("album", "podcast", "show")),
		Title:       strings.TrimSpace(tags.First("title")),
		Author:      strings.TrimSpace(tags.First("albumartist", "artist", "author")),
		Description: podcast.PlainText(tags.First("description", "comment", "synopsis")),
		Date:        dayOfTags(tags),
	}
	info.File = strings.TrimSuffix(path.Base(relPath), path.Ext(relPath))
	info.GUID = strings.TrimSpace(tags.First("guid", "episodeguid", "podcastguid"))
	info.Podcast = info.GUID != "" || tags.First("podcast") != "" || podcastGenre(tags.First("genre"))
	if info.GUID == "" {
		if match := idInParentheses.FindStringSubmatch(info.File); match != nil {
			info.GUID = match[1]
		}
	}
	if len(info.Date) < 10 {
		if day := dateInName(info.File, now); day != "" {
			info.Date = day
		}
	}
	info.Number, _ = strconv.Atoi(strings.TrimSpace(strings.SplitN(tags.First("track", "episode"), "/", 2)[0]))
	info.Season, _ = strconv.Atoi(strings.TrimSpace(strings.SplitN(tags.First("season", "seasonnumber"), "/", 2)[0]))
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
)

func podcastGenre(genre string) bool {
	genre = strings.TrimSpace(genre)
	return strings.EqualFold(genre, "podcast") || strings.EqualFold(genre, "podcasts")
}

// dateInName reads the day a file name states, by the parser every daily show goes through; empty when it has none.
func dateInName(name string, now time.Time) string {
	if info, ok := parsetv.Parse(name, now); ok {
		return info.AirDate
	}
	return ""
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

// dateTags are the tags that can carry an episode's day, best first; the year tag is the last resort.
var dateTags = []string{"date", "releasedate", "originaldate", "TRDA", "TDRL", "TDRC", "TDAT", "recordingdate", "year"}

// dayOfTags reads the first full day any date tag gives, else the first year: one tag holding an unreadable text (an RFC
// 1123 date with a zone name) must not hide the others.
func dayOfTags(tags mediatool.Tags) string {
	year := ""
	for _, name := range dateTags {
		day := dayOf(tags.First(name))
		if len(day) == 10 {
			return day
		}
		if year == "" {
			year = day
		}
	}
	return year
}

var (
	rfcDay   = regexp.MustCompile(`(?i)\b([0-3]?[0-9]) (jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]* ((?:19|20)[0-9]{2})\b`)
	slashDay = regexp.MustCompile(`^((?:19|20)[0-9]{2})[/.]([01]?[0-9])[/.]([0-3]?[0-9])`)
	// leadingYear is a year of recorded sound: an ID3 TDAT tag ("2512") is a day and a month, not the year 2512.
	leadingYear = regexp.MustCompile(`^(?:19|20)[0-9]{2}`)
	months      = map[string]string{"jan": "01", "feb": "02", "mar": "03", "apr": "04", "may": "05", "jun": "06", "jul": "07", "aug": "08", "sep": "09", "oct": "10", "nov": "11", "dec": "12"}
)

// dayOf keeps the date's year, month and day when the tag has them (ISO, a timestamp, RFC 1123 or 822, slashes or dots),
// else the year alone.
func dayOf(text string) string {
	text = strings.TrimSpace(text)
	if len(text) >= 10 && text[4] == '-' && text[7] == '-' {
		return calendarDay(text[:4], text[5:7], text[8:10])
	}
	if match := rfcDay.FindStringSubmatch(text); match != nil {
		return calendarDay(match[3], months[strings.ToLower(match[2])], match[1])
	}
	if match := slashDay.FindStringSubmatch(text); match != nil {
		return calendarDay(match[1], match[2], match[3])
	}
	return leadingYear.FindString(text)
}

// calendarDay is the ISO day of a year, month and day that exist on the calendar (leap years included), else "": a
// date that cannot be real is no date, so the next tag or the file name gets its say.
func calendarDay(year, month, day string) string {
	m, errMonth := strconv.ParseUint(month, 10, 8)
	d, errDay := strconv.ParseUint(day, 10, 8)
	if errMonth != nil || errDay != nil {
		return ""
	}
	at, err := time.Parse("2006-01-02", fmt.Sprintf("%s-%02d-%02d", year, m, d))
	if err != nil {
		return ""
	}
	return at.Format("2006-01-02")
}

// showKnowledge is what the directory and the feed said of one show, or that they said nothing.
type showKnowledge struct {
	// asked is when the directory or the feed was asked.
	asked time.Time
	// unanswered says one of them could not be asked, so what is missing here is not known to be missing.
	unanswered bool
	show       *podcast.Show
	feed       *podcast.Feed
	episodes   map[string]podcast.Episode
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

// maxKnownShows bounds what a long scan remembers of shows, each feed holding up to thousands of episodes; an answer is
// asked again after retryAfter, for the episodes published since, and a lookup that failed after errorBackoff.
const (
	maxKnownShows = 64
	retryAfter    = 24 * time.Hour
	errorBackoff  = time.Minute
)

// ShowCache remembers each show's lookup so that a show of thousands of episodes costs one search and one feed read.
type ShowCache struct {
	Source ShowSource
	// Now is the clock; nil never expires an answer.
	Now   func() time.Time
	mu    sync.Mutex
	known map[string]*cacheEntry
	// tick orders entries by use, so eviction drops the one used longest ago.
	tick uint64
}

// cacheEntry is one show's lookup: in flight until ready closes, then immutable. A retry replaces the entry.
type cacheEntry struct {
	ready     chan struct{}
	knowledge *showKnowledge
	// failedAt is set when the directory or the feed could not be asked; such an entry is retried after errorBackoff.
	failedAt time.Time
	failed   bool
	// abandoned says the asking caller's context ended first, so the answer is no answer.
	abandoned bool
	used      uint64
}

// settled says the lookup finished and its answer still stands at now.
func (c *ShowCache) settled(e *cacheEntry, now time.Time) bool {
	select {
	case <-e.ready:
	default:
		return false
	}
	switch {
	case e.abandoned:
		return false
	case e.failed:
		return c.Now == nil || now.Sub(e.failedAt) < errorBackoff
	default:
		return c.Now == nil || now.Sub(e.knowledge.asked) < retryAfter
	}
}

// For answers what is known of a show, asking the directory and the feed once; nil for a cache without a source.
// Only callers asking for the same show wait on each other; a cache hit never waits on another show's provider.
func (c *ShowCache) For(ctx context.Context, title string) *showKnowledge { //nolint:revive // the knowledge is only ever read through the cache's own methods
	if c == nil || c.Source == nil {
		return nil
	}
	key := PersonKey(title)
	for {
		now := time.Time{}
		if c.Now != nil {
			now = c.Now()
		}
		c.mu.Lock()
		entry := c.known[key]
		if entry != nil && c.settled(entry, now) {
			c.tick++
			entry.used = c.tick
			c.mu.Unlock()
			return entry.knowledge
		}
		if entry != nil {
			select {
			case <-entry.ready:
			default:
				c.mu.Unlock()
				select {
				case <-entry.ready:
					if !entry.abandoned {
						return entry.knowledge
					}
					continue
				case <-ctx.Done():
					return &showKnowledge{asked: now}
				}
			}
		}
		var previous *showKnowledge
		if entry != nil && !entry.abandoned {
			previous = entry.knowledge
		}
		fresh := &cacheEntry{ready: make(chan struct{})}
		if c.known == nil {
			c.known = map[string]*cacheEntry{}
		}
		if _, replacing := c.known[key]; !replacing && len(c.known) >= maxKnownShows {
			c.evictLeastRecentlyUsed()
		}
		c.tick++
		fresh.used = c.tick
		c.known[key] = fresh
		c.mu.Unlock()

		fresh.knowledge, fresh.failed = c.lookup(ctx, title, now, previous)
		if ctx.Err() != nil {
			fresh.abandoned = true
			c.mu.Lock()
			if c.known[key] == fresh {
				delete(c.known, key)
			}
			c.mu.Unlock()
		}
		fresh.failedAt = now
		close(fresh.ready)
		return fresh.knowledge
	}
}

// evictLeastRecentlyUsed drops the finished entry used longest ago; the caller holds the lock.
func (c *ShowCache) evictLeastRecentlyUsed() {
	oldest, found := "", false
	var oldestUse uint64
	for key, entry := range c.known {
		select {
		case <-entry.ready:
		default:
			continue
		}
		if !found || entry.used < oldestUse {
			oldest, oldestUse, found = key, entry.used, true
		}
	}
	if found {
		delete(c.known, oldest)
	}
}

// lookup asks the directory (unless an earlier lookup already found the show) and then the feed; a feed that cannot be
// read leaves what it said before. failed says one of them could not be asked, as opposed to answering nothing.
func (c *ShowCache) lookup(ctx context.Context, title string, now time.Time, previous *showKnowledge) (known *showKnowledge, failed bool) {
	known = &showKnowledge{asked: now}
	defer func() { known.unanswered = failed }()
	if previous != nil && previous.show != nil {
		known.show = previous.show
	} else {
		shows, err := c.Source.Search(ctx, title, 5)
		if err != nil {
			return known, true
		}
		for index, one := range shows {
			if sameWords(one.Title, title) {
				known.show = &shows[index]
				break
			}
		}
	}
	if known.show == nil || known.show.FeedURL == "" {
		return known, false
	}
	feed, err := c.Source.ReadFeed(ctx, known.show.FeedURL)
	if err != nil {
		if previous != nil && previous.feed != nil {
			kept := *previous
			kept.asked = now
			known = &kept
		}
		return known, true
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
	return known, false
}

// sameWords says a directory's title (or author) is the folder's: the same words, whatever separates them ("Show: Title"
// and "Show - Title" are one show).
func sameWords(listed, named string) bool {
	return PersonKey(listed) == PersonKey(named) || titlekey.Fold(listed, titlekey.Words) == titlekey.Fold(named, titlekey.Words)
}

// ShowBook is the show as one work, its episodes the parts: the feed's words fill what the tags lack.
func ShowBook(show, author string, known *showKnowledge, episodes []Episode) Book {
	book := Book{
		Title: show, IsShow: true, Sources: []string{"podcast-tags"}, Episodes: episodes,
		IDs: IDs{Podcast: PersonKey(show)},
	}
	if author != "" {
		book.Credits = []Credit{{Name: author, Role: RoleAuthor}}
	}
	if known == nil {
		return book
	}
	if known.show != nil {
		book.Sources = append(book.Sources, "podcast-directory")
		if book.Credits == nil && known.show.Author != "" {
			book.Credits = []Credit{{Name: known.show.Author, Role: RoleAuthor}}
		}
		if known.show.Artwork != "" {
			book.Images = []Image{{Kind: "poster", URL: known.show.Artwork}}
		}
	}
	if known.feed != nil {
		book.Sources = append(book.Sources, "podcast-feed")
	}
	if facts := known.facts(); facts != nil {
		book.Show = facts
		book.Overview = facts.Description
		if facts.Author != "" && author == "" {
			book.Credits = []Credit{{Name: facts.Author, Role: RoleAuthor}}
		}
		if facts.Cover != "" {
			book.Images = []Image{{Kind: "poster", URL: facts.Cover}}
		}
	}
	return book
}

// EpisodeOfFile is the part an episode file is: its group is the feed's or the tags' season, else the year it came out.
func EpisodeOfFile(info EpisodeInfo, known *showKnowledge) Episode {
	matched, _ := known.episodeOf(info)
	date := info.Date
	if len(date) < 10 {
		date = matched.Date
	}
	season := info.Season
	if season == 0 {
		season = matched.Season
	}
	number := info.Number
	if number == 0 {
		number = matched.Number
	}
	group := "y0000"
	switch {
	case season > 0:
		group = fmt.Sprintf("s%02d", season)
	case len(date) >= 4:
		group = "y" + date[:4]
	}
	sum := sha256.Sum256([]byte(episodeKey(info, matched)))
	hash := hex.EncodeToString(sum[:5])
	day := "0000-00-00"
	if len(date) >= 10 {
		day = date[:10]
	}
	title := info.Title
	if title == "" {
		title = matched.Title
	}
	episode := Episode{
		Group: group, Ref: fmt.Sprintf("%s:e%04d.%s", group, number, hash), SortKey: group + "|" + day + "|" + hash,
		Title: title, Date: date, Description: info.Description, GUID: matched.GUID,
	}
	if episode.Description == "" {
		episode.Description = matched.Description
	}
	if info.GUID != "" && episode.GUID == "" {
		episode.GUID = info.GUID
	}
	if info.Seconds > 0 {
		episode.RuntimeMs = int64(info.Seconds * 1000)
	}
	return episode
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

// keyOf is the key an episode file gets, for the scan to tell duplicates from episodes.
func (r Resolver) keyOf(ctx context.Context, info EpisodeInfo) string {
	known := r.Service.Shows.For(ctx, info.Show)
	matched, _ := known.episodeOf(info)
	return episodeKey(info, matched)
}

// placeShow is the show work the episode files of one show belong to, stored with its episodes as parts and one group
// per season or year, and the part ref of each file in order. 0 when it cannot be stored or the files are that show less
// surely than floor (0 takes any), Excluded when it was removed.
func (r Resolver) placeShow(ctx context.Context, categoryID int64, infos []EpisodeInfo, floor float64) (int64, []string, *HeldShow) {
	refs := make([]string, len(infos))
	if len(infos) == 0 || strings.TrimSpace(infos[0].Show) == "" {
		return 0, refs, nil
	}
	show := infos[0].Show
	if r.Locks != nil {
		defer r.Locks.Lock(strconv.FormatInt(categoryID, 10) + "|show|" + PersonKey(show))()
	}
	known := r.Service.Shows.For(ctx, show)
	var episodes []Episode
	var author string
	seen := map[string]bool{}
	groups := map[string]bool{}
	var groupOrder []string
	for i, info := range infos {
		episode := EpisodeOfFile(info, known)
		refs[i] = episode.Ref
		if author == "" {
			author = info.Author
		}
		if !seen[episode.Ref] {
			seen[episode.Ref] = true
			episodes = append(episodes, episode)
		}
		if !groups[episode.Group] {
			groups[episode.Group] = true
			groupOrder = append(groupOrder, episode.Group)
		}
	}
	book := ShowBook(show, author, known, episodes)
	if r.Service.IsExcluded(ctx, book.IDs) {
		return Excluded, refs, nil
	}
	if floor > 0 {
		if confidence := r.showConfidence(ctx, book.IDs, known, infos); confidence < floor {
			return 0, refs, &HeldShow{Name: show, Confidence: confidence}
		}
	}
	if r.LookOnly {
		if id, held := r.Service.WorkByIDs(ctx, book.IDs); held {
			return id, refs, nil
		}
		return 0, refs, &HeldShow{Name: show, Addable: true}
	}
	now := r.Service.Clock.Now()
	stored, err := r.Service.Series.Upsert(ctx, now, ToWrite(r.Service.Format, book, now))
	if err != nil {
		r.warn("show could not be added", show, err)
		return 0, refs, nil
	}
	if stored.Created {
		media.NoteCreated(ctx, stored.WorkID)
	}
	profile := r.DefaultProfileID
	if category, ok := r.Categories.Category(categoryID); ok {
		profile = r.Categories.ProfileFor(category, profile)
	}
	for _, group := range groupOrder {
		// Nothing is downloaded for a show, so its groups are never wanted.
		request := library.SeasonRequest{WorkID: stored.WorkID, MediaRef: group, SortKey: group, CategoryID: categoryID, ProfileID: profile}
		if _, err := r.Service.Desired.EnsureSeasonItem(ctx, request); err != nil {
			r.warn("show group could not be added", show, err)
			return 0, refs, nil
		}
	}
	return stored.WorkID, refs, nil
}

// showConfidence is how sure the files are this show: the feed holds one of them, else the library already holds the show,
// the tags mark the files as podcast episodes or name the directory's author; the show's name alone is a loose match.
func (r Resolver) showConfidence(ctx context.Context, ids IDs, known *showKnowledge, infos []EpisodeInfo) float64 {
	if known != nil && known.feed != nil {
		for _, info := range infos {
			if _, found := known.episodeOf(info); found {
				return model.FolderExactMatch
			}
		}
	}
	if _, held := r.Service.WorkByIDs(ctx, ids); held {
		return model.FolderSettledMatch
	}
	for _, info := range infos {
		if info.Podcast || (info.Author != "" && known.namesAuthor(info.Author)) {
			return model.FolderSettledMatch
		}
	}
	return model.FolderLooseMatch
}

// namesAuthor says the directory or the feed gives the show this author.
func (k *showKnowledge) namesAuthor(author string) bool {
	if k == nil {
		return false
	}
	return (k.show != nil && k.show.Author != "" && sameWords(k.show.Author, author)) || (k.feed != nil && k.feed.Author != "" && sameWords(k.feed.Author, author))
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

// refreshShow reads a show the library holds again: the directory and the feed are asked once and what they say is laid
// over the show's own words. No episode is added, since only the files on disk are its parts.
func (s Service) refreshShow(ctx context.Context, workID int64, stored IDs, hint Hint, now time.Time) (Book, error) {
	known := s.Shows.For(ctx, hint.Title)
	if known != nil && known.unanswered {
		return Book{}, fmt.Errorf("book %d: refresh skipped, the podcast directory or the show's feed did not answer: %w", workID, media.ErrSourceUnavailable)
	}
	book := ShowBook(hint.Title, hint.Author, known, nil)
	// The work keeps the id it was stored under, whatever the feed now calls the show.
	book.IDs.Podcast = stored.Podcast
	write := ToWrite(s.Format, book, now)
	write.RefreshOf = workID
	if _, err := s.Series.Upsert(ctx, now, write); err != nil {
		return Book{}, err
	}
	return book, nil
}

// EpisodeFile is one file of an episode library as a scan or an import sees it.
type EpisodeFile struct {
	RelPath  string
	Tags     mediatool.Tags
	Seconds  float64
	Readable bool
}

// EpisodePlacement is the show work a file's episode belongs to and the ref of its part; WorkID is 0 when it could not be placed.
type EpisodePlacement struct {
	WorkID int64
	Ref    string
	Title  string
	// Held is the show the file belongs to when it was not added (HeldShow says why).
	Held *HeldShow
}

// HeldShow is a show a unit's files name that is not added: they are too loosely it, or it was only looked at.
type HeldShow struct {
	Name       string
	Confidence float64
	// Addable says the files are surely enough it, so an import may add it.
	Addable bool
}

// PlaceEpisodes turns files of a library of shows into episodes, for a scan and an import alike; a show below floor is
// not placed (0 places any), and knownTitles (nil for none) keeps a title shared with an earlier file from being unique.
func (r Resolver) PlaceEpisodes(ctx context.Context, categoryID int64, observed []EpisodeFile, floor float64, knownTitles func(ctx context.Context, folder string) (map[string]string, error)) []EpisodePlacement {
	now := r.Service.Clock.Now()
	placements := make([]EpisodePlacement, len(observed))
	infos := make([]EpisodeInfo, len(observed))
	albums := make(map[string]string, len(observed))
	for i, file := range observed {
		if file.Readable {
			infos[i] = EpisodeOf(file.RelPath, file.Tags, now)
			albums[file.RelPath] = infos[i].Show
		}
	}
	shows := ShowsByFolder(albums)
	titles := map[string]int{}
	for i, file := range observed {
		if !file.Readable {
			continue
		}
		if show := shows[path.Dir(file.RelPath)]; show != "" {
			infos[i].Show = show
		}
		infos[i].Seconds = file.Seconds
		titles[path.Dir(file.RelPath)+"|"+parsebook.CleanTitle(infos[i].Title)]++
	}
	// A title is shared when a file the library already holds in the folder has it too, whichever files this batch carries.
	inBatch := map[string]bool{}
	folders := map[string]bool{}
	for _, file := range observed {
		inBatch[file.RelPath] = true
		folders[path.Dir(file.RelPath)] = true
	}
	if knownTitles != nil {
		for folder := range folders {
			known, err := knownTitles(ctx, folder)
			if err != nil {
				continue
			}
			for relPath, title := range known {
				if !inBatch[relPath] {
					titles[folder+"|"+parsebook.CleanTitle(title)]++
				}
			}
		}
	}
	// Files of one folder with one key are one episode only when they run the same length; others are told apart.
	clusters := map[string][]int{}
	for i, file := range observed {
		if !file.Readable {
			continue
		}
		infos[i].TitleUnique = titles[path.Dir(file.RelPath)+"|"+parsebook.CleanTitle(infos[i].Title)] == 1
		key := path.Dir(file.RelPath) + "|" + r.keyOf(ctx, infos[i])
		clusters[key] = append(clusters[key], i)
	}
	for _, members := range clusters {
		var firsts []int
		for _, i := range members {
			placed := false
			for _, first := range firsts {
				if math.Abs(infos[i].Seconds-infos[first].Seconds) <= 2 {
					infos[i].Variant = infos[first].Variant
					placed = true
					break
				}
			}
			if !placed {
				if len(firsts) > 0 {
					infos[i].Variant = infos[i].File
				}
				firsts = append(firsts, i)
			}
		}
	}
	byShow := map[string][]int{}
	var showOrder []string
	for i, file := range observed {
		if !file.Readable {
			continue
		}
		key := PersonKey(infos[i].Show)
		if byShow[key] == nil {
			showOrder = append(showOrder, key)
		}
		byShow[key] = append(byShow[key], i)
	}
	for _, key := range showOrder {
		indexes := byShow[key]
		group := make([]EpisodeInfo, len(indexes))
		for n, i := range indexes {
			group[n] = infos[i]
		}
		workID, refs, held := r.placeShow(ctx, categoryID, group, floor)
		for n, i := range indexes {
			placements[i] = EpisodePlacement{WorkID: workID, Ref: refs[n], Title: infos[i].Title, Held: held}
		}
	}
	return placements
}
