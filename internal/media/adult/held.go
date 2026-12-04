package adult

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/platform/clock"
)

// HeldNames answers the studios and credited people of the adult library, for telling a file's type by its name.
type HeldNames interface {
	Of(ctx context.Context, mediaType string) (studios, people []string, err error)
}

// heldRefresh is how long the names are used before they are read again: a scan asks for every batch.
const heldRefresh = 10 * time.Minute

// minHeldName keeps one short word (a studio called "Red") from claiming every file that holds it.
const minHeldName = 5

// minHeldPeople is how many different people a name must hold to claim a file when no studio is named.
const minHeldPeople = 2

type heldCache struct {
	source HeldNames
	clock  clock.Clock
	mu     sync.Mutex
	at     time.Time
	// studios and people are NameKeys, padded with a space on both sides so a whole-word search is a substring one.
	studios, people []string
}

func (c *heldCache) load(ctx context.Context) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && c.clock.Now().Sub(c.at) < heldRefresh {
		return
	}
	studios, people, err := c.source.Of(ctx, MediaType)
	if err != nil {
		return
	}
	c.at, c.studios, c.people = c.clock.Now(), padded(studios), padded(people)
}

func padded(names []string) []string {
	var keys []string
	for _, name := range names {
		if key := NameKey(name); len(key) >= minHeldName {
			keys = append(keys, " "+key+" ")
		}
	}
	return keys
}

// claim says why a text (a folder and file name) belongs to the adult library: a held studio, or several held people.
func (c *heldCache) claim(ctx context.Context, text string) string {
	if c == nil || c.source == nil {
		return ""
	}
	c.load(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	key := " " + NameKey(text) + " "
	for _, studio := range c.studios {
		if strings.Contains(key, studio) {
			return "it names the studio " + strings.TrimSpace(studio) + ", held in the adult library"
		}
	}
	people := 0
	for _, person := range c.people {
		if strings.Contains(key, person) {
			if people++; people >= minHeldPeople {
				return "it names people credited in the adult library"
			}
		}
	}
	return ""
}
