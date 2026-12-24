package musicbrainz

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Credit is one person's part in making a recording; an empty Recording means the whole release.
type Credit struct {
	Recording, Role, Name, ArtistID string
	// SortName is the artist's as MusicBrainz sorts it, empty where a source gives none.
	SortName string
}

// RecordingWork is the composition a recording performs. A movement of a larger work has that as Work, with its place
// in it; Total is 0 where it is not known.
type RecordingWork struct {
	Recording, WorkID, Work, Movement string
	Number, Total                     int
}

// Making is who made a release's recordings and what they perform.
type Making struct {
	Credits []Credit
	Works   []RecordingWork
}

// CreditLookup is an optional Source capability: who composed, produced and engineered a release's recordings.
type CreditLookup interface {
	ReleaseCredits(ctx context.Context, releaseMBID string) (Making, error)
}

// The roles kept, named as the tags that carry them.
const (
	RoleComposer  = "composer"
	RoleLyricist  = "lyricist"
	RoleArranger  = "arranger"
	RoleConductor = "conductor"
	RoleProducer  = "producer"
	RoleEngineer  = "engineer"
	RoleMixer     = "mixer"
	RoleDJMixer   = "djmixer"
	RoleRemixer   = "remixer"
	// RoleOriginalDate is no person: its Name is when the recording first came out, which on a compilation is not the release's date.
	RoleOriginalDate = "originaldate"
)

// creditRoles maps MusicBrainz's relationship types; a writer is a composer, as Navidrome reads the writer tag.
var creditRoles = map[string]string{
	"composer": RoleComposer, "writer": RoleComposer, "lyricist": RoleLyricist,
	"arranger": RoleArranger, "instrument arranger": RoleArranger, "vocal arranger": RoleArranger, "orchestrator": RoleArranger,
	"conductor": RoleConductor, "producer": RoleProducer,
	"engineer": RoleEngineer, "audio": RoleEngineer, "sound": RoleEngineer, "recording": RoleEngineer, "balance": RoleEngineer,
	"mix": RoleMixer, "mix-DJ": RoleDJMixer, "remixer": RoleRemixer,
}

type creditRelation struct {
	Type        string   `json:"type"`
	Direction   string   `json:"direction"`
	OrderingKey int      `json:"ordering-key"`
	Attributes  []string `json:"attributes"`
	Artist      *struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		SortName string `json:"sort-name"`
	} `json:"artist"`
	Work *struct {
		ID        string           `json:"id"`
		Title     string           `json:"title"`
		Relations []creditRelation `json:"relations"`
	} `json:"work"`
}

type creditRelease struct {
	Relations []creditRelation `json:"relations"`
	Media     []struct {
		Tracks []struct {
			Recording struct {
				ID               string           `json:"id"`
				FirstReleaseDate string           `json:"first-release-date"`
				Relations        []creditRelation `json:"relations"`
			} `json:"recording"`
		} `json:"tracks"`
	} `json:"media"`
}

// ReleaseCredits implements CreditLookup: one request answers every track of the release.
func (d direct) ReleaseCredits(ctx context.Context, releaseMBID string) (Making, error) {
	var parsed creditRelease
	requestURL := fmt.Sprintf("%s/release/%s?fmt=json&inc=recordings+artist-rels+recording-level-rels+work-rels+work-level-rels",
		d.baseURL, url.PathEscape(releaseMBID))
	if err := getJSON(ctx, d.client, requestURL, &parsed); err != nil {
		return Making{}, fmt.Errorf("musicbrainz: credits of release %s: %w", releaseMBID, err)
	}
	credits, seen := []Credit{}, map[Credit]bool{}
	var collect func(recording string, relations []creditRelation)
	collect = func(recording string, relations []creditRelation) {
		for _, relation := range relations {
			if relation.Work != nil {
				// Only the performed work's people: a work it arranges or belongs to credits others.
				if relation.Type == "performance" {
					collect(recording, relation.Work.Relations)
				}
				continue
			}
			role := creditRoles[relation.Type]
			if role == "" || relation.Artist == nil || relation.Artist.Name == "" {
				continue
			}
			credit := Credit{Recording: recording, Role: role, Name: relation.Artist.Name, ArtistID: relation.Artist.ID, SortName: relation.Artist.SortName}
			// One person is one credit, however much of them each relation says.
			key := credit
			key.SortName = ""
			if !seen[key] {
				seen[key] = true
				credits = append(credits, credit)
			}
		}
	}
	collect("", parsed.Relations)
	works := []RecordingWork{}
	for _, medium := range parsed.Media {
		for _, track := range medium.Tracks {
			collect(track.Recording.ID, track.Recording.Relations)
			if work, found := performedWork(track.Recording.ID, track.Recording.Relations); found {
				works = append(works, work)
			}
			date := Credit{Recording: track.Recording.ID, Role: RoleOriginalDate, Name: track.Recording.FirstReleaseDate}
			if date.Name != "" && !seen[date] {
				seen[date] = true
				credits = append(credits, date)
			}
		}
	}
	if err := d.countMovements(ctx, works); err != nil {
		return Making{}, fmt.Errorf("musicbrainz: credits of release %s: %w", releaseMBID, err)
	}
	return Making{Credits: credits, Works: works}, nil
}

// performedWork is the one work a recording performs; a medley of several is none of them.
func performedWork(recording string, relations []creditRelation) (RecordingWork, bool) {
	var found []RecordingWork
	for _, relation := range relations {
		if relation.Type != "performance" || relation.Work == nil || relation.Work.Title == "" {
			continue
		}
		work := RecordingWork{Recording: recording, WorkID: relation.Work.ID, Work: relation.Work.Title}
		parent := ""
		for _, part := range relation.Work.Relations {
			if part.Type == "parts" && part.Direction == "backward" && part.Work != nil && part.Work.Title != "" {
				work.Work, work.Number, parent = part.Work.Title, part.OrderingKey, part.Work.ID
				work.Movement = movementName(relation.Work.Title, part.Work.Title)
				break
			}
		}
		if parent != "" {
			work.WorkID = work.WorkID + parentSeparator + parent
		}
		found = append(found, work)
	}
	if len(found) != 1 {
		return RecordingWork{}, false
	}
	return found[0], true
}

// parentSeparator joins a movement's work id and its parent's until the movements are counted.
const parentSeparator = " "

// romanNumber is the "IV. " a movement's title leads with.
var romanNumber = regexp.MustCompile(`^[IVXL]+[.:]\s+`)

// movementName is a movement's own name: its title without the work's and without its number.
func movementName(title, work string) string {
	name, found := strings.CutPrefix(title, work)
	if !found {
		name = title
	}
	name = strings.TrimLeft(name, ":,–- ")
	return romanNumber.ReplaceAllString(name, "")
}

// countedWorks bounds how many works of one release are asked how many movements they have.
const countedWorks = 12

// countMovements asks each parent work once for its parts, and leaves each work id the recording's own.
func (d direct) countMovements(ctx context.Context, works []RecordingWork) error {
	totals := map[string]int{}
	for index := range works {
		own, parent, _ := strings.Cut(works[index].WorkID, parentSeparator)
		works[index].WorkID = own
		if parent == "" || works[index].Number == 0 {
			continue
		}
		total, asked := totals[parent]
		if !asked {
			if len(totals) == countedWorks {
				continue
			}
			var parsed struct {
				Relations []creditRelation `json:"relations"`
			}
			requestURL := fmt.Sprintf("%s/work/%s?fmt=json&inc=work-rels", d.baseURL, url.PathEscape(parent))
			if err := getJSON(ctx, d.client, requestURL, &parsed); err != nil {
				return fmt.Errorf("parts of work %s: %w", parent, err)
			}
			for _, relation := range parsed.Relations {
				if relation.Type == "parts" && relation.Direction == "forward" {
					total = max(total+1, relation.OrderingKey)
				}
			}
			totals[parent] = total
		}
		if total >= works[index].Number {
			works[index].Total = total
		}
	}
	return nil
}

// cacheKindCredits is one release's credits.
const cacheKindCredits = "musicbrainz:release-making"

// ReleaseCredits answers a release's credits, cache-first.
func (p Provider) ReleaseCredits(ctx context.Context, priority Priority, releaseMBID string) (Making, error) {
	return through[CreditLookup](ctx, p, priority, lookup{
		kind: cacheKindCredits, key: releaseMBID, what: "release credits " + releaseMBID,
		noSource: fmt.Errorf("musicbrainz: no source can look up credits (release %s)", releaseMBID), notFoundWhenAll404: true,
	}, func(ctx context.Context, capable CreditLookup) (Making, error) {
		return capable.ReleaseCredits(ctx, releaseMBID)
	})
}
