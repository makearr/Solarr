package musicbrainz

import (
	"context"
	"fmt"
	"net/url"
)

// Credit is one person's part in making a recording; an empty Recording means the whole release.
type Credit struct {
	Recording, Role, Name, ArtistID string
}

// CreditLookup is an optional Source capability: who composed, produced and engineered a release's recordings.
type CreditLookup interface {
	ReleaseCredits(ctx context.Context, releaseMBID string) ([]Credit, error)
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
	Type   string `json:"type"`
	Artist *struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"artist"`
	Work *struct {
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
func (d direct) ReleaseCredits(ctx context.Context, releaseMBID string) ([]Credit, error) {
	var parsed creditRelease
	requestURL := fmt.Sprintf("%s/release/%s?fmt=json&inc=recordings+artist-rels+recording-level-rels+work-rels+work-level-rels",
		d.baseURL, url.PathEscape(releaseMBID))
	if err := getJSON(ctx, d.client, requestURL, &parsed); err != nil {
		return nil, fmt.Errorf("musicbrainz: credits of release %s: %w", releaseMBID, err)
	}
	credits, seen := []Credit{}, map[Credit]bool{}
	var collect func(recording string, relations []creditRelation)
	collect = func(recording string, relations []creditRelation) {
		for _, relation := range relations {
			if relation.Work != nil {
				collect(recording, relation.Work.Relations)
				continue
			}
			role := creditRoles[relation.Type]
			if role == "" || relation.Artist == nil || relation.Artist.Name == "" {
				continue
			}
			credit := Credit{Recording: recording, Role: role, Name: relation.Artist.Name, ArtistID: relation.Artist.ID}
			if !seen[credit] {
				seen[credit] = true
				credits = append(credits, credit)
			}
		}
	}
	collect("", parsed.Relations)
	for _, medium := range parsed.Media {
		for _, track := range medium.Tracks {
			collect(track.Recording.ID, track.Recording.Relations)
			date := Credit{Recording: track.Recording.ID, Role: RoleOriginalDate, Name: track.Recording.FirstReleaseDate}
			if date.Name != "" && !seen[date] {
				seen[date] = true
				credits = append(credits, date)
			}
		}
	}
	return credits, nil
}

// cacheKindCredits is one release's credits.
const cacheKindCredits = "musicbrainz:release-credits"

// ReleaseCredits answers a release's credits, cache-first.
func (p Provider) ReleaseCredits(ctx context.Context, priority Priority, releaseMBID string) ([]Credit, error) {
	return through[CreditLookup](ctx, p, priority, lookup{
		kind: cacheKindCredits, key: releaseMBID, what: "release credits " + releaseMBID,
		noSource: fmt.Errorf("musicbrainz: no source can look up credits (release %s)", releaseMBID), notFoundWhenAll404: true,
	}, func(ctx context.Context, capable CreditLookup) ([]Credit, error) {
		return capable.ReleaseCredits(ctx, releaseMBID)
	})
}
