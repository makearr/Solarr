// Package knownfor is the part of a person's page every media type shares: what TMDB knows the person for beyond what
// the libraries hold, and what it adds to the person.
package knownfor

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/titlekey"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/metadata/tvdb"
)

// tvdbProvider mirrors tv.ProviderTVDB, which this package cannot import.
const tvdbProvider = "tvdb"

func parseID(externalID string) (int64, bool) {
	id, err := strconv.ParseInt(externalID, 10, 64)
	return id, err == nil && id > 0
}

// maxKnownFor bounds the titles a person page lists beside the person's credits in the library.
const maxKnownFor = 60

// PersonSource is the TMDB client as a person's page needs it.
type PersonSource interface {
	Configured() bool
	Person(ctx context.Context, id int64) (tmdb.Person, error)
}

// CreditSource is TheTVDB as a second source of a person's series, beside TMDB.
type CreditSource interface {
	PersonCredits(ctx context.Context, ref tvdb.PersonRef) ([]tvdb.PersonCredit, error)
}

// AlbumSource is MusicBrainz as a person's page asks it: an actor who also records is known for albums too.
type AlbumSource interface {
	// ArtistFor answers the MusicBrainz artist a Wikidata item is, "" when it is none.
	ArtistFor(ctx context.Context, qid string) (string, error)
	// Albums lists the artist's albums the library does not hold, newest first.
	Albums(ctx context.Context, artistMBID string) ([]media.KnownFor, error)
}

// Profiling is a media type's part of a person's page: what TMDB knows them for, and what it adds to the person.
type Profiling struct {
	People library.People
	Reader library.SeriesReader
	Source PersonSource
	// Albums is optional: nil lists no albums.
	Albums AlbumSource
	// TVDB is optional: nil lists TMDB's titles alone.
	TVDB CreditSource
}

// KnownFor implements media.Profiling: TMDB's titles for the person, each marked with the library's series it holds.
func (p Profiling) KnownFor(ctx context.Context, personID, categoryID int64) ([]media.KnownFor, error) {
	if p.Source == nil || !p.Source.Configured() {
		return nil, nil
	}
	external, found, err := p.People.ExternalIDFor(ctx, personID, tmdb.KeyPerson)
	if err != nil || !found {
		return nil, err
	}
	id, ok := parseID(external)
	if !ok {
		return nil, nil
	}
	remote, err := p.Source.Person(ctx, id)
	if err != nil {
		return nil, err
	}
	p.keep(ctx, personID, remote)
	return append(p.knownFor(ctx, personID, categoryID, remote), p.albums(ctx, personID, remote.ExternalIDs.Wikidata)...), nil
}

// Details reads the TMDB person and keeps what it adds; nil when the person holds no TMDB id.
func (p Profiling) Details(ctx context.Context, personID int64) error {
	if p.Source == nil || !p.Source.Configured() {
		return nil
	}
	external, found, err := p.People.ExternalIDFor(ctx, personID, tmdb.KeyPerson)
	if err != nil || !found {
		return err
	}
	id, ok := parseID(external)
	if !ok {
		return nil
	}
	remote, err := p.Source.Person(ctx, id)
	if err != nil {
		return err
	}
	p.keep(ctx, personID, remote)
	return nil
}

// musicBrainzArtistProvider mirrors music.ProviderArtist, which this package cannot import.
const musicBrainzArtistProvider = "musicbrainz:artist"

// albums are the person's MusicBrainz albums, by the artist id the person holds, else the one Wikidata gives; a
// failure only leaves them out.
func (p Profiling) albums(ctx context.Context, personID int64, qid string) []media.KnownFor {
	if p.Albums == nil {
		return nil
	}
	artist, found, err := p.People.ExternalIDFor(ctx, personID, musicBrainzArtistProvider)
	if err != nil {
		return nil
	}
	if !found && qid != "" {
		if artist, err = p.Albums.ArtistFor(ctx, qid); err != nil {
			return nil
		}
	}
	if artist == "" {
		return nil
	}
	albums, err := p.Albums.Albums(ctx, artist)
	if err != nil {
		return nil
	}
	return albums[:min(len(albums), maxKnownFor)]
}

// keep stores what TMDB adds to the person, filling only what is empty and writing nothing when there is nothing to
// fill: a page view must not queue three writes behind the library's own work. A Wikidata id may merge them with an artist.
func (p Profiling) keep(ctx context.Context, personID int64, remote tmdb.Person) {
	if qid := strings.ToUpper(strings.TrimSpace(remote.ExternalIDs.Wikidata)); qid != "" {
		if linked, found, err := p.People.ExternalIDFor(ctx, personID, library.ProviderWikidata); err != nil || !found || linked != qid {
			if survivor, err := p.People.LinkWikidata(ctx, personID, qid); err != nil || survivor != personID {
				return
			}
		}
	}
	person, err := p.People.Person(ctx, personID)
	if err != nil {
		return
	}
	if (person.Born.String == "" && remote.Birthday != "") || (person.Died.String == "" && remote.Deathday != "") {
		if err := p.People.BackfillDetails(ctx, personID, library.PersonIdentity{Name: person.Name, Born: remote.Birthday, Died: remote.Deathday}); err != nil {
			return
		}
	}
	if remote.Biography != "" && !hasBiography(person.FieldsJson.String) {
		_ = p.People.SetBiography(ctx, personID, remote.Biography)
	}
}

// hasBiography reports whether a person's fields already hold a biography, the one SetBiography would not replace.
func hasBiography(fieldsJSON string) bool {
	var fields struct {
		Biography string `json:"biography"`
	}
	return json.Unmarshal([]byte(fieldsJSON), &fields) == nil && fields.Biography != ""
}

// knownFor lists TMDB's titles, marking the library's series by TMDB id, else by title and first-aired year: a person
// is known for series the library has even where their credit in it is missing.
func (p Profiling) knownFor(ctx context.Context, personID, categoryID int64, remote tmdb.Person) []media.KnownFor {
	var tvIDs, movieIDs []int64
	var wantedKeys []string
	for _, list := range [][]tmdb.Credit{remote.CombinedCredits.Cast, remote.CombinedCredits.Crew} {
		for _, credit := range list {
			switch credit.MediaType {
			case "tv":
				tvIDs = append(tvIDs, credit.ID)
				wantedKeys = append(wantedKeys, titleKey(credit.Name))
			case "movie":
				movieIDs = append(movieIDs, credit.ID)
			}
		}
	}
	heldTV, err := p.Reader.HeldAmong(ctx, "tv", tmdb.KeySeries, tvIDs)
	if err != nil {
		heldTV = map[int64]int64{}
	}
	heldMovies, err := p.Reader.HeldAmong(ctx, "movie", tmdb.KeyMovie, movieIDs)
	if err != nil {
		heldMovies = map[int64]int64{}
	}
	held := heldTV
	if credits, err := p.People.Credits(ctx, personID, []int64{categoryID}); err == nil {
		workIDs := make([]int64, len(credits))
		for index, credit := range credits {
			workIDs[index] = credit.ID
		}
		idsOf, err := p.Reader.ProviderIDsOf(ctx, workIDs)
		if err != nil {
			idsOf = nil
		}
		for _, credit := range credits {
			ids := idsOf[credit.ID]
			if credit.MediaType == "movie" {
				if id, ok := parseID(ids[tmdb.KeyMovie]); ok {
					heldMovies[id] = credit.ID
				}
			} else if id, ok := parseID(ids[tmdb.KeySeries]); ok {
				held[id] = credit.ID
			}
		}
	}
	byTitle := p.byTitle(ctx, categoryID, wantedKeys)
	seen := map[string]bool{}
	tvYears := map[string][]int64{}
	var titles []media.KnownFor
	add := func(credit tmdb.Credit, role string) {
		kind := credit.MediaType
		key := kind + ":" + strconv.FormatInt(credit.ID, 10)
		if (kind != "tv" && kind != "movie") || seen[key] {
			return
		}
		seen[key] = true
		title, date := credit.Name, credit.FirstAirDate
		if kind == "tv" {
			year, _ := strconv.ParseInt(date[:min(4, len(date))], 10, 64)
			tvYears[titleKey(title)] = append(tvYears[titleKey(title)], year)
		}
		if kind == "movie" {
			title, date = credit.Title, credit.ReleaseDate
		}
		provider := tmdb.KeySeries
		if kind == "movie" {
			provider = tmdb.KeyMovie
		}
		entry := media.KnownFor{
			Provider: provider, ExternalID: strconv.FormatInt(credit.ID, 10), Kind: kind, Title: title,
			PosterURL: tmdb.ImageURL(credit.PosterPath), Role: role,
		}
		if len(date) >= 4 {
			entry.Year, _ = strconv.ParseInt(date[:4], 10, 64)
		}
		if kind == "movie" {
			if workID, ok := heldMovies[credit.ID]; ok {
				entry.WorkID = workID
			}
		}
		if kind == "tv" {
			if workID, ok := held[credit.ID]; ok {
				entry.WorkID = workID
			} else {
				for _, one := range byTitle[titleKey(title)] {
					if one.Year == 0 || entry.Year == 0 || max(one.Year-entry.Year, entry.Year-one.Year) <= 1 {
						entry.WorkID = one.WorkID
						break
					}
				}
			}
		}
		// What the library already holds is not something to discover.
		if entry.WorkID == 0 {
			titles = append(titles, entry)
		}
	}
	for _, credit := range remote.CombinedCredits.Cast {
		add(credit, credit.Character)
	}
	for _, credit := range remote.CombinedCredits.Crew {
		add(credit, credit.Job)
	}
	titles = append(titles, p.tvdbTitles(ctx, categoryID, remote, tvYears)...)
	slices.SortStableFunc(titles, func(a, b media.KnownFor) int { return int(b.Year - a.Year) })
	if len(titles) > maxKnownFor {
		titles = titles[:maxKnownFor]
	}
	return titles
}

// byTitle groups the library's series titles that fold to one of the wanted keys, from the category's titles read once
// per few seconds instead of folded afresh for every page.
func (p Profiling) byTitle(ctx context.Context, categoryID int64, wanted []string) map[string][]library.SeriesTitle {
	byTitle := map[string][]library.SeriesTitle{}
	titles, err := p.Reader.TitlesMatching(ctx, "tv", categoryID, titleKey, wanted)
	if err != nil {
		return byTitle
	}
	for _, one := range titles {
		byTitle[titleKey(one.Title)] = append(byTitle[titleKey(one.Title)], one)
	}
	return byTitle
}

// titleKey folds a title to its letters and digits, so "JEHES" and "Fubar!" are one.
func titleKey(title string) string { return titlekey.Fold(title, titlekey.Compact) }

// tvdbTitles are the series TheTVDB lists for the person that TMDB's list lacks and the library does not hold; a
// failure only leaves them out.
func (p Profiling) tvdbTitles(ctx context.Context, categoryID int64, remote tmdb.Person, tvYears map[string][]int64) []media.KnownFor {
	if p.TVDB == nil {
		return nil
	}
	credits, err := p.TVDB.PersonCredits(ctx, tvdb.PersonRef{IMDb: remote.ExternalIDs.IMDb, TMDB: remote.ID, Name: remote.Name})
	if err != nil || len(credits) == 0 {
		return nil
	}
	seriesIDs := make([]int64, len(credits))
	wanted := make([]string, len(credits))
	for index, credit := range credits {
		seriesIDs[index], wanted[index] = credit.SeriesID, titleKey(credit.Title)
	}
	held, err := p.Reader.HeldAmong(ctx, "tv", tvdbProvider, seriesIDs)
	if err != nil {
		held = map[int64]int64{}
	}
	byTitle := p.byTitle(ctx, categoryID, wanted)
	near := func(year int64, others []int64) bool {
		return slices.ContainsFunc(others, func(other int64) bool { return other == 0 || year == 0 || max(other-year, year-other) <= 1 })
	}
	seen := map[int64]bool{}
	var titles []media.KnownFor
	for _, credit := range credits {
		year := int64(credit.Year)
		key := titleKey(credit.Title)
		if credit.Title == "" || seen[credit.SeriesID] || near(year, tvYears[key]) {
			continue
		}
		if _, ok := held[credit.SeriesID]; ok {
			continue
		}
		if slices.ContainsFunc(byTitle[key], func(one library.SeriesTitle) bool { return near(year, []int64{one.Year}) }) {
			continue
		}
		seen[credit.SeriesID] = true
		titles = append(titles, media.KnownFor{
			Provider: tvdbProvider, ExternalID: strconv.FormatInt(credit.SeriesID, 10), Kind: "tv", Title: credit.Title, Year: year, Role: credit.Role,
		})
	}
	return titles
}
