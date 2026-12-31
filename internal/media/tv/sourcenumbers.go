package tv

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// tmdbDVDGroupType is TMDB's episode group type for a disc order.
const tmdbDVDGroupType = 3

// entryOrderPrefix marks the order of one anime registry entry, followed by the key of a title that names it.
const entryOrderPrefix = "anidb:"

// AnimeEntryPlace is where one anime registry entry sits in TheTVDB's aired order: its episode n is episode
// Offset+n of Season.
type AnimeEntryPlace struct {
	AniDB, AniList int64
	Season, Offset int
}

// AnimeEntry is one anime registry entry with the titles it is released under.
type AnimeEntry struct {
	AniList int64
	Titles  []string
}

// sourcePlace names the order a source's own numbers are stored under; "" for a source whose numbers no release carries.
func sourcePlace(source string) string {
	switch source {
	case sourceSkyhook:
		return basisAired
	case sourceTMDB, sourceTVmaze:
		return source
	}
	return ""
}

func (e *Episode) place(order string, at Key) {
	if e.Places == nil {
		e.Places = map[string]Key{}
	}
	e.Places[order] = at
}

// notePlaces notes a source's own number for each episode of the merged series; TMDB lists its episodes apart.
func notePlaces(into *Series, source Series) {
	if len(source.Sources) != 1 || sourcePlace(source.Sources[0]) == "" {
		return
	}
	episodes := source.Episodes
	if len(episodes) == 0 {
		episodes = source.TMDBEpisodes
	}
	var listed []otherPlace
	for _, episode := range episodes {
		listed = append(listed, otherPlace{Place: Key{episode.Season, episode.Number}, Title: episode.Title, Date: episode.AirDate})
	}
	addListedPlaces(into, sourcePlace(source.Sources[0]), listed)
}

// addListedPlaces notes where a list without shared ids puts each episode; a pairing open to doubt is left out.
func addListedPlaces(series *Series, order string, listed []otherPlace) {
	own := make([]otherPlace, len(series.Episodes))
	for at, episode := range series.Episodes {
		own[at] = otherPlace{Title: episode.Title, Date: episode.AirDate}
	}
	placeOf, weak := matchListed(own, listed)
	for at, place := range placeOf {
		if !weak[at] {
			series.Episodes[at].place(order, place)
		}
	}
}

// addOrderNumbers notes every other number a release or file may carry for each episode, so it is read without
// switching the series: TheTVDB's other orderings, the other sources' numbers, disc orders and anime registry entries.
func (s Service) addOrderNumbers(ctx context.Context, series *Series) {
	s.addTVDBOrders(ctx, series)
	if !slices.Contains(series.OrdersRead, basisPrefix+"dvd") {
		s.addDiscOrders(ctx, series)
	}
	for index := range series.Episodes {
		episode := &series.Episodes[index]
		for order, place := range episode.Places {
			// TheTVDB's own list outranks what a proxy of it said.
			if _, held := episode.Orders[order]; held || slices.Contains(series.OrdersRead, order) || place == (Key{episode.Season, episode.Number}) {
				continue
			}
			if episode.Orders == nil {
				episode.Orders = map[string]Key{}
			}
			episode.Orders[order] = place
		}
	}
	s.addEntryNumbers(ctx, series)
}

// addDiscOrders reads the DVD orders of TMDB and TVmaze, for a series TheTVDB gives none of.
func (s Service) addDiscOrders(ctx context.Context, series *Series) {
	var orders []string
	if _, reads := s.TMDB.(episodeGroups); reads && s.TMDB.Configured() {
		for _, group := range series.DiscGroups {
			orders = append(orders, tmdbBasisPrefix+group)
		}
	}
	if source, reads := s.TVmaze.(alternateLists); reads && series.IDs.TVmaze > 0 {
		lists, err := source.AlternateLists(ctx, series.IDs.TVmaze)
		if err != nil {
			s.warn(ProviderTVmaze, series.IDs.TVmaze, err)
		}
		for _, list := range lists {
			if list.DVDRelease {
				orders = append(orders, tvmazeBasisPrefix+strconv.FormatInt(list.ID, 10))
			}
		}
	}
	for _, order := range orders {
		if order == series.Basis {
			continue
		}
		listed, err := s.foreignList(ctx, order)
		if err != nil {
			s.warn(order, series.IDs.TVDB, err)
			continue
		}
		addListedPlaces(series, order, listed)
	}
}

// addEntryNumbers gives the episodes of a series split over several registry entries their number within each, under
// every title that names one entry alone; the id map counts in TheTVDB's aired order only.
func (s Service) addEntryNumbers(ctx context.Context, series *Series) {
	if s.AnimeEntries == nil || series.IDs.TVDB <= 0 || (series.Basis != "" && series.Basis != basisAired) {
		return
	}
	places := s.AnimeEntries(ctx, series.IDs.TVDB)
	if len(places) < 2 {
		return
	}
	slices.SortFunc(places, func(x, y AnimeEntryPlace) int {
		return cmp.Or(cmp.Compare(x.Season, y.Season), cmp.Compare(x.Offset, y.Offset))
	})
	// A title two entries answer to names neither, and the series' own title names the whole.
	holders := map[string]map[int]string{}
	for at, place := range places {
		for _, title := range s.entryTitles(ctx, series, place) {
			key := episodeKey(title)
			if key == "" || key == episodeKey(series.Title) {
				continue
			}
			if holders[key] == nil {
				holders[key] = map[int]string{}
			}
			holders[key][at] = title
		}
	}
	series.EntriesRead = true
	for _, key := range slices.Sorted(maps.Keys(holders)) {
		if len(holders[key]) != 1 {
			continue
		}
		for at, title := range holders[key] {
			numberEntry(series, places, at, key)
			if title != series.Title && !slices.Contains(series.Aliases, title) {
				series.Aliases = append(series.Aliases, title)
			}
		}
	}
}

// numberEntry numbers the episodes of one entry, which runs from its offset to the next entry's in the same season.
func numberEntry(series *Series, places []AnimeEntryPlace, at int, key string) {
	entry := places[at]
	end := 0
	for _, next := range places[at+1:] {
		if next.Season == entry.Season && next.Offset > entry.Offset {
			end = next.Offset
			break
		}
	}
	for index := range series.Episodes {
		episode := &series.Episodes[index]
		if episode.Season != entry.Season || episode.Number <= entry.Offset || end > 0 && episode.Number > end {
			continue
		}
		if episode.Orders == nil {
			episode.Orders = map[string]Key{}
		}
		episode.Orders[entryOrderPrefix+key] = Key{1, episode.Number - entry.Offset}
	}
}

// entryTitles are one entry's titles: AniList's as fetched, and AniDB's own for a later part when a client name is stored.
func (s Service) entryTitles(ctx context.Context, series *Series, place AnimeEntryPlace) []string {
	var titles []string
	for _, entry := range series.Entries {
		if place.AniList != 0 && entry.AniList == place.AniList {
			titles = append(titles, entry.Titles...)
		}
	}
	later := place.Season > 1 || place.Offset > 0
	if later && place.AniDB != 0 && s.AniDB != nil && s.AniDB.Configured() {
		anime, err := s.AniDB.Anime(ctx, place.AniDB)
		if err != nil {
			s.warn(ProviderAniDB, place.AniDB, err)
		} else if anime.Title != "" {
			titles = append(titles, anime.Title)
		}
	}
	return titles
}

// entryOrder is the title key of an anime entry's order; false for any other order.
func entryOrder(order string) (string, bool) {
	return strings.CutPrefix(order, entryOrderPrefix)
}
