package tv

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/metadata/tvdb"
	"github.com/makearr/Solarr/internal/metadata/wikidata"
	"github.com/makearr/Solarr/internal/platform/clock"
)

const (
	// newSeriesWindow lets a follow also catch a show that premiered shortly before the follow was made.
	newSeriesWindow = 30 * 24 * time.Hour
	// followBatch bounds what one run adds for one follow in one bounded write; the rest follows on the next run.
	followBatch     = 200
	regularEpisodes = 3
)

// ErrNoFollowSource reports TV following without a TMDB key: TMDB is the only source of a person's filmography.
var ErrNoFollowSource = fmt.Errorf("%w: following needs a TMDB key", media.ErrNoFollowSource)

// FollowSource is the TMDB client as following needs it.
type FollowSource interface {
	Configured() bool
	Person(ctx context.Context, id int64) (tmdb.Person, error)
	SearchPeople(ctx context.Context, name string) ([]tmdb.PersonHit, error)
	NewOnNetwork(ctx context.Context, networkID int64, since string) ([]tmdb.Hit, error)
}

// PersonCreditSource is TheTVDB as a second source of a person's series, beside TMDB.
type PersonCreditSource interface {
	PersonCredits(ctx context.Context, ref tvdb.PersonRef) ([]tvdb.PersonCredit, error)
}

// PersonCastSource is Wikidata as a third source of a person's series.
type PersonCastSource interface {
	PersonSeries(ctx context.Context, personQID string) ([]wikidata.PersonSeries, error)
}

// FollowFilters is what a TV follow's filters hold.
type FollowFilters struct {
	// Monitor is the add dialog's monitor option for each series the follow adds; "future" when absent.
	Monitor string `json:"monitor,omitempty"`
}

// Following is TV's part of a follow: the new series of a person or network, found through TMDB.
type Following struct {
	People        library.People
	Subscriptions library.Subscriptions
	Source        FollowSource
	// TVDB is optional: nil lists a person's series from TMDB alone.
	TVDB PersonCreditSource
	// Wikidata is optional: it adds the series whose cast holds the person's item.
	Wikidata PersonCastSource
	Service  Service
	// DefaultProfileID is used when the library names no profile.
	DefaultProfileID int64
	Categories       interface {
		Category(id int64) (settings.Category, bool)
		ProfileFor(category settings.Category, fallback int64) int64
	}
	Clock clock.Clock
}

// followOptions are what a TV follow offers: how each series it adds is monitored.
var followOptions = []media.FollowOption{{
	Key: "monitor", Label: "Monitor", Default: []string{string(MonitorFuture)},
	Help: "How each series the follow adds is monitored. With Future episodes a series is added without wanting the episodes already aired.",
	Choices: []media.Choice{
		{Key: string(MonitorFuture), Label: "Future episodes"}, {Key: string(MonitorAll), Label: "All episodes"},
		{Key: string(MonitorMissing), Label: "Missing episodes"}, {Key: string(MonitorFirstSeason), Label: "First season"},
		{Key: string(MonitorLastSeason), Label: "Latest season"}, {Key: string(MonitorPilot), Label: "Pilot"},
		{Key: string(MonitorNone), Label: "None"},
	},
}}

// FollowLimit implements media.Following.
func (Following) FollowLimit(media.Follow) int {
	return followBatch
}

// FollowCandidates implements media.Following: the subject's series at TMDB, newest first.
func (f Following) FollowCandidates(ctx context.Context, follow media.Follow) ([]media.FollowCandidate, error) {
	if f.Source == nil || !f.Source.Configured() {
		return nil, ErrNoFollowSource
	}
	since := time.Unix(follow.CreatedAt, 0).UTC().Add(-newSeriesWindow).Format("2006-01-02")
	if follow.BackCatalogue {
		since = ""
	}
	var candidates []media.FollowCandidate
	var err error
	switch follow.SubjectType {
	case "person":
		candidates, err = f.personCandidates(ctx, follow, since)
	case "organisation":
		candidates, err = f.networkCandidates(ctx, follow, since)
	}
	if err != nil {
		return nil, err
	}
	for i := range candidates {
		held, err := f.held(ctx, candidates[i])
		if err != nil {
			return nil, err
		}
		candidates[i].Held = held
	}
	return candidates, nil
}

// AddFollowed implements media.Following: the series is added as the add dialog would, monitored as the follow says.
func (f Following) AddFollowed(ctx context.Context, follow media.Follow, candidate media.FollowCandidate) error {
	id, ok := ParseID(candidate.ExternalID)
	if !ok {
		return fmt.Errorf("tv: follow candidate %q is not a numeric id", candidate.ExternalID)
	}
	ids := IDs{TMDB: id}
	if candidate.Provider == ProviderTVDB {
		ids = IDs{TVDB: id}
	}
	monitor := MonitorFuture
	var filters FollowFilters
	if follow.FiltersJSON != "" && json.Unmarshal([]byte(follow.FiltersJSON), &filters) == nil && MonitorOption(filters.Monitor).Valid() {
		monitor = MonitorOption(filters.Monitor)
	}
	profile := f.DefaultProfileID
	if category, found := f.Categories.Category(follow.CategoryID); found {
		profile = f.Categories.ProfileFor(category, profile)
	}
	_, err := f.Service.Add(ctx, AddRequest{IDs: ids, CategoryID: follow.CategoryID, ProfileID: profile, Monitor: monitor})
	return err
}

// held reports whether the library holds the series under any id a source gave it.
func (f Following) held(ctx context.Context, candidate media.FollowCandidate) (bool, error) {
	ids := map[string]string{candidate.Provider: candidate.ExternalID}
	for provider, id := range candidate.Also {
		ids[provider] = id
	}
	for provider, id := range ids {
		if provider != ProviderTMDB && provider != ProviderTVDB {
			continue
		}
		if _, held, err := f.Service.Series.WorkByProviderID(ctx, MediaType, provider, id); err != nil || held {
			return held, err
		}
	}
	return false, nil
}

// linkByName gives a person no provider knew by TMDB's id the one TMDB person of exactly their name.
func (f Following) linkByName(ctx context.Context, personID int64) (string, bool, error) {
	return works.LinkByName(ctx, f.People, personID, ProviderTMDB, func(ctx context.Context, name string) ([]works.NamedPerson, error) {
		hits, err := f.Source.SearchPeople(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("tv: find %q at TMDB: %w", name, err)
		}
		named := make([]works.NamedPerson, len(hits))
		for i, hit := range hits {
			named[i] = works.NamedPerson{ID: strconv.FormatInt(hit.ID, 10), Name: hit.Name}
		}
		return named, nil
	})
}

func (f Following) personCandidates(ctx context.Context, follow media.Follow, since string) ([]media.FollowCandidate, error) {
	external, found, err := f.People.ExternalIDFor(ctx, follow.SubjectID, ProviderTMDB)
	if err != nil {
		return nil, err
	}
	if !found {
		if external, found, err = f.linkByName(ctx, follow.SubjectID); err != nil {
			return nil, err
		}
		if !found {
			return f.castOnlyCandidates(ctx, follow, since)
		}
	}
	id, ok := ParseID(external)
	if !ok {
		return nil, nil
	}
	person, err := f.Source.Person(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("tv: follow person %d: %w", id, err)
	}
	wanted := func(role string) bool { return len(follow.Roles) == 0 || slices.Contains(follow.Roles, role) }
	var listed []media.FollowCandidate
	dates := map[string]string{}
	var leftOut []media.FollowCandidate
	add := func(credit tmdb.Credit, role string) {
		if credit.MediaType != "tv" || !wanted(role) {
			return
		}
		key := strconv.FormatInt(credit.ID, 10)
		candidate := media.FollowCandidate{
			Provider: ProviderTMDB, ExternalID: key, Title: credit.Name, Year: int64(yearOf(credit.FirstAirDate)),
			PosterURL: tmdb.ImageURL(credit.PosterPath), Role: role,
			Traits: &media.Traits{Genres: tmdb.Genres(credit.GenreIDs), OriginalLanguage: credit.OriginalLanguage, OriginCountries: credit.OriginCountry},
		}
		guest := since == "" && role == RoleActor && credit.EpisodeCount < regularEpisodes
		if guest || credit.FirstAirDate == "" || credit.FirstAirDate < since {
			leftOut = append(leftOut, candidate)
			return
		}
		dates[key] = credit.FirstAirDate
		listed = append(listed, candidate)
	}
	for _, credit := range person.CombinedCredits.Cast {
		add(credit, RoleActor)
	}
	for _, credit := range person.CombinedCredits.Crew {
		if role := crewRole(credit.Job); role != "" {
			add(credit, role)
		}
	}
	slices.SortStableFunc(listed, func(a, b media.FollowCandidate) int {
		return -strings.Compare(dates[a.ExternalID], dates[b.ExternalID])
	})
	unique := make([]media.FollowCandidate, 0, len(listed))
	for _, entry := range listed {
		if !slices.ContainsFunc(unique, func(seen media.FollowCandidate) bool { return seen.ExternalID == entry.ExternalID }) {
			unique = append(unique, entry)
		}
	}
	more := withoutLeftOut(f.tvdbCandidates(ctx, follow, person, since), leftOut)
	cast := withoutLeftOut(f.wikidataCandidates(ctx, follow, person, since), leftOut)
	if len(more) == 0 && len(cast) == 0 {
		return unique, nil
	}
	merged := works.UnionFollowCandidates(unique, more, cast)
	slices.SortStableFunc(merged, func(a, b media.FollowCandidate) int { return int(b.Year - a.Year) })
	return merged, nil
}

// withoutLeftOut drops the series another source lists that TMDB's date or episode count kept out: the others know the
// year at most, and a guest part as any other.
func withoutLeftOut(candidates, leftOut []media.FollowCandidate) []media.FollowCandidate {
	return slices.DeleteFunc(candidates, func(candidate media.FollowCandidate) bool {
		return slices.ContainsFunc(leftOut, func(out media.FollowCandidate) bool {
			if out.Role != candidate.Role {
				return false
			}
			if candidate.Provider == out.Provider {
				return candidate.ExternalID == out.ExternalID
			}
			years := candidate.Year - out.Year
			return normalised(candidate.Title) == normalised(out.Title) && (out.Year == 0 || years >= -1 && years <= 1)
		})
	})
}

// ErrNoPersonID reports a person no provider can follow: no TMDB id, no TMDB person of exactly their name and no Wikidata item.
var ErrNoPersonID = fmt.Errorf("%w: this person has no TMDB or Wikidata id to follow by", media.ErrNoFollowSource)

// castOnlyCandidates follows a person TMDB does not know through their Wikidata item (the bridge also carries a
// MusicBrainz artist's), listing the series whose cast holds it.
func (f Following) castOnlyCandidates(ctx context.Context, follow media.Follow, since string) ([]media.FollowCandidate, error) {
	qid, found, err := f.People.ExternalIDFor(ctx, follow.SubjectID, library.ProviderWikidata)
	if err != nil {
		return nil, err
	}
	if !found || f.Wikidata == nil {
		return nil, ErrNoPersonID
	}
	var person tmdb.Person
	person.ExternalIDs.Wikidata = qid
	listed := f.wikidataCandidates(ctx, follow, person, since)
	slices.SortStableFunc(listed, func(a, b media.FollowCandidate) int { return int(b.Year - a.Year) })
	return listed, nil
}

// tvdbCandidates are the series TheTVDB lists for the person that TMDB may lack; a failure only leaves them out.
func (f Following) tvdbCandidates(ctx context.Context, follow media.Follow, person tmdb.Person, since string) []media.FollowCandidate {
	if f.TVDB == nil {
		return nil
	}
	credits, err := f.TVDB.PersonCredits(ctx, tvdb.PersonRef{IMDb: person.ExternalIDs.IMDb, TMDB: person.ID, Name: person.Name})
	if err != nil {
		return nil
	}
	sinceYear := 0
	if since != "" {
		sinceYear = yearOf(since)
	}
	var listed []media.FollowCandidate
	for _, credit := range credits {
		role := tvdbRole(credit.Role)
		if role == "" || (len(follow.Roles) > 0 && !slices.Contains(follow.Roles, role)) || credit.Title == "" {
			continue
		}
		if sinceYear > 0 && credit.Year < sinceYear {
			continue
		}
		if sinceYear == 0 && credit.Role == "Guest Star" && credit.Entries < regularEpisodes {
			continue
		}
		listed = append(listed, media.FollowCandidate{
			Provider: ProviderTVDB, ExternalID: strconv.FormatInt(credit.SeriesID, 10), Title: credit.Title, Year: int64(credit.Year), Role: role,
			Traits: &media.Traits{},
		})
	}
	return listed
}

// wikidataCandidates are the series Wikidata lists the person in the cast of; they are actor credits, and a failure
// only leaves them out.
func (f Following) wikidataCandidates(ctx context.Context, follow media.Follow, person tmdb.Person, since string) []media.FollowCandidate {
	if f.Wikidata == nil || person.ExternalIDs.Wikidata == "" || (len(follow.Roles) > 0 && !slices.Contains(follow.Roles, RoleActor)) {
		return nil
	}
	series, err := f.Wikidata.PersonSeries(ctx, person.ExternalIDs.Wikidata)
	if err != nil {
		return nil
	}
	sinceYear := 0
	if since != "" {
		sinceYear = yearOf(since)
	}
	var listed []media.FollowCandidate
	for _, entry := range series {
		if entry.Year < sinceYear {
			continue
		}
		// Nothing here says what kind of series it is: a library of one kind leaves it out.
		candidate := media.FollowCandidate{Title: entry.Title, Year: int64(entry.Year), Role: RoleActor, Traits: &media.Traits{}}
		switch {
		case entry.TMDB > 0:
			candidate.Provider, candidate.ExternalID = ProviderTMDB, strconv.FormatInt(entry.TMDB, 10)
			if entry.TVDB > 0 {
				candidate.Also = map[string]string{ProviderTVDB: strconv.FormatInt(entry.TVDB, 10)}
			}
		default:
			candidate.Provider, candidate.ExternalID = ProviderTVDB, strconv.FormatInt(entry.TVDB, 10)
		}
		listed = append(listed, candidate)
	}
	return listed
}

// tvdbRole maps TheTVDB's credit type to the credit vocabulary; types outside it are not followed.
func tvdbRole(role string) string {
	switch strings.ToLower(role) {
	case "actor", "guest star", "host":
		return RoleActor
	case "director":
		return RoleDirector
	case "writer":
		return RoleWriter
	case "executive producer":
		return RoleExecutiveProducer
	case "producer":
		return RoleProducer
	case "creator":
		return RoleCreator
	case "showrunner":
		return RoleShowrunner
	case "composer", "music":
		return RoleComposer
	}
	return ""
}

func (f Following) networkCandidates(ctx context.Context, follow media.Follow, since string) ([]media.FollowCandidate, error) {
	external, found, err := f.Subscriptions.OrganisationExternalID(ctx, follow.SubjectID, ProviderTMDB)
	if err != nil || !found {
		return nil, err
	}
	id, ok := ParseID(external)
	if !ok {
		return nil, nil
	}
	if since == "" {
		since = f.Clock.Now().AddDate(-1, 0, 0).Format("2006-01-02")
	}
	hits, err := f.Source.NewOnNetwork(ctx, id, since)
	if err != nil {
		return nil, fmt.Errorf("tv: follow network %d: %w", id, err)
	}
	candidates := make([]media.FollowCandidate, len(hits))
	for i, hit := range hits {
		candidates[i] = media.FollowCandidate{
			Provider: ProviderTMDB, ExternalID: strconv.FormatInt(hit.ID, 10), Title: hit.Name,
			Year: int64(yearOf(hit.FirstAirDate)), PosterURL: tmdb.ImageURL(hit.PosterPath),
		}
	}
	return candidates, nil
}
