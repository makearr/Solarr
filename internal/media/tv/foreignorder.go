package tv

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/metadata/tvmaze"
)

// Numbering bases of sources whose episodes share no id with TheTVDB's, matched by air date and title instead.
const (
	tmdbBasisPrefix   = ProviderTMDB + ":group:"
	tvmazeBasisPrefix = ProviderTVmaze + ":list:"
)

// ErrNumberingBlocked is a list that would give an unmatched episode's place away while it has a file.
var ErrNumberingBlocked = fmt.Errorf("tv: %w", media.ErrNumberingBlocked)

// episodeGroups is TMDB's own read of one alternative ordering.
type episodeGroups interface {
	EpisodeGroup(ctx context.Context, id string) (tmdb.EpisodeGroup, error)
}

// alternateLists is TVmaze's alternate orders.
type alternateLists interface {
	AlternateLists(ctx context.Context, id int64) ([]tvmaze.AlternateList, error)
	AlternateEpisodes(ctx context.Context, listID int64) ([]tvmaze.AlternateEpisode, error)
}

func foreignBasis(basis string) bool {
	return strings.HasPrefix(basis, tmdbBasisPrefix) || strings.HasPrefix(basis, tvmazeBasisPrefix)
}

// foreignChoices are the other sources' lists; a source that does not answer offers none, TheTVDB's still standing.
func (s Service) foreignChoices(ctx context.Context, ids map[string]string) []media.Choice {
	var choices []media.Choice
	if id, ok := ParseID(ids[ProviderTMDB]); ok && s.TMDB != nil && s.TMDB.Configured() {
		if _, reads := s.TMDB.(episodeGroups); reads {
			series, err := s.TMDB.Series(ctx, id)
			if err != nil {
				s.warn(ProviderTMDB, id, err)
			}
			for _, group := range series.EpisodeGroups.Results {
				choices = append(choices, media.Choice{Key: tmdbBasisPrefix + group.ID, Label: group.Name + " (TMDB)"})
			}
		}
	}
	if id, ok := ParseID(ids[ProviderTVmaze]); ok {
		if source, reads := s.TVmaze.(alternateLists); reads {
			lists, err := source.AlternateLists(ctx, id)
			if err != nil {
				s.warn(ProviderTVmaze, id, err)
			}
			for _, list := range lists {
				choices = append(choices, media.Choice{Key: tvmazeBasisPrefix + strconv.FormatInt(list.ID, 10), Label: listLabel(list) + " (TVmaze)"})
			}
		}
	}
	return choices
}

func listLabel(list tvmaze.AlternateList) string {
	var kinds []string
	for kind, set := range []bool{list.DVDRelease, list.VerbatimOrder, list.CountryPremiere, list.StreamingPremiere, list.BroadcastPremiere, list.LanguagePremiere} {
		if set {
			kinds = append(kinds, []string{"DVD release", "Verbatim order", "Country premiere", "Streaming premiere", "Broadcast premiere", "Language premiere"}[kind])
		}
	}
	label := strings.Join(kinds, ", ")
	if label == "" {
		label = "Alternate list " + strconv.FormatInt(list.ID, 10)
	}
	switch {
	case list.Network != nil:
		label += ", " + list.Network.Name
	case list.WebChannel != nil:
		label += ", " + list.WebChannel.Name
	}
	return label
}

// otherPlace is one place of another source's list, told apart by what it says of the episode.
type otherPlace struct {
	Place       Key
	Title, Date string
}

func (s Service) foreignList(ctx context.Context, basis string) ([]otherPlace, error) {
	if id, found := strings.CutPrefix(basis, tmdbBasisPrefix); found {
		source, reads := s.TMDB.(episodeGroups)
		if !reads {
			return nil, ErrNoOrderings
		}
		group, err := source.EpisodeGroup(ctx, id)
		if err != nil {
			return nil, err
		}
		return fromEpisodeGroup(group), nil
	}
	listID, ok := ParseID(strings.TrimPrefix(basis, tvmazeBasisPrefix))
	source, reads := s.TVmaze.(alternateLists)
	if !ok || !reads {
		return nil, ErrNoOrderings
	}
	places, err := source.AlternateEpisodes(ctx, listID)
	if err != nil {
		return nil, err
	}
	var out []otherPlace
	for _, place := range places {
		// A place made of several episodes cannot be one of ours.
		if place.Number == nil || len(place.Embedded.Episodes) != 1 {
			continue
		}
		own := place.Embedded.Episodes[0]
		out = append(out, otherPlace{Place: Key{place.Season, *place.Number}, Title: own.Name, Date: own.Airdate})
	}
	return out, nil
}

// fromEpisodeGroup numbers TMDB's groups as seasons. A first group of specials is season 0; lists without one that
// count from 0 start at season 1.
func fromEpisodeGroup(group tmdb.EpisodeGroup) []otherPlace {
	lowest, specials := -1, false
	for _, season := range group.Groups {
		if lowest < 0 || season.Order < lowest {
			lowest = season.Order
			specials = len(season.Episodes) > 0 && !slices.ContainsFunc(season.Episodes, func(e tmdb.GroupEpisode) bool { return e.SeasonNumber != 0 })
		}
	}
	shift := 0
	if lowest == 0 && !specials {
		shift = 1
	}
	var out []otherPlace
	for _, season := range group.Groups {
		for _, episode := range season.Episodes {
			out = append(out, otherPlace{Place: Key{season.Order + shift, episode.Order + 1}, Title: episode.Name, Date: episode.AirDate})
		}
	}
	return out
}

// matchListed pairs episodes with a list's places by air date and title, then by title, then by a date only one has on
// each side; weak marks the pairs a person should look at.
func matchListed(own []otherPlace, listed []otherPlace) (placeOf map[int]Key, weak map[int]bool) {
	placeOf, weak = map[int]Key{}, map[int]bool{}
	used := map[int]bool{}
	pass := func(key func(otherPlace) string, doubt func(mine, theirs otherPlace) bool) {
		index := func(list []otherPlace, taken func(int) bool) map[string][]int {
			out := map[string][]int{}
			for at, episode := range list {
				if value := key(episode); value != "" && !taken(at) {
					out[value] = append(out[value], at)
				}
			}
			return out
		}
		mine := index(own, func(at int) bool { _, done := placeOf[at]; return done })
		theirs := index(listed, func(at int) bool { return used[at] })
		for value, at := range mine {
			if other := theirs[value]; len(at) == 1 && len(other) == 1 {
				placeOf[at[0]], used[other[0]] = listed[other[0]].Place, true
				weak[at[0]] = doubt(own[at[0]], listed[other[0]])
			}
		}
	}
	pass(func(e otherPlace) string {
		if e.Date == "" || episodeKey(e.Title) == "" {
			return ""
		}
		return e.Date + "|" + episodeKey(e.Title)
	}, func(otherPlace, otherPlace) bool { return false })
	pass(func(e otherPlace) string { return episodeKey(e.Title) }, func(mine, theirs otherPlace) bool {
		return mine.Date != "" && theirs.Date != "" && mine.Date != theirs.Date
	})
	pass(func(e otherPlace) string { return e.Date }, func(otherPlace, otherPlace) bool { return true })
	// Two episodes given one place are told apart by neither.
	holders := map[Key][]int{}
	for at, place := range placeOf {
		holders[place] = append(holders[place], at)
	}
	for _, at := range holders {
		if len(at) > 1 {
			for _, one := range at {
				delete(placeOf, one)
				delete(weak, one)
			}
		}
	}
	return placeOf, weak
}

// foreignMoves is movesFor for a list without TheTVDB's ids. An unmatched episode stays where it is; one whose place a
// matched one takes is set aside when it has no file, and blocks the whole change when it has.
func (s Service) foreignMoves(ctx context.Context, workID int64, listed []otherPlace) (media.NumberingPlan, []library.PartMove, error) {
	parts, err := s.Series.PartIDs(ctx, workID, ProviderTVDB+":episode")
	if err != nil {
		return media.NumberingPlan{}, nil, err
	}
	own := make([]otherPlace, len(parts))
	for at, part := range parts {
		own[at] = otherPlace{Title: part.Title, Date: part.Date}
	}
	placeOf, weak := matchListed(own, listed)
	taken := map[string]bool{}
	for _, place := range placeOf {
		taken[MediaRef(place.Season, place.Number)] = true
	}
	var plan media.NumberingPlan
	var moves []library.PartMove
	held := map[string]bool{}
	for at, part := range parts {
		place, matched := placeOf[at]
		entry := media.NumberingMove{Title: part.Title, From: refLabel(part.MediaRef), HasFile: part.HasFile}
		to := MediaRef(place.Season, place.Number)
		switch {
		case matched && to == part.MediaRef:
			plan.Unchanged++
			held[to] = true
		case matched:
			entry.To = refLabel(to)
			moves = append(moves, library.PartMove{PartID: part.PartID, OldRef: part.MediaRef, NewRef: to, NewSortKey: sortKey(place.Season, place.Number)})
			plan.Moves = append(plan.Moves, entry)
			held[to] = true
		case taken[part.MediaRef] && part.HasFile:
			plan.Unmatched = append(plan.Unmatched, entry)
			plan.Blocked = append(plan.Blocked, entry)
		case taken[part.MediaRef]:
			aside := library.UnplacedRef + strconv.FormatInt(part.PartID, 10)
			moves = append(moves, library.PartMove{PartID: part.PartID, OldRef: part.MediaRef, NewRef: aside, NewSortKey: "~" + aside})
			plan.Unmatched = append(plan.Unmatched, entry)
			plan.SetAside = append(plan.SetAside, entry)
		default:
			plan.Unmatched = append(plan.Unmatched, entry)
		}
		if matched && weak[at] {
			plan.Doubtful = append(plan.Doubtful, entry)
		}
	}
	for _, episode := range listed {
		if !held[MediaRef(episode.Place.Season, episode.Place.Number)] {
			plan.New++
		}
	}
	return plan, moves, nil
}

// keepForeign numbers a refreshed series by another source's list, matching it again since the two share no ids.
func (s Service) keepForeign(ctx context.Context, workID int64, series *Series, basis string) error {
	listed, err := s.foreignList(ctx, basis)
	if err != nil {
		return err
	}
	plan, moves, err := s.foreignMoves(ctx, workID, listed)
	if err != nil {
		return err
	}
	if len(plan.Blocked) > 0 {
		return ErrNumberingBlocked
	}
	applyListed(series, listed, basis)
	if len(moves) == 0 {
		return nil
	}
	return s.Series.Renumber(ctx, workID, moves)
}

// applyListed places a fetched series' episodes by the list; an unmatched one keeps its number unless another took it.
func applyListed(series *Series, listed []otherPlace, basis string) {
	own := make([]otherPlace, len(series.Episodes))
	for at, episode := range series.Episodes {
		own[at] = otherPlace{Title: episode.Title, Date: episode.AirDate}
	}
	placeOf, _ := matchListed(own, listed)
	taken := map[Key]bool{}
	for _, place := range placeOf {
		taken[place] = true
	}
	ordered := make([]Episode, 0, len(series.Episodes))
	for at, episode := range series.Episodes {
		if place, matched := placeOf[at]; matched {
			episode.Season, episode.Number, episode.Special = place.Season, place.Number, place.Season == 0
		} else if taken[Key{episode.Season, episode.Number}] {
			continue
		}
		ordered = append(ordered, episode)
	}
	series.Episodes, series.Basis = ordered, basis
}
