package comic

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/gcd"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// ReleaseSource lists the issues on sale in an ISO week.
type ReleaseSource interface {
	Releases(ctx context.Context, year, week int) ([]gcd.Release, error)
}

// weekFresh is how long a week's list is taken to be current: comics.org fills weeks in over days.
const weekFresh = 12 * time.Hour

// Weekly is the week's new issues at comics.org, read once for every library and follow that asks.
type Weekly struct {
	Source ReleaseSource
	Clock  clock.Clock
	Logger *slog.Logger

	mu    sync.Mutex
	weeks map[int]readWeek
}

type readWeek struct {
	at       time.Time
	releases []gcd.Release
}

// Releases answers the week's list, a remembered one while it is fresh or when comics.org cannot be asked.
func (w *Weekly) Releases(ctx context.Context, year, week int) ([]gcd.Release, error) {
	// One lock across the read, so two askers cost one request.
	w.mu.Lock()
	defer w.mu.Unlock()
	key := year*100 + week
	held, found := w.weeks[key]
	if found && w.Clock.Now().Sub(held.at) < weekFresh {
		return held.releases, nil
	}
	releases, err := w.Source.Releases(ctx, year, week)
	if err != nil {
		if found {
			if w.Logger != nil {
				w.Logger.Warn("comics.org week not read again; the last list is used", "year", year, "week", week, "error", err)
			}
			return held.releases, nil
		}
		return nil, err
	}
	if w.weeks == nil {
		w.weeks = map[int]readWeek{}
	}
	w.weeks[key] = readWeek{at: w.Clock.Now(), releases: releases}
	return releases, nil
}

var (
	// brandNote is comics.org's description of a cover mark, "Acme [bullet]".
	brandNote = regexp.MustCompile(`\s*\[[^\]]*\]`)
	// legalTail is what an indicia publisher's legal name carries past the name people use.
	legalTail = regexp.MustCompile(`(?i)(?:,?\s*&\s*co\.?|,?\s+(?:inc|llc|ltd|limited|corp|gmbh|s\.?p\.?a|s\.?a|b\.?v|as|ab|ag|worldwide|publishing group)\.?)+$`)
)

// releaseBrands are the cover marks of a release as names.
func releaseBrands(release gcd.Release) []string {
	var out []string
	for _, brand := range release.Brands {
		if name := strings.TrimSpace(brandNote.ReplaceAllString(brand, "")); name != "" {
			out = append(out, name)
		}
	}
	return out
}

// releasePublisher is who put a release out: the indicia publisher without its legal tail, else the first cover mark.
func releasePublisher(release gcd.Release) string {
	if name := strings.TrimSpace(legalTail.ReplaceAllString(strings.TrimSpace(release.Publisher), "")); name != "" {
		return name
	}
	if brands := releaseBrands(release); len(brands) > 0 {
		return brands[0]
	}
	return ""
}

// ReleasesOfWeek implements media.WeeklyReleasing: one line per series and number, by publisher and title.
func (m Module) ReleasesOfWeek(ctx context.Context, categoryID int64, year, week int) (media.ReleaseWeek, error) {
	if m.Weekly == nil {
		return media.ReleaseWeek{}, media.ErrNotWired
	}
	releases, err := m.Weekly.Releases(ctx, year, week)
	if errors.Is(err, gcd.ErrSpent) {
		return media.ReleaseWeek{}, media.ErrSourceBusy
	}
	if err != nil {
		return media.ReleaseWeek{}, err
	}
	out := media.ReleaseWeek{Source: "comics.org", Items: []media.ReleasedItem{}}
	// "Acme" and "Acme Comics" are one group, under the longer name.
	names := map[string]string{}
	for _, release := range releases {
		if name := releasePublisher(release); name != "" {
			key := houseKeys(name)[0]
			if len(name) > len(names[key]) {
				names[key] = name
			}
		}
	}
	seen := map[[2]string]bool{}
	var candidates []media.AddCandidate
	var titles []string
	for _, release := range releases {
		id := strconv.Itoa(release.SeriesID)
		if seen[[2]string{id, release.Number}] {
			continue
		}
		seen[[2]string{id, release.Number}] = true
		publisher := releasePublisher(release)
		if publisher != "" {
			publisher = names[houseKeys(publisher)[0]]
		}
		out.Items = append(out.Items, media.ReleasedItem{Publisher: publisher, Title: release.SeriesName, Number: release.Number, Date: release.OnSale,
			CoverURL: release.Cover, Kind: AddKindSeries, Provider: ProviderGCD, ExternalID: id})
		candidates = append(candidates, media.AddCandidate{Provider: ProviderGCD, ExternalID: id})
		titles = append(titles, titleKey(release.SeriesName))
	}
	if err := m.markHeld(ctx, categoryID, out.Items, candidates, titles); err != nil {
		return media.ReleaseWeek{}, err
	}
	// Issues of no stated publisher are the week's magazines and small press: last.
	slices.SortStableFunc(out.Items, func(a, b media.ReleasedItem) int {
		return cmp.Or(cmp.Compare(min(len(b.Publisher), 1), min(len(a.Publisher), 1)), cmp.Compare(strings.ToLower(a.Publisher), strings.ToLower(b.Publisher)), cmp.Compare(titleKey(a.Title), titleKey(b.Title)), cmp.Compare(a.Number, b.Number))
	})
	return out, nil
}

// markHeld notes the works the library has by the same id, and the titles it has under another.
func (m Module) markHeld(ctx context.Context, categoryID int64, items []media.ReleasedItem, candidates []media.AddCandidate, titles []string) error {
	if len(items) == 0 {
		return nil
	}
	works, err := catalogSource{m.Service}.HeldWorks(ctx, candidates)
	if err != nil {
		return err
	}
	held, err := m.Service.Reader.TitlesMatching(ctx, MediaType, categoryID, titleKey, titles)
	if err != nil {
		return err
	}
	named := map[string]bool{}
	for _, title := range held {
		named[titleKey(title.Title)] = true
	}
	for index := range items {
		items[index].WorkID = works[index]
		items[index].SameName = items[index].WorkID == 0 && named[titles[index]]
	}
	return nil
}
