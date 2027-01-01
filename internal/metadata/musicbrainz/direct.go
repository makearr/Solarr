package musicbrainz

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

// DirectName is the ADR-13 provider bucket for musicbrainz.org itself -- the
// fallback ADR-29 says the proxy must be able to fail over to, never optional.
const DirectName = "musicbrainz"

// BrainzMashName is the ADR-13 provider bucket for the BrainzMash community pool.
const BrainzMashName = "brainzmash"

// direct talks to musicbrainz.org/ws/2 (ADR-29): one request per second, meant
// literally, enforced by the shared httpx.Limiter the caller configures the
// client with, not by anything in this package.
type direct struct {
	client  *httpx.Client
	baseURL string
	name    string
}

// NewDirect builds the direct source. client's Provider must be DirectName.
func NewDirect(client *httpx.Client, baseURL string) Source {
	return direct{client: client, baseURL: baseURL, name: DirectName}
}

// NewBrainzMash builds the BrainzMash source: a read-only ws/2 mirror pool, so it is
// the direct client under its own bucket. client's Provider must be BrainzMashName.
func NewBrainzMash(client *httpx.Client, baseURL string) Source {
	return direct{client: client, baseURL: baseURL, name: BrainzMashName}
}

func (d direct) Name() string { return d.name }

// An empty releaseMBID answers the release group alone (a zero Release, no
// error), the same as proxy.Album -- see its own doc comment for why.
func (d direct) Album(ctx context.Context, releaseGroupMBID, releaseMBID string) (ReleaseGroup, Release, error) {
	rg, err := d.releaseGroup(ctx, releaseGroupMBID)
	if err != nil {
		return ReleaseGroup{}, Release{}, err
	}
	if releaseMBID == "" {
		return rg, Release{}, nil
	}
	release, err := d.release(ctx, releaseMBID)
	if err != nil {
		return ReleaseGroup{}, Release{}, err
	}
	return rg, release, nil
}

// directRelation is the "relations" shape both the release-group and artist
// lookups share (inc=url-rels), used only to find the "wikidata" one.
type directRelation struct {
	Type string `json:"type"`
	URL  struct {
		Resource string `json:"resource"`
	} `json:"url"`
}

// wikidataQIDFromRelations finds the "wikidata" URL relation, if any -- the
// same extraction Artist and releaseGroup both need.
func wikidataQIDFromRelations(relations []directRelation) string {
	for _, relation := range relations {
		if relation.Type == "wikidata" {
			return wikidataQID(relation.URL.Resource)
		}
	}
	return ""
}

// directReleaseGroup is musicbrainz.org's release-group JSON with inc=artist-credits+genres+tags+ratings+aliases+url-rels, which ArtistCredit, Genres, Tags, Rating, Aliases and WikidataQID need.
type directReleaseGroup struct {
	ID               string   `json:"id"`
	Title            string   `json:"title"`
	PrimaryType      string   `json:"primary-type"`
	SecondaryTypes   []string `json:"secondary-types"`
	FirstReleaseDate string   `json:"first-release-date"`
	Disambiguation   string   `json:"disambiguation"`
	ArtistCredit     []struct {
		Name   string `json:"name"`
		Artist struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"artist"`
	} `json:"artist-credit"`
	Genres []struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	} `json:"genres"`
	Tags []struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	} `json:"tags"`
	Aliases []struct {
		Name string `json:"name"`
	} `json:"aliases"`
	Rating struct {
		Value      *float64 `json:"value"`
		VotesCount int      `json:"votes-count"`
	} `json:"rating"`
	Relations []directRelation `json:"relations"`
}

func (d direct) releaseGroup(ctx context.Context, mbid string) (ReleaseGroup, error) {
	var parsed directReleaseGroup
	escaped := url.PathEscape(mbid) // an id from a file tag is not trusted to be a bare MBID
	url := fmt.Sprintf("%s/release-group/%s?fmt=json&inc=artist-credits+genres+tags+ratings+aliases+url-rels", d.baseURL, escaped)
	if err := getJSON(ctx, d.client, url, &parsed); err != nil {
		return ReleaseGroup{}, fmt.Errorf("musicbrainz: release-group %s: %w", mbid, err)
	}

	credits := make([]ArtistCredit, len(parsed.ArtistCredit))
	for i, credit := range parsed.ArtistCredit {
		credits[i] = ArtistCredit{MBID: credit.Artist.ID, Name: credit.Name, ArtistName: credit.Artist.Name}
	}
	genres := make([]Genre, len(parsed.Genres))
	for i, genre := range parsed.Genres {
		genres[i] = Genre{Name: genre.Name, Count: genre.Count}
	}

	tags := make([]Genre, len(parsed.Tags))
	for i, tag := range parsed.Tags {
		tags[i] = Genre{Name: tag.Name, Count: tag.Count}
	}
	aliases := make([]string, 0, len(parsed.Aliases))
	for _, alias := range parsed.Aliases {
		if alias.Name != "" {
			aliases = append(aliases, alias.Name)
		}
	}

	return ReleaseGroup{
		MBID: parsed.ID, Title: parsed.Title,
		PrimaryType: parsed.PrimaryType, SecondaryTypes: parsed.SecondaryTypes, FirstReleaseDate: parsed.FirstReleaseDate,
		Disambiguation: parsed.Disambiguation,
		ArtistCredit:   credits, Genres: genres, Tags: tags, Aliases: aliases, Rating: ratingOf(parsed.Rating.Value, parsed.Rating.VotesCount),
		WikidataQID: wikidataQIDFromRelations(parsed.Relations),
	}, nil
}

// directArtist is musicbrainz.org's artist JSON with inc=url-rels.
type directArtist struct {
	Genres []struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	} `json:"genres"`
	ID             string `json:"id"`
	Name           string `json:"name"`
	SortName       string `json:"sort-name"`
	Disambiguation string `json:"disambiguation"`
	Type           string `json:"type"`
	Gender         string `json:"gender"`
	Country        string `json:"country"`
	Area           struct {
		Name string `json:"name"`
	} `json:"area"`
	BeginArea struct {
		Name string `json:"name"`
	} `json:"begin-area"`
	LifeSpan struct {
		Begin string `json:"begin"`
		End   string `json:"end"`
	} `json:"life-span"`
	Relations []directRelation `json:"relations"`
	Aliases   []struct {
		Name    string `json:"name"`
		Locale  string `json:"locale"`
		Type    string `json:"type"`
		Primary bool   `json:"primary"`
	} `json:"aliases"`
}

// Artist implements ArtistLookup: full artist detail, including the Wikidata
// QID a real biography needs (ADR-8) -- MusicBrainz's own "wikidata" URL
// relation, not a separate lookup.
func (d direct) Artist(ctx context.Context, mbid string) (Artist, error) {
	var parsed directArtist
	escaped := url.PathEscape(mbid) // an id from a file tag is not trusted to be a bare MBID
	url := fmt.Sprintf("%s/artist/%s?fmt=json&inc=url-rels+aliases+genres", d.baseURL, escaped)
	if err := getJSON(ctx, d.client, url, &parsed); err != nil {
		return Artist{}, fmt.Errorf("musicbrainz: artist %s: %w", mbid, err)
	}

	aliases := make([]string, 0, len(parsed.Aliases))
	var localised []LocalisedName
	for _, alias := range parsed.Aliases {
		aliases = append(aliases, alias.Name)
		if alias.Locale != "" {
			localised = append(localised, LocalisedName{Name: alias.Name, Locale: alias.Locale, Type: alias.Type, Primary: alias.Primary})
		}
	}
	genres := make([]Genre, len(parsed.Genres))
	for i, genre := range parsed.Genres {
		genres[i] = Genre{Name: genre.Name, Count: genre.Count}
	}
	return Artist{
		MBID: parsed.ID, Name: parsed.Name, SortName: parsed.SortName, Aliases: aliases, Localised: localised, Genres: genres,
		Disambiguation: parsed.Disambiguation, Type: parsed.Type, Gender: parsed.Gender,
		Country: parsed.Country, Area: parsed.Area.Name, BeginArea: parsed.BeginArea.Name,
		Born: parsed.LifeSpan.Begin, Died: parsed.LifeSpan.End,
		WikidataQID: wikidataQIDFromRelations(parsed.Relations),
	}, nil
}

// wikidataQID is the last part of "https://www.wikidata.org/wiki/Q1", the only shape MusicBrainz's wikidata relation uses.
func wikidataQID(resource string) string {
	_, qid, found := strings.Cut(resource, "/wiki/")
	if !found {
		return ""
	}
	return qid
}

// directSearchResponse is musicbrainz.org's release-group search JSON
// (`/release-group/?query=...`) -- verified against a real live response.
type directSearchResponse struct {
	ReleaseGroups []directSearchReleaseGroup `json:"release-groups"`
}

type directSearchReleaseGroup struct {
	directBrowseReleaseGroup
	ArtistCredit []struct {
		Name   string `json:"name"`
		Artist struct {
			Name string `json:"name"`
		} `json:"artist"`
	} `json:"artist-credit"`
}

// SearchReleaseGroups implements Searcher against musicbrainz.org's Lucene search
// endpoint, scoped to artist and release-group (album) title -- the two fields a
// caller with no MBID at all can actually claim to know (section 10.2).
func (d direct) SearchReleaseGroups(ctx context.Context, artist, title string, limit int) ([]ReleaseGroupMatch, error) {
	query := releaseGroupQuery(artist, title)
	matches, err := d.searchReleaseGroups(ctx, query, limit)
	if err != nil {
		return nil, fmt.Errorf("musicbrainz: search release-group %q/%q: %w", artist, title, err)
	}
	return matches, nil
}

// releaseGroupQuery is the Lucene query for an album by title; an artist narrows it, and none (a compilation) leaves it out.
// artist is the credited name, artistname the artist's own: an album may be credited to an older stage name.
func releaseGroupQuery(artist, title string) string {
	if artist == "" {
		return "releasegroup:" + luceneQuoted(title)
	}
	return fmt.Sprintf(`(artist:%s OR artistname:%s) AND releasegroup:%s`, luceneQuoted(artist), luceneQuoted(artist), luceneQuoted(title))
}

// directArtistSearchResponse is ws/2's artist search JSON: artists carry a score but no relations, so a chosen result still needs Artist() for its Wikidata QID.
type directArtistSearchResponse struct {
	Artists []struct {
		directArtist
		Score int `json:"score"`
	} `json:"artists"`
}

// SearchArtists implements ArtistSearcher: MusicBrainz's Lucene search over
// the artist document, for someone adding an artist the library has never
// seen. Results come back in MusicBrainz's own relevance order, which is kept.
func (d direct) SearchArtists(ctx context.Context, query string, limit int) ([]ArtistMatch, error) {
	requestURL := fmt.Sprintf("%s/artist/?query=%s&fmt=json&limit=%d",
		d.baseURL, url.QueryEscape(luceneEscaped(query)), limit)

	var parsed directArtistSearchResponse
	if err := getJSON(ctx, d.client, requestURL, &parsed); err != nil {
		return nil, fmt.Errorf("musicbrainz: search artist %q: %w", query, err)
	}

	matches := make([]ArtistMatch, len(parsed.Artists))
	for i, a := range parsed.Artists {
		matches[i] = ArtistMatch{
			Artist: Artist{
				MBID: a.ID, Name: a.Name, SortName: a.SortName,
				Disambiguation: a.Disambiguation, Type: a.Type, Gender: a.Gender,
				Country: a.Country, Area: a.Area.Name, BeginArea: a.BeginArea.Name,
				Born: a.LifeSpan.Begin, Died: a.LifeSpan.End,
			},
			Score: a.Score,
		}
	}
	return matches, nil
}

// SearchReleaseGroupsByQuery is QuerySearcher's free-text Lucene search over the release group document (todo 4.17), since a Discover box has nothing to split a raw string into.
func (d direct) SearchReleaseGroupsByQuery(ctx context.Context, query string, limit int) ([]ReleaseGroupMatch, error) {
	matches, err := d.searchReleaseGroups(ctx, luceneEscaped(query), limit)
	if err != nil {
		return nil, fmt.Errorf("musicbrainz: search release-group %q: %w", query, err)
	}
	return matches, nil
}

// searchReleaseGroups is both search methods' shared request/parse -- only
// the Lucene query string itself differs between a fielded and a free-text
// search.
func (d direct) searchReleaseGroups(ctx context.Context, luceneQuery string, limit int) ([]ReleaseGroupMatch, error) {
	requestURL := fmt.Sprintf("%s/release-group/?query=%s&fmt=json&limit=%d",
		d.baseURL, url.QueryEscape(luceneQuery), limit)

	var parsed directSearchResponse
	if err := getJSON(ctx, d.client, requestURL, &parsed); err != nil {
		return nil, err
	}

	matches := make([]ReleaseGroupMatch, len(parsed.ReleaseGroups))
	for i, rg := range parsed.ReleaseGroups {
		var creditNames, artistNames []string
		for _, credit := range rg.ArtistCredit {
			creditNames = append(creditNames, credit.Name)
			artistNames = append(artistNames, credit.Artist.Name)
		}
		matches[i] = ReleaseGroupMatch{
			ReleaseGroup: rg.group(),
			ArtistCredit: strings.Join(creditNames, " & "),
			ArtistNames:  strings.Join(artistNames, " & "),
		}
	}
	return matches, nil
}

// directReleaseSearchResponse is ws/2's release search JSON: each release carries its release group and credit.
type directReleaseSearchResponse struct {
	Releases []struct {
		ReleaseGroup directSearchReleaseGroup `json:"release-group"`
		ArtistCredit []struct {
			Name   string `json:"name"`
			Artist struct {
				Name string `json:"name"`
			} `json:"artist"`
		} `json:"artist-credit"`
	} `json:"releases"`
}

// SearchReleases implements ReleaseSearcher: the barcode when there is one, else the catalogue number.
func (d direct) SearchReleases(ctx context.Context, query ReleaseQuery, limit int) ([]ReleaseGroupMatch, error) {
	var lucene string
	switch {
	case query.Barcode != "":
		lucene = "barcode:" + luceneQuoted(query.Barcode)
	case query.CatalogNumber != "":
		lucene = "catno:" + luceneQuoted(query.CatalogNumber)
	default:
		return nil, nil
	}
	requestURL := fmt.Sprintf("%s/release/?query=%s&fmt=json&limit=%d", d.baseURL, url.QueryEscape(lucene), limit)
	var parsed directReleaseSearchResponse
	if err := getJSON(ctx, d.client, requestURL, &parsed); err != nil {
		return nil, fmt.Errorf("musicbrainz: search releases %+v: %w", query, err)
	}
	var matches []ReleaseGroupMatch
	seen := map[string]bool{}
	for _, release := range parsed.Releases {
		group := release.ReleaseGroup
		if group.ID == "" || seen[group.ID] {
			continue
		}
		seen[group.ID] = true
		var creditNames, artistNames []string
		for _, credit := range release.ArtistCredit {
			creditNames = append(creditNames, credit.Name)
			artistNames = append(artistNames, credit.Artist.Name)
		}
		matches = append(matches, ReleaseGroupMatch{
			ReleaseGroup: group.group(),
			ArtistCredit: strings.Join(creditNames, " & "),
			ArtistNames:  strings.Join(artistNames, " & "),
		})
	}
	return matches, nil
}

// directRecordingSearchResponse is ws/2's recording search JSON, verified live 2026-09-17.
type directRecordingSearchResponse struct {
	Count      int               `json:"count"`
	Recordings []directRecording `json:"recordings"`
}

// directRecording is one recording as both the search and the lookup (inc=releases+release-groups) answer it.
type directRecording struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Length       *int64 `json:"length"`
	ArtistCredit []struct {
		Name       string `json:"name"`
		JoinPhrase string `json:"joinphrase"`
	} `json:"artist-credit"`
	Releases []directRecordingRelease `json:"releases"`
}

// directRecordingRelease is one release a recording is on, with who that release credits.
type directRecordingRelease struct {
	Date         string                   `json:"date"`
	ReleaseGroup directSearchReleaseGroup `json:"release-group"`
	ArtistCredit []struct {
		Name   string `json:"name"`
		Artist struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"artist"`
	} `json:"artist-credit"`
}

// toMatch keeps each release group once, dated by the earliest of its releases carrying this recording:
// a group's own first date is its original's, and a 2020 reissue's bonus demo is not from 2000.
func (recording directRecording) toMatch() RecordingMatch {
	var credit strings.Builder
	for _, name := range recording.ArtistCredit {
		credit.WriteString(name.Name + name.JoinPhrase)
	}
	match := RecordingMatch{
		RecordingMBID: recording.ID, Title: recording.Title, ArtistCredit: credit.String(),
		DurationMs: firstNonNil(recording.Length),
	}
	index := make(map[string]int)
	for _, release := range recording.Releases {
		rg := release.ReleaseGroup
		if rg.ID == "" {
			continue
		}
		at, seen := index[rg.ID]
		if !seen {
			index[rg.ID] = len(match.ReleaseGroups)
			group := rg.group()
			group.FirstReleaseDate = release.Date
			for _, credit := range release.ArtistCredit {
				group.ArtistCredit = append(group.ArtistCredit, ArtistCredit{MBID: credit.Artist.ID, Name: credit.Name, ArtistName: credit.Artist.Name})
			}
			match.ReleaseGroups = append(match.ReleaseGroups, group)
			continue
		}
		if dated := &match.ReleaseGroups[at]; release.Date != "" && (dated.FirstReleaseDate == "" || release.Date < dated.FirstReleaseDate) {
			dated.FirstReleaseDate = release.Date
		}
	}
	return match
}

// SearchRecordingReleaseGroups implements RecordingSearcher; an empty artist searches the title alone.
func (d direct) SearchRecordingReleaseGroups(ctx context.Context, artist, title string, limit int) ([]RecordingMatch, error) {
	return d.searchRecordings(ctx, artist, title, "", limit)
}

// SearchVideoRecordings implements VideoRecordingSearcher: the same search narrowed to recordings flagged video.
func (d direct) SearchVideoRecordings(ctx context.Context, artist, title string, limit int) ([]RecordingMatch, error) {
	return d.searchRecordings(ctx, artist, title, " AND video:true", limit)
}

func (d direct) searchRecordings(ctx context.Context, artist, title, narrowing string, limit int) ([]RecordingMatch, error) {
	query := "recording:" + luceneQuoted(title)
	if artist != "" {
		query += " AND artist:" + luceneQuoted(artist)
	}
	matches, err := d.recordingSearch(ctx, query+narrowing, limit)
	if err != nil {
		return nil, fmt.Errorf("musicbrainz: search recording %q/%q: %w", artist, title, err)
	}
	return matches, nil
}

func (d direct) recordingSearch(ctx context.Context, query string, limit int) ([]RecordingMatch, error) {
	requestURL := fmt.Sprintf("%s/recording/?query=%s&fmt=json&limit=%d", d.baseURL, url.QueryEscape(query), limit)
	var parsed directRecordingSearchResponse
	if err := getJSON(ctx, d.client, requestURL, &parsed); err != nil {
		return nil, err
	}
	matches := make([]RecordingMatch, len(parsed.Recordings))
	for i, recording := range parsed.Recordings {
		matches[i] = recording.toMatch()
	}
	return matches, nil
}

// isrcRecordings bounds the recordings read for one code, which names one in all but mistaken entries.
const isrcRecordings = 25

// ISRC implements ISRCLookup by the recording search: the /isrc resource answers no release groups.
func (d direct) ISRC(ctx context.Context, isrc string) ([]RecordingMatch, error) {
	matches, err := d.recordingSearch(ctx, "isrc:"+isrc, isrcRecordings)
	if err != nil {
		return nil, fmt.Errorf("musicbrainz: isrc %s: %w", isrc, err)
	}
	matches = slices.DeleteFunc(matches, func(match RecordingMatch) bool { return len(match.ReleaseGroups) == 0 })
	if len(matches) == 0 {
		// Not an answer: the next source is asked.
		return nil, errNoISRC
	}
	return matches, nil
}

// artistVideoPages bounds each of the two lists an artist's videos are read from.
const artistVideoPages = 5

// videoFormats are the substrings of a medium format that holds film; DVD-Audio is sound.
var videoFormats = []string{"dvd", "blu-ray", "vhs", "laserdisc", "vcd", "umd", "videotape"}

func isVideoFormat(format string) bool {
	format = strings.ToLower(format)
	return !strings.Contains(format, "audio") && slices.ContainsFunc(videoFormats, func(video string) bool { return strings.Contains(format, video) })
}

// directLiveReleases is the release browse of an artist's live releases with their media.
type directLiveReleases struct {
	ReleaseCount int `json:"release-count"`
	Releases     []struct {
		ReleaseGroup directBrowseReleaseGroup `json:"release-group"`
		Media        []directMedium           `json:"media"`
	} `json:"releases"`
}

type directMedium struct {
	Format string `json:"format"`
}

// ArtistVideos implements ArtistVideoLister: recordings searched by artist id and flagged video, and the live release
// groups with a release on a video medium (DVD, Blu-ray, VHS), each group once.
func (d direct) ArtistVideos(ctx context.Context, artistMBID string) (VideoCatalogue, error) {
	var catalogue VideoCatalogue
	query := url.QueryEscape("arid:" + artistMBID + " AND video:true")
	for page := range artistVideoPages {
		offset := page * artistReleaseGroupsPageSize
		var parsed directRecordingSearchResponse
		requestURL := fmt.Sprintf("%s/recording/?query=%s&fmt=json&limit=%d&offset=%d", d.baseURL, query, artistReleaseGroupsPageSize, offset)
		if err := getJSON(ctx, d.client, requestURL, &parsed); err != nil {
			return VideoCatalogue{}, fmt.Errorf("musicbrainz: video recordings of %s: %w", artistMBID, err)
		}
		for _, recording := range parsed.Recordings {
			catalogue.Recordings = append(catalogue.Recordings, recording.toMatch())
		}
		if len(parsed.Recordings) < artistReleaseGroupsPageSize || offset+len(parsed.Recordings) >= parsed.Count {
			break
		}
	}
	seen := map[string]bool{}
	for page := range artistVideoPages {
		offset := page * artistReleaseGroupsPageSize
		var parsed directLiveReleases
		requestURL := fmt.Sprintf("%s/release?artist=%s&type=live&inc=release-groups+media&limit=%d&offset=%d&fmt=json",
			d.baseURL, url.QueryEscape(artistMBID), artistReleaseGroupsPageSize, offset)
		if err := getJSON(ctx, d.client, requestURL, &parsed); err != nil {
			return VideoCatalogue{}, fmt.Errorf("musicbrainz: live releases of %s: %w", artistMBID, err)
		}
		for _, release := range parsed.Releases {
			group := release.ReleaseGroup
			if group.ID == "" || seen[group.ID] || !slices.ContainsFunc(release.Media, func(medium directMedium) bool { return isVideoFormat(medium.Format) }) {
				continue
			}
			seen[group.ID] = true
			catalogue.Concerts = append(catalogue.Concerts, group.group())
		}
		if len(parsed.Releases) < artistReleaseGroupsPageSize || offset+len(parsed.Releases) >= parsed.ReleaseCount {
			break
		}
	}
	return catalogue, nil
}

// recordingReleasePages bounds the releases read for one recording: a hit is on hundreds of
// compilations, and a lookup lists only 25 of them -- the studio album not always among them.
const recordingReleasePages = 3

// Recording implements RecordingLookup: the recording itself, then every release it is on by browse.
func (d direct) Recording(ctx context.Context, mbid string) (RecordingMatch, error) {
	var recording directRecording
	if err := getJSON(ctx, d.client, fmt.Sprintf("%s/recording/%s?inc=artist-credits&fmt=json", d.baseURL, url.PathEscape(mbid)), &recording); err != nil {
		return RecordingMatch{}, fmt.Errorf("musicbrainz: recording %s: %w", mbid, err)
	}
	for page := range recordingReleasePages {
		var parsed struct {
			Count    int                      `json:"release-count"`
			Releases []directRecordingRelease `json:"releases"`
		}
		requestURL := fmt.Sprintf("%s/release?recording=%s&inc=release-groups+artist-credits&limit=%d&offset=%d&fmt=json",
			d.baseURL, url.QueryEscape(mbid), directReleaseBrowseLimit, page*directReleaseBrowseLimit)
		if err := getJSON(ctx, d.client, requestURL, &parsed); err != nil {
			return RecordingMatch{}, fmt.Errorf("musicbrainz: releases of recording %s: %w", mbid, err)
		}
		recording.Releases = append(recording.Releases, parsed.Releases...)
		if len(parsed.Releases) < directReleaseBrowseLimit || len(recording.Releases) >= parsed.Count {
			break
		}
	}
	return recording.toMatch(), nil
}

// directBrowseResponse is musicbrainz.org's release-group browse JSON, which differs from search by name only and also reports the total so paging can stop early.
type directBrowseResponse struct {
	ReleaseGroupCount int                        `json:"release-group-count"`
	ReleaseGroups     []directBrowseReleaseGroup `json:"release-groups"`
}

type directBrowseReleaseGroup struct {
	ID               string   `json:"id"`
	Title            string   `json:"title"`
	PrimaryType      string   `json:"primary-type"`
	SecondaryTypes   []string `json:"secondary-types"`
	FirstReleaseDate string   `json:"first-release-date"`
}

func (rg directBrowseReleaseGroup) group() ReleaseGroup {
	return ReleaseGroup{MBID: rg.ID, Title: rg.Title, PrimaryType: rg.PrimaryType, SecondaryTypes: rg.SecondaryTypes, FirstReleaseDate: rg.FirstReleaseDate}
}

// artistReleaseGroupsPageSize is musicbrainz.org's own per-request maximum.
const artistReleaseGroupsPageSize = 100

// artistReleaseGroupsMaxPages bounds a pathological discography (a
// various-artists series, or a prolific bootleg-heavy artist, can run into
// the thousands) rather than looping against a real API without a ceiling.
const artistReleaseGroupsMaxPages = 20

// DiscographyCap is how many release groups a discography is read up to; one that long may be cut off.
const DiscographyCap = artistReleaseGroupsMaxPages * artistReleaseGroupsPageSize

// ArtistReleaseGroups implements Discography by browsing musicbrainz.org's
// release-group endpoint (website-default: no bootleg-only groups, unless the library asks for them) until a page
// comes back short or the reported total is reached.
func (d direct) ArtistReleaseGroups(ctx context.Context, artistMBID string) ([]ReleaseGroup, error) {
	var all []ReleaseGroup
	for page := 0; page < artistReleaseGroupsMaxPages; page++ {
		offset := page * artistReleaseGroupsPageSize
		status := "&release-group-status=website-default"
		if IncludesBootlegOnlyGroups(ctx) {
			status = ""
		}
		requestURL := fmt.Sprintf("%s/release-group?artist=%s%s&limit=%d&offset=%d&fmt=json",
			d.baseURL, url.QueryEscape(artistMBID), status, artistReleaseGroupsPageSize, offset)

		var parsed directBrowseResponse
		if err := getJSON(ctx, d.client, requestURL, &parsed); err != nil {
			return nil, fmt.Errorf("musicbrainz: artist release groups %s: %w", artistMBID, err)
		}
		for _, rg := range parsed.ReleaseGroups {
			all = append(all, rg.group())
		}
		if len(parsed.ReleaseGroups) < artistReleaseGroupsPageSize ||
			offset+len(parsed.ReleaseGroups) >= parsed.ReleaseGroupCount {
			break
		}
	}
	return all, nil
}

// ArtistReleaseGroupsByStatus implements StatusDiscography by the release browse, which the release-group browse
// cannot narrow by status; each group once, bounded like the discography itself.
func (d direct) ArtistReleaseGroupsByStatus(ctx context.Context, artistMBID, status string) ([]ReleaseGroup, error) {
	var all []ReleaseGroup
	seen := map[string]bool{}
	for page := range artistReleaseGroupsMaxPages {
		offset := page * artistReleaseGroupsPageSize
		requestURL := fmt.Sprintf("%s/release?artist=%s&status=%s&inc=release-groups&limit=%d&offset=%d&fmt=json",
			d.baseURL, url.QueryEscape(artistMBID), url.QueryEscape(status), artistReleaseGroupsPageSize, offset)
		var parsed directLiveReleases
		if err := getJSON(ctx, d.client, requestURL, &parsed); err != nil {
			return nil, fmt.Errorf("musicbrainz: %s releases of %s: %w", status, artistMBID, err)
		}
		for _, release := range parsed.Releases {
			if group := release.ReleaseGroup; group.ID != "" && !seen[group.ID] {
				seen[group.ID] = true
				all = append(all, group.group())
			}
		}
		if len(parsed.Releases) < artistReleaseGroupsPageSize || offset+len(parsed.Releases) >= parsed.ReleaseCount {
			break
		}
	}
	return all, nil
}

type directLabel struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	Country  string `json:"country"`
	LifeSpan struct {
		Begin string `json:"begin"`
		End   string `json:"end"`
	} `json:"life-span"`
	Aliases []struct {
		Name string `json:"name"`
	} `json:"aliases"`
}

// Label implements LabelLookup.
func (d direct) Label(ctx context.Context, mbid string) (Label, error) {
	var parsed directLabel
	if err := getJSON(ctx, d.client, fmt.Sprintf("%s/label/%s?fmt=json&inc=aliases", d.baseURL, url.PathEscape(mbid)), &parsed); err != nil {
		return Label{}, fmt.Errorf("musicbrainz: label %s: %w", mbid, err)
	}
	var aliases []string
	for _, alias := range parsed.Aliases {
		aliases = append(aliases, alias.Name)
	}
	return Label{
		Aliases: aliases, MBID: parsed.ID, Name: parsed.Name, Type: parsed.Type, Country: parsed.Country,
		Founded: parsed.LifeSpan.Begin, Defunct: parsed.LifeSpan.End,
	}, nil
}

// directSeriesRelations is a release group's JSON with inc=series-rels: its "part of" relations to series.
type directSeriesRelations struct {
	Relations []struct {
		Type       string `json:"type"`
		TargetType string `json:"target-type"`
		Series     struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"series"`
	} `json:"relations"`
}

// ReleaseGroupSeries implements SeriesLookup: one request, so it is asked only of albums a pass picked.
func (d direct) ReleaseGroupSeries(ctx context.Context, releaseGroupMBID string) ([]Series, error) {
	var parsed directSeriesRelations
	requestURL := fmt.Sprintf("%s/release-group/%s?fmt=json&inc=series-rels", d.baseURL, url.PathEscape(releaseGroupMBID))
	if err := getJSON(ctx, d.client, requestURL, &parsed); err != nil {
		return nil, fmt.Errorf("musicbrainz: series of release-group %s: %w", releaseGroupMBID, err)
	}
	series := []Series{}
	for _, relation := range parsed.Relations {
		if relation.TargetType != "series" || relation.Type != "part of" || relation.Series.ID == "" {
			continue
		}
		series = append(series, Series{MBID: relation.Series.ID, Name: relation.Series.Name, Type: relation.Series.Type})
	}
	return series, nil
}

type directLabelReleases struct {
	ReleaseCount int `json:"release-count"`
	Releases     []struct {
		ReleaseGroup directBrowseReleaseGroup `json:"release-group"`
	} `json:"releases"`
}

// LabelReleaseGroups implements LabelCatalogue: MusicBrainz browses releases by label, not release groups, so each
// release's group is taken once; paged like ArtistReleaseGroups and bounded the same way.
func (d direct) LabelReleaseGroups(ctx context.Context, labelMBID string) ([]ReleaseGroup, error) {
	var all []ReleaseGroup
	seen := map[string]bool{}
	for page := 0; page < artistReleaseGroupsMaxPages; page++ {
		offset := page * artistReleaseGroupsPageSize
		requestURL := fmt.Sprintf("%s/release?label=%s&inc=release-groups&limit=%d&offset=%d&fmt=json",
			d.baseURL, url.QueryEscape(labelMBID), artistReleaseGroupsPageSize, offset)
		var parsed directLabelReleases
		if err := getJSON(ctx, d.client, requestURL, &parsed); err != nil {
			return nil, fmt.Errorf("musicbrainz: label releases %s: %w", labelMBID, err)
		}
		for _, release := range parsed.Releases {
			rg := release.ReleaseGroup
			if rg.ID == "" || seen[rg.ID] {
				continue
			}
			seen[rg.ID] = true
			all = append(all, rg.group())
		}
		if len(parsed.Releases) < artistReleaseGroupsPageSize || offset+len(parsed.Releases) >= parsed.ReleaseCount {
			break
		}
	}
	return all, nil
}

// CollectionReleaseGroups implements CollectionCatalogue: a public collection's release groups, paged like a discography.
func (d direct) CollectionReleaseGroups(ctx context.Context, collectionMBID string) ([]ReleaseGroup, error) {
	var all []ReleaseGroup
	for page := 0; page < artistReleaseGroupsMaxPages; page++ {
		offset := page * artistReleaseGroupsPageSize
		requestURL := fmt.Sprintf("%s/release-group?collection=%s&limit=%d&offset=%d&fmt=json",
			d.baseURL, url.QueryEscape(collectionMBID), artistReleaseGroupsPageSize, offset)
		var parsed directBrowseResponse
		if err := getJSON(ctx, d.client, requestURL, &parsed); err != nil {
			return nil, fmt.Errorf("musicbrainz: collection %s: %w", collectionMBID, err)
		}
		for _, rg := range parsed.ReleaseGroups {
			all = append(all, rg.group())
		}
		if len(parsed.ReleaseGroups) < artistReleaseGroupsPageSize || offset+len(parsed.ReleaseGroups) >= parsed.ReleaseGroupCount {
			break
		}
	}
	return all, nil
}

// luceneQuoted wraps a value in double quotes for a MusicBrainz Lucene query,
// escaping the two characters that would otherwise break out of the quoted
// phrase or be read as Lucene operators.
func luceneQuoted(value string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value)
	return `"` + escaped + `"`
}

// luceneEscaped is what a person typed as plain words: "AC/DC" or "Who?" is a name, not a broken query.
func luceneEscaped(words string) string {
	return luceneSpecial.ReplaceAllString(words, `\$0`)
}

var luceneSpecial = regexp.MustCompile(`[+\-&|!(){}\[\]^"~*?:\\/]`)

// directRelease is musicbrainz.org's release JSON with inc=recordings+artist-credits+isrcs+labels+media.
// Field names are hyphenated -- MusicBrainz's own convention, not a typo.
type directRelease struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Date    string `json:"date"`
	Status  string `json:"status"`
	Country string `json:"country"`
	Barcode string `json:"barcode"`

	Disambiguation     string `json:"disambiguation"`
	Packaging          string `json:"packaging"`
	TextRepresentation struct {
		Language string `json:"language"`
		Script   string `json:"script"`
	} `json:"text-representation"`
	LabelInfo []struct {
		Label struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"label"`
		CatalogNumber string `json:"catalog-number"`
	} `json:"label-info"`
	Media []struct {
		Position int           `json:"position"`
		Format   string        `json:"format"`
		Title    string        `json:"title"`
		Pregap   *directTrack  `json:"pregap"`
		Tracks   []directTrack `json:"tracks"`
	} `json:"media"`
}

type directTrack struct {
	ArtistCredit []directCredit `json:"artist-credit"`
	Number       string         `json:"number"`
	Position     int            `json:"position"`
	Title        string         `json:"title"`
	Length       *int64         `json:"length"`
	Recording    struct {
		ID     string   `json:"id"`
		Title  string   `json:"title"`
		Length *int64   `json:"length"`
		ISRCs  []string `json:"isrcs"`
		Video  bool     `json:"video"`
	} `json:"recording"`
}

// videoMedia hold pictures: their tracks are nothing an audio album owes.
var videoMedia = []string{"DVD-Video", "VCD", "SVCD", "LaserDisc", "VHS"}

// videoOnly are the tracks of a release that are video, when it has audio besides: a release that is video through and
// through keeps its tracks owed.
func (parsed directRelease) videoOnly() func(format string, track directTrack) bool {
	isVideo := func(format string, track directTrack) bool {
		return track.Recording.Video || slices.Contains(videoMedia, format)
	}
	for _, medium := range parsed.Media {
		if slices.ContainsFunc(medium.Tracks, func(track directTrack) bool { return !isVideo(medium.Format, track) }) {
			return isVideo
		}
	}
	return func(string, directTrack) bool { return false }
}

func (track directTrack) toTrack(optional bool) Track {
	title := track.Title
	if title == "" {
		title = track.Recording.Title
	}
	return Track{
		Position: track.Position, Optional: optional, Number: track.Number, Title: title,
		DurationMs:    firstNonNil(track.Length, track.Recording.Length),
		RecordingMBID: track.Recording.ID,
		ArtistCredit:  creditsOf(track.ArtistCredit),
		ISRCs:         track.Recording.ISRCs,
	}
}

func (d direct) release(ctx context.Context, mbid string) (Release, error) {
	var parsed directRelease
	escaped := url.PathEscape(mbid) // an id from a file tag is not trusted to be a bare MBID
	url := fmt.Sprintf("%s/release/%s?fmt=json&inc=recordings+artist-credits+isrcs+labels+media", d.baseURL, escaped)
	if err := getJSON(ctx, d.client, url, &parsed); err != nil {
		return Release{}, fmt.Errorf("musicbrainz: release %s: %w", mbid, err)
	}
	return parsed.toRelease(), nil
}

// ReleaseGroupOf implements ReleaseGroupResolver.
func (d direct) ReleaseGroupOf(ctx context.Context, releaseMBID string) (string, error) {
	var parsed struct {
		ReleaseGroup struct {
			ID string `json:"id"`
		} `json:"release-group"`
	}
	escaped := url.PathEscape(releaseMBID) // an id from a file tag is not trusted to be a bare MBID
	url := fmt.Sprintf("%s/release/%s?fmt=json&inc=release-groups", d.baseURL, escaped)
	if err := getJSON(ctx, d.client, url, &parsed); err != nil {
		return "", fmt.Errorf("musicbrainz: release %s: %w", releaseMBID, err)
	}
	if parsed.ReleaseGroup.ID == "" {
		return "", fmt.Errorf("musicbrainz: release %s names no release group", releaseMBID)
	}
	return parsed.ReleaseGroup.ID, nil
}

// directReleaseBrowseLimit is the page size asked for; with tracklists included MusicBrainz sends
// at most 25 a page whatever is asked, so the pages are followed by offset.
const directReleaseBrowseLimit = 100

// directReleaseBrowseMax bounds the releases read for one group; a popular album has about a hundred.
const directReleaseBrowseMax = 200

// Releases implements ReleaseLister: every release of the group, tracklists included, page by page.
func (d direct) Releases(ctx context.Context, releaseGroupMBID string) ([]Release, error) {
	var releases []Release
	for len(releases) < directReleaseBrowseMax {
		var parsed struct {
			Count    int             `json:"release-count"`
			Releases []directRelease `json:"releases"`
		}
		requestURL := fmt.Sprintf("%s/release?release-group=%s&fmt=json&inc=recordings+artist-credits+isrcs+labels+media&limit=%d&offset=%d",
			d.baseURL, url.QueryEscape(releaseGroupMBID), directReleaseBrowseLimit, len(releases))
		if err := getJSON(ctx, d.client, requestURL, &parsed); err != nil {
			return nil, fmt.Errorf("musicbrainz: releases of %s: %w", releaseGroupMBID, err)
		}
		for _, one := range parsed.Releases {
			releases = append(releases, one.toRelease())
		}
		if len(parsed.Releases) == 0 || len(releases) >= parsed.Count {
			break
		}
	}
	return releases, nil
}

// directCredit is one artist-credit entry of a track.
type directCredit struct {
	Name   string `json:"name"`
	Artist struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"artist"`
}

func creditsOf(parsed []directCredit) []ArtistCredit {
	var out []ArtistCredit
	for _, one := range parsed {
		out = append(out, ArtistCredit{MBID: one.Artist.ID, Name: one.Name, ArtistName: one.Artist.Name})
	}
	return out
}

func (parsed directRelease) toRelease() Release {
	release := Release{
		MBID: parsed.ID, Title: parsed.Title, Status: strings.ToLower(parsed.Status),
		Date: parsed.Date, Country: parsed.Country, Barcode: parsed.Barcode,
		Disambiguation: parsed.Disambiguation, Packaging: parsed.Packaging,
		Language: parsed.TextRepresentation.Language, Script: parsed.TextRepresentation.Script,
	}
	if len(parsed.LabelInfo) > 0 {
		release.LabelName = parsed.LabelInfo[0].Label.Name
		release.LabelMBID = parsed.LabelInfo[0].Label.ID
		release.CatalogueNumber = parsed.LabelInfo[0].CatalogNumber
	}
	video := parsed.videoOnly()
	for _, medium := range parsed.Media {
		out := Medium{Position: medium.Position, Format: medium.Format, Title: medium.Title}
		if medium.Pregap != nil {
			pregap := medium.Pregap.toTrack(true)
			pregap.Position = 0
			out.Tracks = append(out.Tracks, pregap)
		}
		for _, track := range medium.Tracks {
			out.Tracks = append(out.Tracks, track.toTrack(video(medium.Format, track)))
		}
		release.Media = append(release.Media, out)
	}
	return release
}

// getJSON is the common request shape both sources use: GET, bounded read,
// decode. Shared rather than duplicated per source.
func getJSON(ctx context.Context, client *httpx.Client, url string, into any) error {
	response, err := client.Get(ctx, url)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()

	body, err := httpx.ReadLimited(response.Body, maxResponseBytes)
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if err := json.Unmarshal(body, into); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// maxResponseBytes bounds what one lookup can make this process read; the proxy sends every release of a group at once.
const maxResponseBytes = 16 << 20

func firstNonNil(values ...*int64) int64 {
	for _, v := range values {
		if v != nil {
			return *v
		}
	}
	return 0
}

// ratingOf is a release group's community rating; MusicBrainz sends no value while nobody has voted.
func ratingOf(value *float64, votes int) Rating {
	if value == nil {
		return Rating{}
	}
	return Rating{Value: *value, Votes: votes}
}
