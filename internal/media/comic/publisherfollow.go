package comic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/gcd"
)

// Publishers reads a followed publisher's name.
type Publishers interface {
	Get(ctx context.Context, id int64, visible []int64) (library.OrganisationProfile, error)
}

// The follow option that keeps a publisher's imprints out.
const (
	optionImprints   = "imprints"
	imprintsIncluded = "include"
	imprintsLeftOut  = "leave_out"
)

var followOptions = []media.FollowOption{{
	Key: optionImprints, Label: "Imprints", Subject: "organisation", Default: []string{imprintsIncluded},
	Choices: []media.Choice{{Key: imprintsIncluded, Label: "Include"}, {Key: imprintsLeftOut, Label: "Leave out"}},
}}

const (
	// followWeeks bounds how far back a publisher's follow reads: every week costs a request or two of comics.org's.
	followWeeks = 8
	// followSlack takes a series that began in the days before the follow was made.
	followSlack = 7 * 24 * time.Hour
)

// publisherCandidates are the series whose first issue came out under the publisher since the follow began, or in the
// last weeks for a back-catalogue follow. The week ahead is read too.
func (f Following) publisherCandidates(ctx context.Context, follow media.Follow) ([]media.FollowCandidate, error) {
	if f.Organisations == nil || f.Weekly == nil {
		return nil, media.ErrNoFollowSource
	}
	publisher, err := f.Organisations.Get(ctx, follow.SubjectID, nil)
	if err != nil {
		return nil, fmt.Errorf("comic: publisher: %w", err)
	}
	reader := f.Catalog.Service.Reader
	same, _, err := reader.PublisherKin(ctx, publisher.Name)
	if err != nil {
		return nil, err
	}
	imprints, err := reader.Imprints(ctx, publisher.Name)
	if err != nil {
		return nil, err
	}
	own, theirs := map[string]bool{}, map[string]bool{}
	for _, name := range append(same, publisher.Name) {
		for _, key := range houseKeys(name) {
			own[key] = true
		}
	}
	for _, name := range imprints {
		for _, key := range houseKeys(name) {
			theirs[key] = true
		}
	}
	withImprints := !slices.Contains(optionValues(follow.FiltersJSON, optionImprints), imprintsLeftOut)
	now := f.Weekly.Clock.Now().UTC()
	from := now.AddDate(0, 0, -7*followWeeks)
	if since := time.Unix(follow.CreatedAt, 0).UTC().Add(-followSlack); !follow.BackCatalogue && since.After(from) {
		from = since
	}
	var candidates []media.FollowCandidate
	var failed error
	read := 0
	seen := map[int]bool{}
	// Newest first: what is cut off by a spent budget is the oldest.
	last := now.AddDate(0, 0, 7)
	for day := last; ; day = day.AddDate(0, 0, -7) {
		year, week := day.ISOWeek()
		releases, err := f.Weekly.Releases(ctx, year, week)
		if err != nil {
			failed = err
			if errors.Is(err, gcd.ErrSpent) {
				break
			}
		} else {
			read++
		}
		for _, release := range releases {
			if release.Number != "1" || seen[release.SeriesID] || !published(release, own, theirs, withImprints) {
				continue
			}
			seen[release.SeriesID] = true
			candidate := media.FollowCandidate{Provider: ProviderGCD, ExternalID: strconv.Itoa(release.SeriesID), Title: release.SeriesName, PosterURL: release.Cover}
			if on, err := time.Parse(time.DateOnly, release.OnSale); err == nil {
				candidate.Year = int64(on.Year())
			}
			candidates = append(candidates, candidate)
		}
		if y, w := from.ISOWeek(); year*100+week <= y*100+w {
			break
		}
	}
	if read == 0 && failed != nil {
		if errors.Is(failed, gcd.ErrSpent) {
			return nil, media.ErrSourceBusy
		}
		return nil, fmt.Errorf("comic: follow %s: %w", publisher.Name, failed)
	}
	source := catalogSource{f.Catalog.Service}
	for index := range candidates {
		_, held, err := source.Held(ctx, ProviderGCD, candidates[index].ExternalID)
		if err != nil {
			return nil, err
		}
		candidates[index].Held = held
	}
	return candidates, nil
}

// published says a release is the publisher's: one under an imprint's name counts only while imprints do.
func published(release gcd.Release, own, imprints map[string]bool, withImprints bool) bool {
	names := append(releaseBrands(release), releasePublisher(release))
	carried := func(keys map[string]bool) bool {
		return slices.ContainsFunc(names, func(name string) bool {
			return slices.ContainsFunc(houseKeys(name), func(key string) bool { return keys[key] })
		})
	}
	if carried(imprints) {
		return withImprints
	}
	return carried(own)
}

// optionValues reads one of a follow's stored options, a word or a list of words.
func optionValues(filtersJSON, key string) []string {
	var stored map[string]json.RawMessage
	if filtersJSON == "" || json.Unmarshal([]byte(filtersJSON), &stored) != nil {
		return nil
	}
	var one string
	if json.Unmarshal(stored[key], &one) == nil {
		return []string{one}
	}
	var many []string
	if json.Unmarshal(stored[key], &many) != nil {
		return nil
	}
	return many
}
