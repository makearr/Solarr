package tvdb

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// maxNameHits bounds the people a name search is verified against, one request each.
const maxNameHits = 3

// PersonRef is what another site knows of a person, enough to find the same person at TheTVDB without guessing.
type PersonRef struct {
	IMDb string
	TMDB int64
	Name string
}

// PersonCredit is one role a person has on one series: guest-star entries are one per episode, so Entries counts them.
type PersonCredit struct {
	SeriesID int64
	Title    string
	Year     int
	// Role is TheTVDB's word: Actor, Guest Star, Director, Writer, Producer, Host...
	Role    string
	Entries int
}

type personRecord struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	RemoteIDs  []RemoteID `json:"remoteIds"`
	Characters []struct {
		SeriesID   int64  `json:"seriesId"`
		PeopleType string `json:"peopleType"`
		Series     *struct {
			Name string `json:"name"`
			Year string `json:"year"`
		} `json:"series"`
	} `json:"characters"`
}

// PersonCredits lists the series a person has credits on, found by IMDb id, else by an exact name that carries the
// person's TMDB or IMDb id; nil when TheTVDB cannot say it is the same person.
func (c Client) PersonCredits(ctx context.Context, ref PersonRef) ([]PersonCredit, error) {
	record, found, err := c.findPerson(ctx, ref)
	if err != nil || !found {
		return nil, err
	}
	type key struct {
		series int64
		role   string
	}
	index := map[key]int{}
	var credits []PersonCredit
	for _, character := range record.Characters {
		if character.SeriesID <= 0 || character.Series == nil {
			continue
		}
		at, seen := index[key{character.SeriesID, character.PeopleType}]
		if !seen {
			year, _ := strconv.Atoi(character.Series.Year)
			at = len(credits)
			index[key{character.SeriesID, character.PeopleType}] = at
			credits = append(credits, PersonCredit{SeriesID: character.SeriesID, Title: character.Series.Name, Year: year, Role: character.PeopleType})
		}
		credits[at].Entries++
	}
	return credits, nil
}

func (c Client) findPerson(ctx context.Context, ref PersonRef) (personRecord, bool, error) {
	if ref.IMDb != "" {
		var hits []struct {
			People *struct {
				ID int64 `json:"id"`
			} `json:"people"`
		}
		if err := c.get(ctx, "/search/remoteid/"+url.PathEscape(ref.IMDb), nil, &hits); err != nil && !errors.Is(err, ErrNotFound) {
			return personRecord{}, false, err
		}
		for _, hit := range hits {
			if hit.People != nil && hit.People.ID > 0 {
				record, err := c.person(ctx, hit.People.ID)
				return record, err == nil, err
			}
		}
	}
	if strings.TrimSpace(ref.Name) == "" || (ref.IMDb == "" && ref.TMDB == 0) {
		return personRecord{}, false, nil
	}
	var named []struct {
		TVDBID  string   `json:"tvdb_id"`
		Name    string   `json:"name"`
		Aliases []string `json:"aliases"`
	}
	if err := c.get(ctx, "/search", url.Values{"query": {ref.Name}, "type": {"people"}}, &named); err != nil {
		return personRecord{}, false, err
	}
	checked := 0
	for _, hit := range named {
		if checked == maxNameHits {
			break
		}
		id, err := strconv.ParseInt(hit.TVDBID, 10, 64)
		if err != nil || !sameName(ref.Name, append([]string{hit.Name}, hit.Aliases...)) {
			continue
		}
		checked++
		record, err := c.person(ctx, id)
		if err != nil {
			return personRecord{}, false, err
		}
		for _, remote := range record.RemoteIDs {
			if (ref.IMDb != "" && remote.SourceName == "IMDB" && remote.ID == ref.IMDb) ||
				(ref.TMDB > 0 && remote.SourceName == "TheMovieDB.com" && remote.ID == strconv.FormatInt(ref.TMDB, 10)) {
				return record, true, nil
			}
		}
	}
	return personRecord{}, false, nil
}

func (c Client) person(ctx context.Context, id int64) (personRecord, error) {
	var record personRecord
	err := c.get(ctx, "/people/"+strconv.FormatInt(id, 10)+"/extended", nil, &record)
	return record, err
}

func sameName(name string, candidates []string) bool {
	for _, candidate := range candidates {
		if strings.EqualFold(strings.TrimSpace(candidate), strings.TrimSpace(name)) {
			return true
		}
	}
	return false
}
