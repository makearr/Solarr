package movie

import (
	"context"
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
	"github.com/makearr/Solarr/internal/platform/clock"
)

const (
	// newFilmWindow lets a follow also catch a film that came out shortly before the follow was made.
	newFilmWindow = 30 * 24 * time.Hour
	// followBatch bounds what one run adds for one follow in one bounded write; the rest follows on the next run.
	followBatch = 200
	// studioPages bounds how far back a studio's list is read, twenty films a page.
	studioPages = 25
)

// ErrNoFollowSource reports movie following without a TMDB key: TMDB is the only source of a filmography.
var ErrNoFollowSource = fmt.Errorf("%w: following needs a TMDB key", media.ErrNoFollowSource)

// ErrNoPersonID reports a person TMDB cannot be asked about.
var ErrNoPersonID = fmt.Errorf("%w: this person has no TMDB id to follow by and no single TMDB person of their name", media.ErrNoFollowSource)

// FollowSource is the TMDB client as following needs it.
type FollowSource interface {
	Configured() bool
	Person(ctx context.Context, id int64) (tmdb.Person, error)
	SearchPeople(ctx context.Context, name string) ([]tmdb.PersonHit, error)
	Discover(ctx context.Context, kind string, query tmdb.DiscoverQuery, page int) (tmdb.ListPage, error)
}

// Following is movies' part of a follow: the films of a person or studio, found through TMDB.
type Following struct {
	People        library.People
	Subscriptions library.Subscriptions
	Source        FollowSource
	Service       Service
	// DefaultProfileID is used when the library names no profile.
	DefaultProfileID int64
	Categories       interface {
		Category(id int64) (settings.Category, bool)
		ProfileFor(category settings.Category, fallback int64) int64
	}
	Clock clock.Clock
}

// FollowLimit implements media.Following.
func (Following) FollowLimit(media.Follow) int {
	return followBatch
}

// FollowCandidates implements media.Following: the subject's films at TMDB, newest first.
func (f Following) FollowCandidates(ctx context.Context, follow media.Follow) ([]media.FollowCandidate, error) {
	if f.Source == nil || !f.Source.Configured() {
		return nil, ErrNoFollowSource
	}
	since := time.Unix(follow.CreatedAt, 0).UTC().Add(-newFilmWindow).Format("2006-01-02")
	if follow.BackCatalogue {
		since = ""
	}
	var candidates []media.FollowCandidate
	var err error
	switch follow.SubjectType {
	case "person":
		candidates, err = f.personCandidates(ctx, follow, since)
	case "organisation":
		candidates, err = f.studioCandidates(ctx, follow, since)
	}
	if err != nil {
		return nil, err
	}
	for i := range candidates {
		_, held, err := f.Service.Series.WorkByProviderID(ctx, MediaType, ProviderTMDB, candidates[i].ExternalID)
		if err != nil {
			return nil, err
		}
		candidates[i].Held = held
	}
	return candidates, nil
}

// AddFollowed implements media.Following: the film is added as the add dialog would, monitored.
func (f Following) AddFollowed(ctx context.Context, follow media.Follow, candidate media.FollowCandidate) error {
	id, err := strconv.ParseInt(candidate.ExternalID, 10, 64)
	if err != nil {
		return fmt.Errorf("movie: follow candidate %q: %w", candidate.ExternalID, err)
	}
	profile := f.DefaultProfileID
	if category, found := f.Categories.Category(follow.CategoryID); found {
		profile = f.Categories.ProfileFor(category, profile)
	}
	_, err = f.Service.Add(ctx, AddRequest{IDs: IDs{TMDB: id}, CategoryID: follow.CategoryID, ProfileID: profile, Monitor: MonitorMovieOnly})
	return err
}

func (f Following) personID(ctx context.Context, personID int64) (int64, error) {
	external, found, err := f.People.ExternalIDFor(ctx, personID, tmdb.KeyPerson)
	if err != nil {
		return 0, err
	}
	if !found {
		external, found, err = works.LinkByName(ctx, f.People, personID, tmdb.KeyPerson, func(ctx context.Context, name string) ([]works.NamedPerson, error) {
			hits, err := f.Source.SearchPeople(ctx, name)
			if err != nil {
				return nil, fmt.Errorf("movie: find %q at TMDB: %w", name, err)
			}
			named := make([]works.NamedPerson, len(hits))
			for i, hit := range hits {
				named[i] = works.NamedPerson{ID: strconv.FormatInt(hit.ID, 10), Name: hit.Name}
			}
			return named, nil
		})
		if err != nil {
			return 0, err
		}
	}
	id, err := strconv.ParseInt(external, 10, 64)
	if !found || err != nil {
		return 0, ErrNoPersonID
	}
	return id, nil
}

func (f Following) personCandidates(ctx context.Context, follow media.Follow, since string) ([]media.FollowCandidate, error) {
	id, err := f.personID(ctx, follow.SubjectID)
	if err != nil {
		return nil, err
	}
	person, err := f.Source.Person(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("movie: follow person %d: %w", id, err)
	}
	var listed []media.FollowCandidate
	dates := map[string]string{}
	add := func(credit tmdb.Credit, role string) {
		key := strconv.FormatInt(credit.ID, 10)
		_, taken := dates[key]
		// A film without a date is announced at most; it is listed once it has one.
		if credit.MediaType != "movie" || taken || credit.ReleaseDate == "" || credit.ReleaseDate < since ||
			len(follow.Roles) > 0 && !slices.Contains(follow.Roles, role) {
			return
		}
		dates[key] = credit.ReleaseDate
		listed = append(listed, filmCandidate(key, credit.Title, credit.ReleaseDate, credit.PosterPath, role,
			media.Traits{Genres: tmdb.Genres(credit.GenreIDs), OriginalLanguage: credit.OriginalLanguage, OriginCountries: credit.OriginCountry}))
	}
	for _, credit := range person.CombinedCredits.Cast {
		// Old footage of somebody in another film is not their film.
		if !strings.Contains(strings.ToLower(credit.Character), "archive") {
			add(credit, RoleActor)
		}
	}
	for _, credit := range person.CombinedCredits.Crew {
		if role, known := crewRoles[credit.Job]; known {
			add(credit, role)
		}
	}
	slices.SortStableFunc(listed, func(a, b media.FollowCandidate) int { return strings.Compare(dates[b.ExternalID], dates[a.ExternalID]) })
	return listed, nil
}

func (f Following) studioCandidates(ctx context.Context, follow media.Follow, since string) ([]media.FollowCandidate, error) {
	external, found, err := f.Subscriptions.OrganisationExternalID(ctx, follow.SubjectID, tmdb.KeyCompany)
	if err != nil || !found {
		return nil, err
	}
	company, err := strconv.ParseInt(external, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("movie: company id %q: %w", external, err)
	}
	query := tmdb.DiscoverQuery{SortBy: "primary_release_date.desc", Company: company, ReleasedFrom: since, ReleasedTo: f.Clock.Now().AddDate(1, 0, 0).Format("2006-01-02")}
	var listed []media.FollowCandidate
	for page := 1; page <= studioPages; page++ {
		answer, err := f.Source.Discover(ctx, tmdb.MediaMovie, query, page)
		if err != nil {
			return nil, fmt.Errorf("movie: follow studio %d: %w", company, err)
		}
		for _, item := range answer.Items {
			listed = append(listed, filmCandidate(strconv.FormatInt(item.ID, 10), item.Title, item.ReleaseDate, item.PosterPath, "",
				media.Traits{Genres: tmdb.Genres(item.GenreIDs), OriginalLanguage: item.OriginalLanguage, OriginCountries: item.OriginCountry}))
		}
		if page >= answer.TotalPages {
			break
		}
	}
	return listed, nil
}

func filmCandidate(id, title, date, poster, role string, traits media.Traits) media.FollowCandidate {
	year, _ := strconv.Atoi(date[:min(4, len(date))])
	return media.FollowCandidate{
		Provider: ProviderTMDB, ExternalID: id, Title: title, Year: int64(year), PosterURL: tmdb.ImageURL(poster),
		Role: role, Traits: &traits,
	}
}
