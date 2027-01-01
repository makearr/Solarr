package comic

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/acquiring/releasefacts"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsecomic"
	"github.com/makearr/Solarr/internal/identify/score"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
)

// ErrNotSearchable reports an item the comic search does not handle.
var ErrNotSearchable = works.ErrNotSearchable

// Search is the comic specialisation of the shared candidate pipeline: a wanted item is one kind of part of a series
// (its issues, annuals, volumes or chapters), and its parts are searched by number.
type Search struct {
	works.Deps
	Reader library.SeriesReader
	// KindOf answers a library's kind; nil takes Comics.
	KindOf func(categoryID int64) string
	// OptionOf answers one of the library's own settings; nil takes every fallback.
	OptionOf func(categoryID int64, key, fallback string) string
}

func (s Search) shared() works.Search[wanted] {
	return works.Search[wanted]{Name: MediaType, Spec: comicSpec{s}, Deps: s.Deps}
}

// SearchItem searches what one item is missing.
func (s Search) SearchItem(ctx context.Context, itemID int64, conns []judge.Conn, at time.Time) (judge.Result, error) {
	return s.shared().SearchPart(ctx, itemID, 0, conns, at)
}

// SearchPart implements works.Searcher: a part of an item is one whole-numbered issue, volume or chapter.
func (s Search) SearchPart(ctx context.Context, itemID int64, part int, conns []judge.Conn, at time.Time) (judge.Result, error) {
	return s.shared().SearchPart(ctx, itemID, part, conns, at)
}

// JudgeFeed judges releases a feed listed against one wanted item, exactly as a search's would be.
func (s Search) JudgeFeed(ctx context.Context, itemID int64, conn judge.Conn, raws []indexer.RawItem, at time.Time) (judge.Result, error) {
	return s.shared().JudgeFeed(ctx, itemID, conn, raws, at)
}

// Release sizes no real archive falls outside: a file of a few kilobytes is a stub, a single issue over 2 GiB a bundle.
const (
	releaseFloorBytes   = 1 << 20
	singleCeilingBytes  = 2 << 30
	maxSearchedPerQuery = 4
)

// wanted is what a search needs to know of the parts an item lacks.
type wanted struct {
	kind    string
	manga   bool
	title   string
	aliases []string
	year    int64
	// missing are the wanted parts by whole number; those with a decimal or a suffix are asked for by the pull of a
	// pack, not alone.
	missing map[int]string
	names   map[string]bool
	// dated are the parts' cover years by number.
	dated map[int]int64
	// single says the series has one issue or volume and no other, so a release of it need not state a number.
	single bool
	// volumes says the series' issues are its volumes, which releases number "v02".
	volumes bool
}

type comicSpec struct{ search Search }

// Wanted implements works.Spec: the monitored parts of the item's kind that have come out and have no file.
func (c comicSpec) Wanted(ctx context.Context, item librarydb.DesiredItem, only int, _ time.Time) (wanted, bool, error) {
	if item.SatisfactionKind != "SET" || item.MediaRef == "" {
		return wanted{}, false, ErrNotSearchable
	}
	s := c.search
	now := s.Clock.Now()
	detail, err := s.Reader.GetOf(ctx, MediaType, item.CategoryID, item.WorkID, now)
	if err != nil {
		return wanted{}, false, fmt.Errorf("series %d: %w", item.WorkID, err)
	}
	kind := KindComics
	if s.KindOf != nil {
		kind = s.KindOf(item.CategoryID)
	}
	w := wanted{kind: item.MediaRef, manga: isMangaKind(kind), title: detail.Summary.Title, aliases: detail.Aliases, year: detail.Summary.Year, missing: map[int]string{}, dated: map[int]int64{}, names: map[string]bool{}}
	for _, title := range append([]string{w.title}, w.aliases...) {
		if key := titleKey(title); key != "" {
			w.names[key] = true
		}
	}
	editionsSatisfy := s.OptionOf != nil && s.OptionOf(item.CategoryID, string(media.FileEditionSatisfies), EditionOff) == EditionOn
	listed := 0
	for _, part := range detail.Episodes {
		if kind, _, _ := strings.Cut(part.MediaRef, ":"); kind != PartChapter {
			listed++
		}
		if standsInEdition(editionsSatisfy, part) {
			continue
		}
		partKind, number, _ := strings.Cut(part.MediaRef, ":")
		whole, err := strconv.Atoi(number)
		if partKind != item.MediaRef || err != nil || whole < 0 || strconv.Itoa(whole) != number {
			continue
		}
		if year, _, _ := strings.Cut(part.Date, "-"); year != "" {
			w.dated[whole], _ = strconv.ParseInt(year, 10, 64)
		}
		aired := library.PartOut(part.AvailableAt, part.AvailableGrace, part.Date, "", now) || (part.AvailableAt == 0 && part.Date == "")
		switch {
		case only > 0:
			if whole == only {
				w.missing[whole] = number
			}
		case part.Monitored && !part.Present && aired:
			w.missing[whole] = number
		}
	}
	w.single = listed == 1
	w.volumes = !w.manga && (volumeTitled(detail.Episodes) || collectedFormat(detail.Summary.Fields[FieldFormat]))
	return w, len(w.missing) > 0, nil
}

// standsInEdition is a part a held collected edition stands for, with the library's setting on: it is not searched for.
func standsInEdition(setting bool, part library.SeriesEpisode) bool {
	return setting && part.InEdition != nil
}

// Owned implements works.Spec: a search fills gaps; upgrades are the cutoff check's.
func (comicSpec) Owned(wanted) map[int]score.Facts { return nil }

// Names implements works.Spec.
func (comicSpec) Names(w wanted) []string { return append([]string{w.title}, w.aliases...) }

// Queries implements works.Spec: the title with the number as releases print it, never a number alone; the bare title
// last, for packs.
func (comicSpec) Queries(w wanted) [][]judge.Query {
	title := releasefacts.CleanQuery(w.title)
	if title == "" {
		return nil
	}
	numbers := wantedNumbers(w)
	numbers = numbers[:min(len(numbers), maxSearchedPerQuery)]
	var plain, marked, dated []judge.Query
	for _, number := range numbers {
		switch w.kind {
		case PartVolume:
			plain = append(plain, text(fmt.Sprintf("%s v%02d", title, number)))
			marked = append(marked, text(fmt.Sprintf("%s Vol %d", title, number)), text(fmt.Sprintf("%s Volume %02d", title, number)))
		case PartChapter:
			plain = append(plain, text(fmt.Sprintf("%s c%03d", title, number)))
			marked = append(marked, text(fmt.Sprintf("%s Chapter %d", title, number)))
		case PartAnnual:
			plain = append(plain, text(fmt.Sprintf("%s Annual %03d", title, number)))
			marked = append(marked, text(fmt.Sprintf("%s Annual #%d", title, number)))
		default:
			if w.volumes {
				plain = append(plain, text(fmt.Sprintf("%s v%02d", title, number)))
			}
			plain = append(plain, text(fmt.Sprintf("%s %03d", title, number)))
			marked = append(marked, text(fmt.Sprintf("%s #%d", title, number)))
			if w.year > 0 {
				dated = append(dated, text(fmt.Sprintf("%s %03d %d", title, number, w.year)))
			}
		}
	}
	tiers := [][]judge.Query{plain, marked}
	if len(dated) > 0 {
		tiers = append(tiers, dated)
	}
	bare := title
	if w.year > 0 && !w.manga {
		bare = fmt.Sprintf("%s %d", title, w.year)
	}
	return append(tiers, []judge.Query{text(bare)})
}

func text(term string) judge.Query { return judge.Query{Function: "search", Text: term} }

// Read implements works.Spec: a release is wanted when it names the series (or an alias, in the year when it states
// one) and holds a wanted part, alone or in a range.
func (comicSpec) Read(w wanted, raw indexer.RawItem, conn judge.Conn, _ time.Time) (works.Release, bool) {
	claim := w.named(parsecomic.Parse(raw.Title))
	// A release often drops the title's article; its year then tells the series from a namesake.
	if !w.names[titleKey(claim.Series)] && (claim.Year == 0 || !w.names[titleKey("The "+claim.Series)]) {
		return works.Release{}, false
	}
	return w.read(claim, raw, conn)
}

// ReadFuzzy implements works.FuzzySpec: the series under a title written differently; its parts are read as ever.
func (comicSpec) ReadFuzzy(w wanted, raw indexer.RawItem, conn judge.Conn, _ time.Time) (works.Release, string, bool) {
	claim := w.named(parsecomic.Parse(raw.Title))
	name, ok := match.WrittenAs(claim.Series, w.spellings())
	if !ok {
		return works.Release{}, "", false
	}
	release, ok := w.read(claim, raw, conn)
	return release, "same words written differently: " + name, ok
}

// WiderNames implements works.FuzzySpec.
func (comicSpec) WiderNames(w wanted) []string { return w.spellings() }

func (w wanted) spellings() []string { return append([]string{w.title}, w.aliases...) }

// named reads a year at the series' end as part of the name where the wanted series is called so.
func (w wanted) named(claim parsecomic.Claim) parsecomic.Claim {
	if claim.SeriesWithYear != "" && w.names[titleKey(claim.SeriesWithYear)] {
		claim.Series, claim.Year = claim.SeriesWithYear, 0
	}
	return claim
}

// read is what a release of the series holds of the wanted parts.
func (w wanted) read(claim parsecomic.Claim, raw indexer.RawItem, conn judge.Conn) (works.Release, bool) {
	held := heldNumbers(w, claim)
	// A manga volume's year is its own edition's, not the series' first year.
	if claim.Year > 0 && w.year > 0 && !w.manga && !w.datedIn(claim.Year, held) {
		return works.Release{}, false
	}
	pack := claim.Complete && len(held) == 0
	if pack || (w.single && len(held) == 0 && claim.IssueNumber == "" && claim.Volume == 0 && claim.Chapter == "" && claim.Format != "annual") {
		held = wantedNumbers(w)
	}
	var parts []int
	for _, number := range held {
		if _, wantedPart := w.missing[number]; wantedPart {
			parts = append(parts, number)
		}
	}
	if len(parts) == 0 {
		return works.Release{}, false
	}
	return works.Release{
		Plausible: func(decision *model.Decision) { requirePlausibleArchiveSize(decision, raw.SizeBytes, len(held), pack) },
		Facts:     ReleaseFacts(claim, raw, conn.Impl), ReleaseGroup: claim.Group, Revision: revisionOf(claim),
		Parts: parts, Held: len(held), Share: float64(len(parts)) / float64(len(w.missing)),
	}, true
}

// datedIn says year is the series' or a named part's: a release states either the volume's year or the issue's cover year.
func (w wanted) datedIn(year int, parts []int) bool {
	near := func(other int64) bool { return other > 0 && int64(year)-other <= 1 && other-int64(year) <= 1 }
	return near(w.year) || slices.ContainsFunc(parts, func(part int) bool { return near(w.dated[part]) })
}

// requirePlausibleArchiveSize rejects an accepted release whose size cannot be its named parts: a stub per part, or a
// single issue the size of a bundle; a pack of the complete series holds more than the parts wanted of it.
func requirePlausibleArchiveSize(decision *model.Decision, sizeBytes int64, parts int, pack bool) {
	if sizeBytes <= 0 || parts <= 0 || decision.Outcome != model.OutcomeAccept {
		return
	}
	perPart := sizeBytes / int64(parts)
	switch {
	case perPart < releaseFloorBytes:
		decision.Outcome = model.OutcomeReject
		decision.Rejections = append(decision.Rejections, model.Rejection{Rule: works.RuleImplausibleSize, Field: "size",
			Wanted: fmt.Sprintf("at least %d bytes a part", releaseFloorBytes), Got: fmt.Sprintf("about %d bytes a part", perPart)})
	case parts == 1 && !pack && sizeBytes > singleCeilingBytes:
		decision.Outcome = model.OutcomeReject
		decision.Rejections = append(decision.Rejections, model.Rejection{Rule: works.RuleImplausibleSize, Field: "size",
			Wanted: fmt.Sprintf("at most %d bytes for one part", singleCeilingBytes), Got: fmt.Sprintf("%d bytes", sizeBytes)})
	}
}

// wantedNumbers are the wanted parts' whole numbers in order: what a pack of the complete series brings.
func wantedNumbers(w wanted) []int { return slices.Sorted(maps.Keys(w.missing)) }

// heldNumbers are the whole numbers of the wanted kind a release names.
func heldNumbers(w wanted, claim parsecomic.Claim) []int {
	var numbers []int
	switch {
	case w.kind == PartIssue && w.volumes && len(volumeOf(claim)) > 0:
		return volumeOf(claim)
	case w.kind == PartVolume && claim.Volume > 0 && claim.Chapter == "":
		for n := claim.Volume; n <= max(claim.Volume, claim.VolumeEnd) && n-claim.Volume < maxRange; n++ {
			numbers = append(numbers, n)
		}
	case w.kind == PartChapter && claim.Chapter != "":
		for _, number := range numbersBetween(claim.Chapter, claim.ChapterEnd) {
			if n, err := strconv.Atoi(number); err == nil {
				numbers = append(numbers, n)
			}
		}
	case (w.kind == PartIssue && claim.Format != "annual" || w.kind == PartAnnual && claim.Format == "annual") && claim.IssueNumber != "":
		for _, number := range numbersBetween(claim.IssueNumber, claim.IssueEnd) {
			if n, err := strconv.Atoi(number); err == nil {
				numbers = append(numbers, n)
			}
		}
	}
	return numbers
}

// ReleaseFacts stands what a release name claims in for the facts a profile judges: its archive format, source and group.
func ReleaseFacts(claim parsecomic.Claim, raw indexer.RawItem, impl string) score.Facts {
	var languages []string
	if claim.Language != "" {
		languages = []string{claim.Language}
	}
	return score.Facts{
		Release: score.ReleaseFacts{Title: raw.Title, ReleaseGroup: claim.Group, Seeders: raw.Seeders, Leechers: raw.Peers, Protocol: judge.ProtocolFor(impl), DownloadVolumeFactor: raw.DownloadVolumeFactor, PeerBytesPerSec: raw.PeerBytesPerSec},
		File: score.FileFacts{
			Extension: claim.Extension, Container: claim.Extension, Source: claim.Source, ReleaseGroup: claim.Group,
			ProperRepack: revisionOf(claim) > 1, AudioLanguages: languages,
		},
	}
}

// revisionOf is 2 for a comic release its name calls corrected.
func revisionOf(claim parsecomic.Claim) int {
	if claim.Edition == "repack" || claim.Edition == "proper" || claim.Edition == "fixed" {
		return 2
	}
	return 1
}
