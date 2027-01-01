package adult

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
)

// HeldNames answers the studios of the adult library, for telling a file's type by its name.
type HeldNames interface {
	Of(ctx context.Context, mediaType string) (studios []string, err error)
}

// heldRefresh is how long the names are used before they are read again: a scan asks for every batch.
const heldRefresh = 10 * time.Minute

// minHeldName keeps one short word (a studio called "Red") from claiming every file that holds it.
const minHeldName = 5

type heldCache struct {
	source HeldNames
	clock  clock.Clock
	mu     sync.Mutex
	at     time.Time
	// phrases are the NameKeys of several words, padded with a space on both sides so a whole-word search is a substring one.
	phrases []string
	// words are the NameKeys of one word.
	words map[string]bool
}

func (c *heldCache) load(ctx context.Context) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && c.clock.Now().Sub(c.at) < heldRefresh {
		return
	}
	studios, err := c.source.Of(ctx, MediaType)
	if err != nil {
		return
	}
	c.at = c.clock.Now()
	c.phrases, c.words = nil, map[string]bool{}
	for _, name := range studios {
		switch key := NameKey(name); {
		case len(key) < minHeldName:
		case strings.Contains(key, " "):
			c.phrases = append(c.phrases, " "+key+" ")
		default:
			c.words[key] = true
		}
	}
}

// releaseStudio is where a release name puts its studio: "[Studio] Title", "Studio - Title", "Studio.20.05.14.Title".
var releaseStudio = regexp.MustCompile(`^(?:\[([^\]]+)\]|(.+?)(?:\s+[-\x{2013}\x{2014}]\s+|[._ -]+(?:\d{4}|\d{2})[._ -]\d{2}[._ -]\d{2}(?:\D|$)))`)

// claim says why a folder and file name belong to the adult library: a held studio. A credited name is no claim: a
// common name sits inside titles of films and episodes, and no second signal exists that is not a claim itself. Nor is
// a studio's name for what its own library already identified by a provider id: many studios are one ordinary word.
func (c *heldCache) claim(ctx context.Context, directory, file string, identified bool) string {
	if c == nil || c.source == nil || identified {
		return ""
	}
	c.load(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	studio := c.wordStudio(directory, file)
	key := " " + NameKey(directory+" "+file) + " "
	// A film's year or an episode's number says the words are a title's, as several ordinary words often are.
	titled := filmOrEpisode.MatchString(directory + "/" + file)
	for _, phrase := range c.phrases {
		if studio == "" && strings.Contains(key, phrase) && (!titled || atReleasePosition(directory, file, strings.TrimSpace(phrase))) {
			studio = strings.TrimSpace(phrase)
		}
	}
	if studio == "" {
		return ""
	}
	return "it names the studio " + studio + ", held in the adult library"
}

// filmOrEpisode is a year that starts no date, or an episode's number.
var filmOrEpisode = regexp.MustCompile(`(?i)(?:^|[^0-9])(?:19|20)\d\d(?:$|[^0-9._ -]|[._ -]+(?:$|\D|\d{3}))|(?:^|[^a-z0-9])(?:s\d{1,2}e\d{1,3}|\d{1,2}x\d{2})(?:[^0-9]|$)`)

// atReleasePosition says a folder is named the studio, or a folder or file name carries it where a release puts one.
func atReleasePosition(directory, file, studio string) bool {
	folders := strings.Split(directory, "/")
	if slices.ContainsFunc(folders, func(folder string) bool { return NameKey(folder) == studio }) {
		return true
	}
	return slices.ContainsFunc(append(folders, file), func(name string) bool {
		found := releaseStudio.FindStringSubmatch(name)
		return found != nil && NameKey(found[1]+found[2]) == studio
	})
}

// wordStudio is the one-word studio a folder is named exactly, or a folder or file name carries where a release puts one:
// anywhere else the word is just a word of a title.
func (c *heldCache) wordStudio(directory, file string) string {
	folders := strings.Split(directory, "/")
	for _, folder := range folders {
		if key := NameKey(folder); c.words[key] {
			return key
		}
	}
	for _, name := range append(folders, file) {
		if found := releaseStudio.FindStringSubmatch(name); found != nil {
			if key := NameKey(found[1] + found[2]); c.words[key] {
				return key
			}
		}
	}
	return ""
}
