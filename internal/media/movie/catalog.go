package movie

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/parsemovie"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
)

// Catalog is the movie module's add and refresh over the service: media.Adding, with what a library's add dialog needs.
type Catalog struct {
	Service          Service
	Categories       works.Categories
	DefaultProfileID int64
	FranchiseStore   library.Franchises
	// AllowAgain lifts the exclusion of a movie a person removed and now adds on purpose; nil lifts nothing.
	AllowAgain func(ctx context.Context, provider, externalID string) error
}

var _ media.Adding = Catalog{}

func (c Catalog) shared() works.Catalog {
	return works.Catalog{Source: catalogSource{c}, Categories: c.Categories, DefaultProfileID: c.DefaultProfileID, AllowAgain: c.AllowAgain, Overrides: c.Service.Desired}
}

// LookupWorks implements media.Adding.
func (c Catalog) LookupWorks(ctx context.Context, lookup media.AddLookup) ([]media.AddCandidate, error) {
	return c.shared().LookupWorks(ctx, lookup)
}

// AddWork implements media.Adding: the film with Radarr's Monitor choice and minimum availability.
func (c Catalog) AddWork(ctx context.Context, request media.AddRequest) (media.AddResult, error) {
	return c.shared().AddWork(ctx, request)
}

// catalogSource is works.Source for movies.
type catalogSource struct{ catalog Catalog }

// Lookup implements works.Source: the sources' films for a name, "Title (2001)" narrowing it to a year.
func (s catalogSource) Lookup(ctx context.Context, lookup media.AddLookup) ([]media.AddCandidate, error) {
	term, year := lookup.Query, 0
	if info, ok := parsemovie.Parse(lookup.Query); ok && info.Year != 0 {
		term, year = info.Title, info.Year
	}
	found, err := s.catalog.Service.Search(ctx, term, year, lookup.Limit)
	if err == nil && len(found) == 0 && year != 0 {
		// A number ending the name may be part of the title ("Blade Runner 2049"), not a year.
		found, err = s.catalog.Service.Search(ctx, lookup.Query, 0, lookup.Limit)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", media.ErrSourceUnavailable, err)
	}
	candidates := make([]media.AddCandidate, len(found))
	for i, film := range found {
		candidates[i] = media.AddCandidate{
			Kind: "movie", Title: film.Title, Overview: film.Overview, PosterURL: film.Poster, Year: int64(film.Year), Traits: film.Traits,
		}
		candidates[i].Provider, candidates[i].ExternalID = film.ref()
	}
	return candidates, nil
}

// Held implements works.Source.
func (s catalogSource) Held(ctx context.Context, provider, externalID string) (int64, bool, error) {
	return s.catalog.Service.Series.WorkByProviderID(ctx, MediaType, provider, externalID)
}

// HeldWorks implements works.HeldAmong: one read per provider for the whole page.
func (s catalogSource) HeldWorks(ctx context.Context, candidates []media.AddCandidate) (map[int]int64, error) {
	return works.HeldBy(ctx, candidates, func(provider string, externalIDs []string) (map[string]int64, error) {
		return s.catalog.Service.Series.WorksByProviderIDs(ctx, MediaType, provider, externalIDs)
	})
}

// Monitor implements works.Source: Radarr's three choices.
func (catalogSource) Monitor() (string, string, func(string) bool) {
	return string(MonitorMovieOnly), string(MonitorNone), func(option string) bool { return MonitorOption(option).Valid() }
}

// Add implements works.Source.
func (s catalogSource) Add(ctx context.Context, request works.Add) (media.AddResult, error) {
	var ids IDs
	switch request.Provider {
	case ProviderTMDB:
		id, err := strconv.ParseInt(request.ExternalID, 10, 64)
		if err != nil || id <= 0 {
			return media.AddResult{}, fmt.Errorf("%w: %q is not a TMDB id", media.ErrInvalidAdd, request.ExternalID)
		}
		ids.TMDB = id
	case ProviderIMDb:
		ids.IMDb = request.ExternalID
	default:
		return media.AddResult{}, fmt.Errorf("%w: only a TMDB or IMDb id can be added", media.ErrInvalidAdd)
	}
	availability := Availability(request.Choices[FieldMinimumAvailability])
	if availability != "" && !availability.Valid() {
		return media.AddResult{}, fmt.Errorf("%w: %q is not a minimum availability", media.ErrInvalidAdd, availability)
	}
	var fallback *Movie
	if request.Fallback != nil {
		known := ids
		if known.IMDb == "" {
			known.IMDb = request.Fallback.ExternalIDs[ProviderIMDb]
		}
		fallback = &Movie{IDs: known, Title: request.Fallback.Title, Year: request.Fallback.Year}
	}
	result, err := s.catalog.Service.Add(ctx, AddRequest{
		IDs: ids, CategoryID: request.CategoryID, ProfileID: request.ProfileID, Monitor: MonitorOption(request.Option),
		Availability: availability, AddedBy: request.AddedBy, Fallback: fallback,
	})
	if errors.Is(err, ErrNoSource) {
		return media.AddResult{}, fmt.Errorf("%w: %w", media.ErrSourceUnavailable, err)
	}
	if err != nil {
		return media.AddResult{}, err
	}
	return media.AddResult{Kind: "movie", WorkID: result.WorkID, Created: result.Created}, nil
}

// Refresh re-reads one movie from the sources; monitoring and the person's own fields stay as they are.
func (c Catalog) Refresh(ctx context.Context, categoryID, workID int64) error {
	_, err := c.Service.Refresh(ctx, RefreshRequest{WorkID: workID, CategoryID: categoryID, Force: true})
	if errors.Is(err, ErrNoSource) {
		return fmt.Errorf("%w: %w", media.ErrSourceUnavailable, err)
	}
	return err
}

var _ media.Franchising = Catalog{}

// MonitorFranchise implements media.Franchising: following adds every film of the franchise the library lacks and does
// not exclude, monitored; without a TMDB key only the flag is kept, since only TMDB lists a franchise's films.
func (c Catalog) MonitorFranchise(ctx context.Context, categoryID, franchiseID int64, monitored bool) (int, error) {
	row, err := c.FranchiseStore.Get(ctx, franchiseID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, media.ErrNoFranchise
	}
	if err != nil {
		return 0, err
	}
	category, ok := c.Categories.Category(categoryID)
	if !ok {
		return 0, fmt.Errorf("%w: no such library", media.ErrInvalidAdd)
	}
	added, total := 0, int64(0)
	if monitored && c.Service.TMDB != nil && c.Service.TMDB.Configured() {
		if added, total, err = c.addMissing(ctx, category, categoryID, row); err != nil {
			return 0, err
		}
	}
	if err := c.FranchiseStore.SetMonitored(ctx, franchiseID, monitored, total); err != nil {
		return added, err
	}
	return added, nil
}

// addMissing adds the films TMDB lists in the franchise that the library neither holds nor excludes.
func (c Catalog) addMissing(ctx context.Context, category settings.Category, categoryID int64, row library.FranchiseRow) (added int, total int64, err error) {
	// A franchise with no TMDB id has nothing to list: only its flag is kept.
	id, _ := strconv.ParseInt(row.ExternalID, 10, 64)
	if id <= 0 {
		return 0, 0, nil
	}
	detail, err := c.Service.TMDB.Collection(ctx, id)
	if err != nil {
		return 0, 0, fmt.Errorf("%w: %w", media.ErrSourceUnavailable, err)
	}
	held, err := c.heldTMDBIDs(ctx, categoryID, row.ID)
	if err != nil {
		return 0, 0, err
	}
	profile := c.Categories.ProfileFor(category, c.DefaultProfileID)
	for _, part := range detail.Parts {
		ids := IDs{TMDB: part.ID}
		if held[part.ID] || c.Service.IsExcluded(ctx, ids) {
			continue
		}
		if media.AddBudgetReached(ctx, added) {
			break
		}
		if _, err := c.Service.Add(ctx, AddRequest{IDs: ids, CategoryID: categoryID, ProfileID: profile, Monitor: MonitorMovieOnly}); errors.Is(err, ErrNoSource) {
			// The franchise is still followed; its next check asks for the film again.
			c.Service.warn("franchise", part.ID, err)
			continue
		} else if err != nil {
			return added, int64(len(detail.Parts)), fmt.Errorf("add %q: %w", part.Title, err)
		}
		added++
	}
	return added, int64(len(detail.Parts)), nil
}

// heldTMDBIDs are the TMDB ids of the films the library holds in the one franchise, read for that franchise alone.
func (c Catalog) heldTMDBIDs(ctx context.Context, categoryID, franchiseID int64) (map[int64]bool, error) {
	row, found, err := c.FranchiseStore.One(ctx, MediaType, categoryID, franchiseID)
	if err != nil || !found {
		return map[int64]bool{}, err
	}
	workIDs := make([]int64, len(row.Members))
	for index, member := range row.Members {
		workIDs[index] = member.WorkID
	}
	idsOf, err := c.Service.Reader.ProviderIDsOf(ctx, workIDs)
	if err != nil {
		return nil, err
	}
	held := map[int64]bool{}
	for _, ids := range idsOf {
		if tmdbID, err := strconv.ParseInt(ids[ProviderTMDB], 10, 64); err == nil {
			held[tmdbID] = true
		}
	}
	return held, nil
}

// FranchiseFacts implements media.Franchising: TMDB's picture and film count of each franchise it names.
func (c Catalog) FranchiseFacts(ctx context.Context, franchises []media.FranchiseRef) map[int64]media.FranchiseFact {
	found := map[int64]media.FranchiseFact{}
	if c.Service.TMDB == nil || !c.Service.TMDB.Configured() {
		return found
	}
	for _, franchise := range franchises {
		id, _ := strconv.ParseInt(franchise.ExternalID, 10, 64)
		if id <= 0 {
			continue
		}
		detail, err := c.Service.TMDB.Collection(ctx, id)
		if err != nil {
			found[franchise.ID] = media.FranchiseFact{Failed: true}
			continue
		}
		fact := media.FranchiseFact{PosterURL: tmdb.ImageURL(detail.PosterPath), Total: len(detail.Parts), NameSource: ProviderTMDB}
		// Without its other names the collection is still counted; they are asked again at its next check.
		names, err := c.Service.TMDB.CollectionNames(ctx, id)
		if err != nil {
			c.Service.warn("franchise names", id, err)
		}
		for _, name := range names {
			fact.Names = append(fact.Names, media.FranchiseName{Name: name.Name, Language: name.Language})
		}
		found[franchise.ID] = fact
	}
	return found
}

// MissingFranchiseMembers implements media.Franchising: the films TMDB lists in the franchise that the library lacks and
// does not exclude.
func (c Catalog) MissingFranchiseMembers(ctx context.Context, categoryID, franchiseID int64) ([]media.FranchiseMember, error) {
	row, err := c.FranchiseStore.Get(ctx, franchiseID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, media.ErrNoFranchise
	}
	if err != nil {
		return nil, err
	}
	id, _ := strconv.ParseInt(row.ExternalID, 10, 64)
	if id <= 0 || c.Service.TMDB == nil || !c.Service.TMDB.Configured() {
		return nil, nil
	}
	detail, err := c.Service.TMDB.Collection(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", media.ErrSourceUnavailable, err)
	}
	held, err := c.heldTMDBIDs(ctx, categoryID, franchiseID)
	if err != nil {
		return nil, err
	}
	missing := []media.FranchiseMember{}
	for _, part := range detail.Parts {
		if held[part.ID] || c.Service.IsExcluded(ctx, IDs{TMDB: part.ID}) {
			continue
		}
		// A film the library holds that TMDB lists here but whose own record does not name the collection joins now.
		if workID, found, err := c.Service.Series.WorkByProviderID(ctx, MediaType, ProviderTMDB, strconv.FormatInt(part.ID, 10)); err == nil && found {
			if _, err := c.FranchiseStore.Join(ctx, MediaType, ProviderCollection, row.ExternalID, "", workID); err != nil {
				return nil, err
			}
			continue
		}
		member := media.FranchiseMember{Title: part.Title, Provider: ProviderTMDB, ExternalID: strconv.FormatInt(part.ID, 10), PosterURL: tmdb.ImageURL(part.PosterPath)}
		if len(part.ReleaseDate) >= 4 {
			member.Year, _ = strconv.Atoi(part.ReleaseDate[:4])
		}
		missing = append(missing, member)
	}
	return missing, nil
}
