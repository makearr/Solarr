package importjob

import (
	"context"
	"log/slog"
	"math"
	"slices"
	"strings"

	importbatch "github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/filekind"
)

// Library is one library a Best match import may route a unit to (documentation/guide/importing.md).
type Library struct {
	CategoryID int64
	MediaType  string
	// General is a library no rule narrows, neither its kind's rules nor a rating limit: a type's unit goes there first.
	General bool
	// LibraryID is the first category of the library this one belongs to (itself when it is the first); the types of one
	// library share it.
	LibraryID int64
	// Rank is the library's priority, lower first, which chooses among several of one type.
	Rank int64
}

// routed is one walked unit with the files its library's type takes, where it is placed and what places it.
type routed struct {
	unit inspect.Unit
	// own is the library the unit itself was routed to, recorded on its row; nil follows the session's.
	own       *int64
	category  *int64
	mediaType string
	importer  importbatch.Importer
	// skip is why no library takes the unit; "" for one that is handed to its importer.
	skip string
	// hold is why a screening type claimed the unit while the session chose another library: it waits for a person.
	hold string
}

// routeBySession hands every unit to the session's library, or to the unassigned type while it has none. A library of
// several types (series and films on one root) gives each unit to the type that fits it best, the session's own on a tie.
func (j *Job) routeBySession(categoryID *int64, batch []inspect.Unit) []routed {
	importer, mediaType := j.importerFor(categoryID)
	members := j.membersOf(categoryID)
	routes := make([]routed, len(batch))
	for i, unit := range batch {
		routes[i] = routed{unit: narrowFor(importer, unit), category: categoryID, mediaType: mediaType, importer: importer}
		if len(members) < 2 {
			continue
		}
		holding := holding(j.importers, members, unit)
		fitting, tied := j.bestFit(holding, unit)
		if fitting == "" || tied || fitting == mediaType {
			continue
		}
		memberID := chooseLibrary(holding, fitting)
		fitter := j.importers[fitting]
		routes[i] = routed{unit: narrowFor(fitter, unit), own: &memberID, category: &memberID, mediaType: fitting, importer: fitter}
	}
	return routes
}

// membersOf is the libraries of the types the session's library holds; none for a session without a library or a
// library of one type.
func (j *Job) membersOf(categoryID *int64) []Library {
	if categoryID == nil {
		return nil
	}
	all := j.routableLibraries()
	var head int64
	for _, one := range all {
		if one.CategoryID == *categoryID {
			head = one.LibraryID
		}
	}
	if head == 0 {
		return nil
	}
	var members []Library
	for _, one := range all {
		if one.LibraryID == head {
			members = append(members, one)
		}
	}
	return members
}

// routeByFit is Best match: each unit goes to a library of the type that fits it best; a tie between types leaves it
// to the unassigned type, as a session without a library, and a unit no type fits is skipped.
func (j *Job) routeByFit(libraries []Library, batch []inspect.Unit) []routed {
	routes := make([]routed, len(batch))
	for i, unit := range batch {
		holding := holding(j.importers, libraries, unit)
		mediaType, tied := j.bestFit(holding, unit)
		switch {
		case tied:
			routes[i] = j.routeBySession(nil, []inspect.Unit{unit})[0]
			if routes[i].importer == nil {
				routes[i].skip = importbatch.ReasonNoLibraryFits
			}
		case mediaType == "":
			routes[i] = routed{unit: unit, mediaType: j.unassigned, skip: j.whyNoneFits(holding, unit)}
		default:
			categoryID := chooseLibrary(holding, mediaType)
			importer := j.importers[mediaType]
			routes[i] = routed{
				unit: narrowFor(importer, unit), own: &categoryID, category: &categoryID, mediaType: mediaType, importer: importer,
			}
		}
	}
	return routes
}

// splitByFit tells two works in one folder apart by their files' names for a Best match import, whose walk reads no
// type's names: each unit is split as the type that takes it would. The same files always split the same, so a resumed
// walk finds its units again.
func (j *Job) splitByFit(libraries []Library, root string, batch []inspect.Unit) []inspect.Unit {
	routes := j.routeByFit(libraries, batch)
	units := make([]inspect.Unit, 0, len(batch))
	for i, unit := range batch {
		named, ok := routes[i].importer.(importbatch.NameEvidence)
		if !ok || routes[i].skip != "" {
			units = append(units, unit)
			continue
		}
		units = append(units, inspect.SplitNamed(unit, named.InspectNames(root))...)
	}
	return units
}

// bestFit is the media type among the libraries' whose importer fits the unit best, "" when none does; tied says two
// types fit it equally well.
func (j *Job) bestFit(libraries []Library, unit inspect.Unit) (mediaType string, tied bool) {
	var best float64
	var seen []string
	for _, library := range libraries {
		if slices.Contains(seen, library.MediaType) {
			continue
		}
		seen = append(seen, library.MediaType)
		importer := j.importers[library.MediaType]
		fitter, ok := importer.(importbatch.Fitter)
		if !ok {
			continue
		}
		narrowed := narrowFor(importer, unit)
		if len(narrowed.Media) == 0 {
			continue
		}
		fit := fitter.Fit(narrowed)
		switch {
		case fit > best:
			best, mediaType, tied = fit, library.MediaType, false
		case fit == best && fit > 0:
			tied = true
		}
	}
	return mediaType, tied
}

// holding is the libraries a unit may be asked of: all of them, but for video alone only those that can hold video, so
// no provider that cannot have it learns the file's name.
func holding(importers map[string]importbatch.Importer, libraries []Library, unit inspect.Unit) []Library {
	notVideo := func(file inspect.File) bool { return filekind.Of(file.RelPath) != filekind.Video }
	if len(unit.Media) == 0 || slices.ContainsFunc(unit.Media, notVideo) {
		return libraries
	}
	return slices.DeleteFunc(slices.Clone(libraries), func(library Library) bool {
		holder, ok := importers[library.MediaType].(importbatch.VideoHolder)
		return !ok || !holder.HoldsVideo(library.CategoryID)
	})
}

// whyNoneFits tells a unit that is only too small for its type from one no library's type takes.
func (j *Job) whyNoneFits(libraries []Library, unit inspect.Unit) string {
	for _, library := range libraries {
		importer := j.importers[library.MediaType]
		fitter, ok := importer.(importbatch.Fitter)
		if ok && len(narrowFor(importer, unit).Media) == 0 && fitter.Fit(unit) > 0 {
			return importbatch.ReasonTooSmall
		}
	}
	return importbatch.ReasonNoLibraryFits
}

// chooseLibrary is the library of a type a unit goes to: a general one before one its rules narrow, then by priority.
// routeByRules records a unit in the library its media type's rules name, when that is not the one the group went to.
func (j *Job) routeByRules(mediaType string, from int64) func(context.Context, int64, importbatch.Facts) int64 {
	if j.rules == nil {
		return nil
	}
	return func(ctx context.Context, unitID int64, facts importbatch.Facts) int64 {
		categoryID, err := j.rules(ctx, mediaType, facts)
		if err == nil && categoryID != 0 && categoryID != from {
			err = j.sessions.SetUnitCategory(ctx, unitID, categoryID)
		}
		if err != nil {
			j.logger.Warn("import: library rules not applied", slog.Int64("unit_id", unitID), slog.Any("error", err))
			return 0
		}
		return categoryID
	}
}

func chooseLibrary(libraries []Library, mediaType string) int64 {
	var chosen *Library
	for i := range libraries {
		candidate := &libraries[i]
		if candidate.MediaType != mediaType {
			continue
		}
		if chosen == nil || preferred(*candidate, *chosen) {
			chosen = candidate
		}
	}
	return chosen.CategoryID
}

func preferred(a, b Library) bool {
	if a.General != b.General {
		return a.General
	}
	if a.Rank != b.Rank {
		return a.Rank < b.Rank
	}
	return a.CategoryID < b.CategoryID
}

// narrowFor is the unit as a walk with the importer's own options would have found it.
func narrowFor(importer importbatch.Importer, unit inspect.Unit) inspect.Unit {
	floor, books := typeWalk(importer)
	return inspect.Narrow(unit, floor, books)
}

// typeWalk is an importer's size floor (0 for the default) and whether it takes ebook files.
func typeWalk(importer importbatch.Importer) (floor int64, books bool) {
	if sized, ok := importer.(importbatch.SizeFloor); ok {
		floor = sized.MediaSizeFloorBytes()
	}
	if takes, ok := importer.(importbatch.BookFiles); ok {
		books = takes.TakesBookFiles()
	}
	return floor, books
}

// loosestWalk is a walk that keeps every file any of the libraries' types, or the unassigned one, would count as media;
// each unit is narrowed to its own type's once routed.
func (j *Job) loosestWalk(libraries []Library) (floor int64, books bool) {
	floor = inspect.DefaultMediaSizeFloorBytes
	consider := func(importer importbatch.Importer) {
		if importer == nil {
			return
		}
		typeFloor, typeBooks := typeWalk(importer)
		if typeFloor <= 0 {
			typeFloor = inspect.DefaultMediaSizeFloorBytes
		}
		floor, books = min(floor, typeFloor), books || typeBooks
	}
	consider(j.importers[j.unassigned])
	for _, library := range libraries {
		consider(j.importers[library.MediaType])
	}
	return floor, books
}

// namesItsType says the unit's name claims its own type outright (a scene saying XXX): another type matching its words is a namesake.
func namesItsType(importer importbatch.Importer, unit inspect.Unit) bool {
	fitter, ok := importer.(importbatch.Fitter)
	return ok && fitter.Fit(unit) >= importbatch.FitDecisive
}

// everyType asks fallbacks for all the types that could take a unit.
const everyType = math.MaxInt

// maxFallbackTypes bounds the other media types a unit nothing was found for is offered to; one its own type found
// candidates for is offered to the best fitting other type only, each a provider lookup more.
const (
	maxFallbackTypes  = 3
	maxSecondOpinions = 1
)

// fallbacks are the other types that could take a unit its first type held weakly, best fit first, then the libraries' order;
// a type claiming it only loosely (a series for any video) is asked too, since no loose match clears secondOpinionFloor.
// A video alone is offered only to libraries that hold video.
func fallbacks(importers map[string]importbatch.Importer, libraries []Library, unit inspect.Unit, tried string, limit int) []routed {
	type option struct {
		route routed
		fit   float64
	}
	var options []option
	var seen []string
	libraries = holding(importers, libraries, unit)
	for _, library := range libraries {
		if library.MediaType == tried || slices.Contains(seen, library.MediaType) {
			continue
		}
		seen = append(seen, library.MediaType)
		importer := importers[library.MediaType]
		if importer == nil {
			continue
		}
		narrowed := narrowFor(importer, unit)
		if len(narrowed.Media) == 0 {
			continue
		}
		var fit float64
		if fitter, ok := importer.(importbatch.Fitter); ok {
			fit = fitter.Fit(narrowed)
		}
		// A type that claims nothing is asked only for video, which a lookup by names can still find.
		if _, isVideo := inspect.LargestVideo(narrowed); fit == 0 && !isVideo {
			continue
		}
		categoryID := chooseLibrary(libraries, library.MediaType)
		options = append(options, option{fit: fit, route: routed{unit: narrowed, own: &categoryID, category: &categoryID, mediaType: library.MediaType, importer: importer}})
	}
	slices.SortStableFunc(options, func(a, b option) int {
		switch {
		case a.fit > b.fit:
			return -1
		case a.fit < b.fit:
			return 1
		}
		return 0
	})
	routes := make([]routed, 0, min(len(options), limit))
	for _, found := range options[:min(len(options), limit)] {
		routes = append(routes, found.route)
	}
	return routes
}

// screenRoutes lets each type that screens (batch.Screener) with a library of its own claim the units routed to other
// types before any of them commits: a session without a library hands the unit to the claimant, a session that chose
// another library holds it for a person.
func (j *Job) screenRoutes(ctx context.Context, sourcePath string, sessionHasLibrary bool, routes []routed) {
	libraries := j.routableLibraries()
	for mediaType, importer := range j.importers {
		screener, ok := importer.(importbatch.Screener)
		if !ok || !slices.ContainsFunc(libraries, func(library Library) bool { return library.MediaType == mediaType }) {
			continue
		}
		categoryID := chooseLibrary(libraries, mediaType)
		for i := range routes {
			route := &routes[i]
			if route.importer == nil || route.skip != "" || route.hold != "" || route.mediaType == mediaType {
				continue
			}
			why := screener.Screen(ctx, categoryID, sourcePath, narrowFor(importer, route.unit))
			switch {
			case why == "":
			case sessionHasLibrary:
				route.hold = "looks like " + withArticle(mediaType) + " release (" + why + "), which this library does not take"
			default:
				*route = routed{unit: narrowFor(importer, route.unit), own: &categoryID, category: &categoryID, mediaType: mediaType, importer: importer}
			}
		}
	}
}

// withArticle puts "a" or "an" before a media type's name.
func withArticle(name string) string {
	if strings.ContainsRune("aeiou", rune(name[0])) {
		return "an " + name
	}
	return "a " + name
}
