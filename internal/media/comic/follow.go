package comic

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/comicvine"
	"github.com/makearr/Solarr/internal/metadata/metron"
)

const (
	// followBatch bounds what one run adds for one follow in one bounded write; the rest follows on the next run.
	followBatch = 200
)

// CreatorSource lists the series a creator has credits on, found by name.
type CreatorSource interface {
	Configured() bool
	CreatorSeries(ctx context.Context, name string) ([]comicvine.Series, error)
}

// MetronCreators is Metron's list of the series a creator has credits on, the second source behind ComicVine's.
type MetronCreators interface {
	Configured() bool
	CreatorSeries(ctx context.Context, name string) ([]metron.Series, error)
}

// Following is the comic type's part of a follow: the series a followed creator has credits on at ComicVine and Metron,
// those that started from the year of the follow on, or every one for a back-catalogue follow; for a publisher, the
// series whose first issue comics.org lists as on sale (publisherfollow.go).
type Following struct {
	Source  CreatorSource
	Metron  MetronCreators
	People  library.People
	Catalog Catalog
	// Organisations and Weekly serve a publisher's follow; nil offers none.
	Organisations Publishers
	Weekly        *Weekly
}

var _ media.Following = Following{}

// FollowLimit implements media.Following.
func (Following) FollowLimit(media.Follow) int {
	return followBatch
}

// FollowCandidates implements media.Following: newest series first, with what the library holds marked; a series both
// sources list is one candidate.
func (f Following) FollowCandidates(ctx context.Context, follow media.Follow) ([]media.FollowCandidate, error) {
	if follow.SubjectType == "organisation" {
		return f.publisherCandidates(ctx, follow)
	}
	comicVine := f.Source != nil && f.Source.Configured()
	metronOn := f.Metron != nil && f.Metron.Configured()
	if follow.SubjectType != "person" || (!comicVine && !metronOn) {
		return nil, media.ErrNoFollowSource
	}
	person, err := f.People.Person(ctx, follow.SubjectID)
	if err != nil {
		return nil, err
	}
	var fromComicVine []comicvine.Series
	var fromMetron []metron.Series
	var failures []error
	asked := 0
	if comicVine {
		asked++
		if fromComicVine, err = f.Source.CreatorSeries(ctx, person.Name); err != nil {
			failures = append(failures, fmt.Errorf("comic: follow %s: %w", person.Name, err))
		}
	}
	if metronOn {
		asked++
		if fromMetron, err = f.Metron.CreatorSeries(ctx, person.Name); err != nil {
			failures = append(failures, fmt.Errorf("comic: follow %s at metron: %w", person.Name, err))
		}
	}
	if len(failures) == asked {
		return nil, errors.Join(failures...)
	}
	since := 0
	if !follow.BackCatalogue {
		since = time.Unix(follow.CreatedAt, 0).UTC().Year()
	}
	source := catalogSource{f.Catalog.Service}
	held := func(provider, id string) (bool, error) {
		_, found, err := source.Held(ctx, provider, id)
		return found, err
	}
	candidates, err := creatorCandidates(since, fromComicVine, fromMetron, held)
	if err != nil {
		return nil, err
	}
	return candidates, nil
}

// creatorCandidates joins ComicVine's and Metron's series of one creator: the same series by a shared id (Metron names
// its ComicVine and GCD ids), newest first, those that began before since dropped when it is set.
func creatorCandidates(since int, fromComicVine []comicvine.Series, fromMetron []metron.Series, held func(provider, id string) (bool, error)) ([]media.FollowCandidate, error) {
	var comicVineList, metronList []media.FollowCandidate
	for _, series := range fromComicVine {
		if since > 0 && series.StartYear < since {
			continue
		}
		id := fmt.Sprint(series.ID)
		isHeld, err := held(ProviderComicVine, id)
		if err != nil {
			return nil, err
		}
		comicVineList = append(comicVineList, media.FollowCandidate{
			Provider: ProviderComicVine, ExternalID: id, Title: series.Name, Year: int64(series.StartYear), PosterURL: series.CoverURL, Held: isHeld,
		})
	}
	for _, series := range fromMetron {
		if since > 0 && series.YearBegan < since {
			continue
		}
		id := strconv.Itoa(series.ID)
		isHeld, err := held(ProviderMetron, id)
		if err != nil {
			return nil, err
		}
		also := map[string]string{}
		if series.ComicVineID != 0 {
			also[ProviderComicVine] = strconv.Itoa(series.ComicVineID)
		}
		if series.GCDID != 0 {
			also[ProviderGCD] = strconv.Itoa(series.GCDID)
		}
		metronList = append(metronList, media.FollowCandidate{
			Provider: ProviderMetron, ExternalID: id, Title: series.Name, Year: int64(series.YearBegan), Held: isHeld, Also: also,
		})
	}
	candidates := works.UnionFollowCandidates(comicVineList, metronList)
	slices.SortStableFunc(candidates, func(a, b media.FollowCandidate) int { return int(b.Year - a.Year) })
	return candidates, nil
}

// AddFollowed implements media.Following: added as the add dialog adds it, monitored.
func (f Following) AddFollowed(ctx context.Context, follow media.Follow, candidate media.FollowCandidate) error {
	_, err := f.Catalog.AddWork(ctx, media.AddRequest{
		CategoryID: follow.CategoryID, Kind: AddKindSeries, Provider: candidate.Provider, ExternalID: candidate.ExternalID, Monitored: true,
	})
	return err
}
