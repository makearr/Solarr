package adult

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parseadult"
	"github.com/makearr/Solarr/internal/identify/titlekey"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/keyedlock"
)

// Excluded is what Resolve answers for a scene a person removed and asked not to see again: not a place to put the
// file, and not something to queue for review either.
const Excluded = works.Excluded

// rankedWell is how far down a provider's own ranking an exact hit may sit and still be taken.
const rankedWell = 3

// Categories is the library settings a resolver reads.
type Categories interface {
	Category(id int64) (settings.Category, bool)
	ProfileFor(category settings.Category, fallback int64) int64
}

// Resolver finds the scene a file is: a fingerprint a server knows, a title of a scene the library holds, or a single
// exact title hit at the providers, which it adds. Anything less clear is a person's decision.
type Resolver struct {
	Service          Service
	Logger           *slog.Logger
	DefaultProfileID int64
	Categories       Categories
	Locks            *keyedlock.Locks
	// Enrich asks a created work's slow providers afterwards; nil asks none.
	Enrich func(ctx context.Context, workID int64)
	// Threshold is import.auto_commit_confidence; nil takes its default.
	Threshold func() float64
	// Listed keeps what IDENTIFY read of a scene it names for ENSURE, which then adds it without asking a provider again; nil keeps nothing.
	Listed *works.PendingAdds[ListedScene]
	// Lists say what a name the library does not hold stands for; nil knows nothing.
	Lists works.ListedLookup
}

var _ batch.WorkAdder = Resolver{}

// ListedScene is what the resolver read of a scene it will add.
type ListedScene struct {
	ids  IDs
	hint Hint
	seed *Scene
}

// NewListedScenes is the store a Resolver keeps what it read of the scenes it will add in.
func NewListedScenes() *works.PendingAdds[ListedScene] { return works.NewPendingAdds[ListedScene]() }

func idKey(ids IDs) (model.ExternalID, bool) {
	switch {
	case ids.StashDB != "":
		return model.ExternalID{Provider: ProviderStashDB, ExternalID: ids.StashDB}, true
	case ids.ThePornDB != "":
		return model.ExternalID{Provider: ProviderThePornDB, ExternalID: ids.ThePornDB}, true
	case ids.FansDB != "":
		return model.ExternalID{Provider: ProviderFansDB, ExternalID: ids.FansDB}, true
	}
	return model.ExternalID{}, false
}

// Resolve answers the work a parsed name (and the file's oshash, when it has one) is: 0 when it could not be placed,
// in which case the candidates say what was considered, or Excluded.
func (r Resolver) Resolve(ctx context.Context, categoryID int64, info parseadult.Info, oshash string) (int64, *model.ExternalID, []model.Identification) {
	var known map[string][]Scene
	if oshash != "" {
		known = r.Service.ByFingerprints(ctx, categoryID, []string{oshash})
	}
	return r.ResolveKnown(ctx, categoryID, info, oshash, known, nil)
}

// ResolveKnown is Resolve with the fingerprints already asked: known holds what the servers said of a batch's oshashes,
// phash the scenes listed near the file's phash. An exact phash places the file as an oshash does, unless it names
// another scene than the oshash; nearer ones are offered for review.
func (r Resolver) ResolveKnown(ctx context.Context, categoryID int64, info parseadult.Info, oshash string, known map[string][]Scene, phash []PhashHit) (int64, *model.ExternalID, []model.Identification) {
	if r.Locks != nil {
		defer r.Locks.Lock(strconv.FormatInt(categoryID, 10) + "|" + NameKey(info.Studio) + "|" + NameKey(info.Title) + "|" + info.Date + "|" + oshash)()
	}
	info.PrefixStudio = r.prefixStudio(ctx, info.Title)
	exact := exactPhash(phash)
	if scene, found := sceneOfHash(known[oshash], info, r.Threshold); found {
		if phashContradicts(scene, exact) {
			return 0, nil, append(r.identifications([]Candidate{candidateOf(scene)}), phashIdentifications(phash, info.DurationSec)...)
		}
		if id, external := r.sceneByIDs(ctx, scene.IDs, Hint{Title: scene.Title, Studio: scene.Studio, Date: scene.Date}, nil, 1); id != 0 || external != nil {
			return id, external, nil
		}
	} else if scene, found := sceneOfHash(exact, info, r.Threshold); found {
		if id, external := r.sceneByIDs(ctx, scene.IDs, Hint{Title: scene.Title, Studio: scene.Studio, Date: scene.Date}, nil, 1); id != 0 || external != nil {
			return id, external, nil
		}
	}
	byPhash := phashIdentifications(phash, info.DurationSec)
	if strings.TrimSpace(info.Title) == "" {
		return 0, nil, byPhash
	}
	if id, found := r.inLibrary(ctx, categoryID, info); found {
		return id, nil, nil
	}
	// Stops at the first provider that settles it; a film may need the numbered scenes of a later one, so a movies library asks all.
	settled := func(found []Candidate) bool {
		_, isFilm := filmOf(found, info)
		_, confidence, ok := pickCandidate(found, info)
		return !isFilm && ok && confidence == model.FolderExactMatch && model.AcceptsFolderMatch(confidence, r.Threshold)
	}
	if r.wantsFilms(categoryID) {
		settled = nil
	}
	candidates, listed := r.settledByDay(categoryID, info, settled)
	var err error
	if !listed {
		candidates, err = r.Service.SearchUntil(ctx, categoryID, Query{Title: info.Title, Studio: info.Studio, Date: info.Date, DayOnly: info.Date != "", ScenesOnly: !r.wantsFilms(categoryID)}, searchLimit, settled)
	}
	// The text search finds what a day cannot: a listing a day or two off, or a title the filter does not match.
	if _, _, ok := pickCandidate(candidates, info); err == nil && info.Date != "" && !ok {
		candidates, err = r.Service.SearchUntil(ctx, categoryID, Query{Title: info.Title, Studio: info.Studio, Date: info.Date, ScenesOnly: !r.wantsFilms(categoryID)}, searchLimit, settled)
	}
	if err != nil {
		r.warn("scene lookup failed", info.Title, err)
		return 0, nil, byPhash
	}
	candidates = r.listed(ctx, categoryID, info, candidates)
	// A whole film beside its numbered scenes is a person's call, however well one scene's title fits.
	film, isFilm := filmOf(candidates, info)
	if pick, confidence, ok := pickCandidate(candidates, info); !isFilm && ok && model.AcceptsFolderMatch(confidence, r.Threshold) {
		if id, external := r.sceneByIDs(ctx, pick.IDs, Hint{Title: pick.Title, Studio: pick.Studio, Date: pick.Date}, &pick.Listed, confidence); id != 0 || external != nil {
			return id, external, nil
		}
	}
	if isFilm {
		r.logPick(info, candidates, "film_offer")
		return 0, nil, slices.Concat(byPhash, []model.Identification{film.identification()}, r.identifications(candidates))
	}
	r.logPick(info, candidates, "")
	return 0, nil, append(byPhash, r.fitted(candidates, info)...)
}

// sceneOfHash is the scene a hash stands for: the only one a server holds under it, else the one the file's name agrees with.
func sceneOfHash(hits []Scene, info parseadult.Info, threshold func() float64) (Scene, bool) {
	if len(hits) < 2 {
		if len(hits) == 0 {
			return Scene{}, false
		}
		return hits[0], true
	}
	candidates := make([]Candidate, len(hits))
	for i, hit := range hits {
		candidates[i] = candidateOf(hit)
	}
	pick, confidence, ok := pickCandidate(candidates, info)
	return pick.Listed, ok && model.AcceptsFolderMatch(confidence, threshold)
}

// candidateOf is a listed scene as a search candidate.
func candidateOf(scene Scene) Candidate {
	return Candidate{IDs: scene.IDs, Title: scene.Title, Studio: scene.Studio, Date: scene.Date, Year: scene.Year, DurationSec: scene.DurationSec, Listed: scene}
}

// settledByDay answers from the day listings a batch fetched ahead when they alone settle the file: no provider, however
// early in the order, is then searched for it.
func (r Resolver) settledByDay(categoryID int64, info parseadult.Info, settled func([]Candidate) bool) ([]Candidate, bool) {
	if settled == nil || info.Date == "" {
		return nil, false
	}
	found := r.Service.ListedOn(categoryID, info.Title, info.Date, searchLimit)
	if !settled(found) {
		return nil, false
	}
	return found, true
}

// kindMovies is the library kind of whole films.
const kindMovies = "movies"

// wantsFilms says a library holds whole films, whose files a single scene's title can seem to name.
func (r Resolver) wantsFilms(categoryID int64) bool {
	if r.Categories == nil {
		return false
	}
	category, found := r.Categories.Category(categoryID)
	return found && category.Kind == kindMovies
}

func (r Resolver) warn(message, title string, err error) {
	if r.Logger != nil {
		r.Logger.Warn(message, slog.String("media_type", MediaType), slog.String("title", title), slog.Any("error", err))
	}
}

// ByIDs places a scene a person named by its ids: the one held under any of them, else the one added from them.
func (r Resolver) ByIDs(ctx context.Context, categoryID int64, ids IDs, hint Hint) int64 {
	id, external := r.sceneByIDs(ctx, ids, hint, nil, 1)
	if external == nil {
		return id
	}
	added, _, err := r.EnsureWork(ctx, categoryID, *external, "")
	if err != nil {
		return 0
	}
	return added
}

// sceneByIDs is the scene held under any of the ids, Excluded for one a person removed, else the id to add it from.
func (r Resolver) sceneByIDs(ctx context.Context, ids IDs, hint Hint, seed *Scene, confidence float64) (int64, *model.ExternalID) {
	if id, held := r.Service.WorkByIDs(ctx, ids); held {
		return id, nil
	}
	if r.Service.IsExcluded(ctx, ids) {
		return Excluded, nil
	}
	external, ok := idKey(ids)
	if !ok {
		return 0, nil
	}
	external.Confidence = confidence
	external.Title, external.Date, external.Creator = hint.Title, hint.Date, hint.Studio
	r.Listed.Keep(external, ListedScene{ids: ids, hint: hint, seed: seed})
	return 0, &external
}

// inLibrary finds the one scene the library holds under this title, in a year that agrees when both are known. A file
// with a day is left to the providers: a studio's scenes of one title come day after day, which the titles cannot tell apart.
func (r Resolver) inLibrary(ctx context.Context, categoryID int64, info parseadult.Info) (int64, bool) {
	if id, found := r.heldByCode(ctx, categoryID, info.Code); found {
		return id, true
	}
	if info.Date != "" {
		return 0, false
	}
	wanted := NameKey(info.Title)
	titles, err := r.Service.Reader.TitlesMatching(ctx, MediaType, categoryID, NameKey, []string{wanted})
	if err != nil {
		return 0, false
	}
	var found []int64
	for _, held := range titles {
		if NameKey(held.Title) != wanted {
			continue
		}
		if info.Year != 0 && held.Year != 0 && int(held.Year) != info.Year {
			continue
		}
		if len(found) == 0 || found[len(found)-1] != held.WorkID {
			found = append(found, held.WorkID)
		}
	}
	if len(found) == 1 {
		return found[0], true
	}
	if len(found) > 1 {
		return 0, false
	}
	return works.FuzzyHeld(ctx, r.Service.Reader, MediaType, categoryID, []string{info.Title}, func(held library.SeriesTitle) bool {
		return info.Year == 0 || held.Year == 0 || int(held.Year) == info.Year
	})
}

// heldByCode is the one scene of the library with the code the name carries.
func (r Resolver) heldByCode(ctx context.Context, categoryID int64, code string) (int64, bool) {
	if code == "" {
		return 0, false
	}
	coded, err := r.Service.Reader.DatedOf(ctx, MediaType, categoryID, FieldCode)
	if err != nil {
		return 0, false
	}
	var found []int64
	for _, one := range coded {
		if parseadult.CodeKey(one.Field) == code && !slices.Contains(found, one.WorkID) {
			found = append(found, one.WorkID)
		}
	}
	if len(found) != 1 {
		return 0, false
	}
	return found[0], true
}

// EnsureWork implements batch.WorkAdder: it stores the scene with the library's profile and monitoring, from what
// IDENTIFY read of it when that is kept.
func (r Resolver) EnsureWork(ctx context.Context, categoryID int64, external model.ExternalID, asked string) (int64, bool, error) {
	asked = cmp.Or(asked, batch.AskedMonitor(ctx))
	scene, kept := r.Listed.Take(external)
	if !kept {
		ids, ok := NamedIDs(external.Provider, external.ExternalID)
		if !ok {
			return 0, false, fmt.Errorf("%w: %s %q is not a scene id", media.ErrInvalidAdd, external.Provider, external.ExternalID)
		}
		scene = ListedScene{ids: ids}
	}
	profile, monitor := r.addChoices(categoryID)
	switch asked {
	case batch.MonitorNone, batch.MonitorFuture:
		monitor = MonitorNone
	case batch.MonitorAll, string(MonitorScene):
		monitor = MonitorScene
	}
	var result AddResult
	_, _, err := media.AddFast(ctx, r.Enrich, func(ctx context.Context) (int64, bool, error) {
		var err error
		result, err = r.Service.Add(ctx, AddRequest{IDs: scene.ids, Hint: scene.hint, CategoryID: categoryID, ProfileID: profile, Monitor: monitor, Quick: true, Seed: scene.seed})
		return result.WorkID, result.Created, err
	})
	if err != nil {
		r.warn("scene could not be added", external.ExternalID, err)
		return 0, false, err
	}
	r.Service.Reader.ForgetTitles(MediaType, categoryID)
	return result.WorkID, result.Created, nil
}

// prefixStudio is the studio whose other name stands before the dash of "Series - Title".
func (r Resolver) prefixStudio(ctx context.Context, title string) string {
	head, _, found := strings.Cut(title, " - ")
	if !found || studioKey(head) == "" {
		return ""
	}
	name, err := r.Service.Reader.StudioAlsoKnownAs(ctx, head)
	if err != nil {
		r.warn("studio alias", head, err)
	}
	return name
}

// ofNamedStudio reads "Studio - Title" as that studio's title when a candidate is of that studio, and asks only its scenes.
func ofNamedStudio(candidates []Candidate, info parseadult.Info) (parseadult.Info, []Candidate) {
	head, rest, found := strings.Cut(info.Title, " - ")
	// A name's own studio none of the hits carry is a network's, and the words before the dash then name the site.
	named := info.Studio != "" && slices.ContainsFunc(candidates, func(candidate Candidate) bool { return studioKey(candidate.Studio) == studioKey(info.Studio) })
	if !found || named || studioKey(head) == "" {
		return info, candidates
	}
	of := func(studio string) []Candidate {
		return slices.DeleteFunc(slices.Clone(candidates), func(candidate Candidate) bool { return studioKey(candidate.Studio) != studioKey(studio) })
	}
	own := of(head)
	if len(own) == 0 && info.PrefixStudio != "" {
		head, own = info.PrefixStudio, of(info.PrefixStudio)
	}
	// A name of several of the studio's scenes' performers is who is in it, not which scene it is.
	features := 0
	for _, candidate := range own {
		if slices.ContainsFunc(candidate.Performers, func(performer string) bool { return NameKey(performer) == NameKey(rest) }) {
			features++
		}
	}
	if len(own) == 0 || features > 1 {
		return info, candidates
	}
	info.Studio, info.Title = head, rest
	return info, own
}

// pickCandidate chooses the one of the provider's top few that is the named scene: the same title and, where both
// know the day, the same day. Two such hits are told apart by the day, and two on one day are one scene listed twice.
func pickCandidate(candidates []Candidate, info parseadult.Info) (Candidate, float64, bool) {
	if coded := ofCode(candidates, info.Code); len(coded) > 0 {
		return ofStudio(coded, info), model.FolderExactMatch, true
	}
	info, candidates = ofNamedStudio(candidates, info)
	// A hit numbered otherwise than the file is another scene of the studio, whatever its title says.
	candidates = slices.DeleteFunc(slices.Clone(candidates), func(candidate Candidate) bool { return numberingDiffers(candidate, info) })
	// The title on the day wherever the provider ranks it: a studio's numbered scenes push the right day past the top.
	// A title that only continues the file's ("Title, Scene #01") is a listing of the same scene, but the plain title is it.
	var onTheDay, plain []Candidate
	for _, candidate := range candidates {
		if info.Date == "" || candidate.Date != info.Date || !candidate.named(info, true) {
			continue
		}
		onTheDay = append(onTheDay, candidate)
	}
	// "BTS-Title" is not "Title": an extra answers for the scene only when the day lists nothing prefixed as the file is.
	alike := slices.DeleteFunc(slices.Clone(onTheDay), func(candidate Candidate) bool {
		return extraPrefix.MatchString(candidate.Title) != extraPrefix.MatchString(info.Title)
	})
	if len(alike) > 0 {
		onTheDay = alike
	}
	// One of the other sort alone is never exact, so no list of it ends the search before the scene itself may be heard of.
	for _, candidate := range alike {
		if candidate.named(info, false) {
			plain = append(plain, candidate)
		}
	}
	if len(plain) > 0 {
		return ofStudio(plain, info), model.FolderExactMatch, true
	}
	if len(onTheDay) > 0 {
		return ofStudio(onTheDay, info), model.FolderLooseMatch, true
	}
	var named []Candidate
	offByDays := false
	siblingDays := siblingDays(candidates, info)
	for _, candidate := range candidates {
		if candidate.Rank >= rankedWell {
			continue
		}
		near := false
		if info.Date != "" && candidate.Date != "" && info.Date != candidate.Date {
			// A site's date and a file's differ by a day or two across time zones; only an identical title may bridge it,
			// and not when the studio has the same title on other days: the file's own day is then missing, not off.
			if siblingDays || !withinDays(info.Date, candidate.Date, dateToleranceDays) || !candidate.named(info, false) {
				continue
			}
			near = true
		}
		sameDay := info.Date != "" && info.Date == candidate.Date
		if candidate.named(info, sameDay) {
			named = append(named, candidate)
			offByDays = offByDays || near
		}
	}
	if len(named) == 1 {
		if offByDays {
			return named[0], model.FolderLooseMatch, true
		}
		return named[0], model.FolderExactMatch, true
	}
	// With no day, the same title in the same year from the same studio is the same listing again.
	for _, candidate := range named {
		if info.Year != 0 && candidate.Year == info.Year && info.Studio != "" && studioKey(candidate.Studio) == studioKey(info.Studio) {
			return candidate, model.FolderLooseMatch, true
		}
	}
	if pick, ok := pickByWordSet(candidates, info); ok {
		return pick, model.FolderLooseMatch, true
	}
	if pick, confidence, ok := pickByDayAndPerformer(candidates, info); ok {
		return pick, confidence, true
	}
	return pickByTitleTail(candidates, info)
}

// pickByWordSet is the one scene of the file's studio on the file's day whose title holds the same words in another
// order (performers listed the other way round); two such scenes are not told apart.
func pickByWordSet(candidates []Candidate, info parseadult.Info) (Candidate, bool) {
	if info.Date == "" || info.Studio == "" {
		return Candidate{}, false
	}
	want := wordSetKey(info.Title)
	if strings.Count(want, " ") < 1 {
		return Candidate{}, false
	}
	var found []Candidate
	for _, candidate := range candidates {
		if candidate.Date == info.Date && studioWithin(candidate.Studio, info.Studio) && wordSetKey(candidate.Title) == want {
			found = append(found, candidate)
		}
	}
	if len(found) != 1 {
		return Candidate{}, false
	}
	return found[0], true
}

// wordSetKey is a title's words, numbers unpadded and sorted, so "A and B" and "B and A" are one key.
func wordSetKey(title string) string {
	words := strings.Fields(numberedKey(title))
	slices.Sort(words)
	return strings.Join(words, " ")
}

// pickByDayAndPerformer is a release named only by its studio, its day and its performers: the one scene of that studio on
// that day with a performer the name holds, else the one scene of any studio (a studio releases content a site lists under
// another name). A name giving a title is judged by the title instead.
func pickByDayAndPerformer(candidates []Candidate, info parseadult.Info) (Candidate, float64, bool) {
	if info.Date == "" {
		return Candidate{}, 0, false
	}
	var onDay, ofStudio []Candidate
	for _, candidate := range candidates {
		if candidate.Date != info.Date || namedIn(candidate.Performers, info.Words) == 0 {
			continue
		}
		onDay = append(onDay, candidate)
		if studioWithin(candidate.Studio, info.Studio) {
			ofStudio = append(ofStudio, candidate)
		}
	}
	for _, found := range [][]Candidate{ofStudio, onDay} {
		if len(found) == 1 {
			return found[0], model.FolderLooseMatch, true
		}
	}
	return Candidate{}, 0, false
}

// titleTailDays is how far a release's day may lie from the site's listing when the release's words end in the scene's title.
const titleTailDays = 45

// minTailTitleWords is how many words a title needs to be named by the tail of a release's words alone.
const minTailTitleWords = 3

// pickByTitleTail is a release whose words are performers followed by the scene's own title, of the file's studio and listed
// within weeks of the release's day: scene groups date a release by their own upload, a site by the scene's first showing.
func pickByTitleTail(candidates []Candidate, info parseadult.Info) (Candidate, float64, bool) {
	if info.Date == "" || info.Studio == "" {
		return Candidate{}, 0, false
	}
	words := numberedKey(info.Words)
	var found []Candidate
	for _, candidate := range candidates {
		key := numberedKey(extraPrefix.ReplaceAllString(candidate.Title, ""))
		if len(strings.Fields(key)) >= minTailTitleWords && studioWithin(candidate.Studio, info.Studio) && candidate.Date != "" &&
			withinDays(info.Date, candidate.Date, titleTailDays) && strings.HasSuffix(words, " "+key) {
			found = append(found, candidate)
		}
	}
	if len(found) != 1 {
		return Candidate{}, 0, false
	}
	return found[0], model.FolderLooseMatch, true
}

// studioWithin says a provider's studio is the file's own studio or one of its channels ("Studio - Series" for "Studio").
func studioWithin(provider, named string) bool {
	have, want := studioKey(provider), studioKey(named)
	return want != "" && (have == want || strings.HasPrefix(have, want+" "))
}

// namesTitle is titleMatches against the file's title and against it as the name wrote it: a word the parser takes for a
// quality tag ("HD") may be part of the scene's own title.
func namesTitle(found string, info parseadult.Info, sameDay bool) bool {
	// No file name holds a colon, and one inside a number ("2:14h") is dropped without a space.
	if joined := digitColon.ReplaceAllString(found, "$1$2"); joined != found && namesTitle(joined, info, sameDay) {
		return true
	}
	return titleMatches(found, info.Title, sameDay) || (info.Raw != "" && info.Raw != info.Title && titleMatches(found, info.Raw, false))
}

var digitColon = regexp.MustCompile(`(\d):(\d)`)

// numberingDiffers says the file and the hit both carry a studio's season and episode, and they are not the same.
func numberingDiffers(candidate Candidate, info parseadult.Info) bool {
	if info.Season == 0 && info.Episode == 0 {
		return false
	}
	_, season, episode, numbered := parseadult.SiteNumbering(candidate.Title)
	return numbered && (season != info.Season || episode != info.Episode)
}

// ofCode are the candidates whose own code is the one the file's name carries.
func ofCode(candidates []Candidate, code string) []Candidate {
	if code == "" {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(candidates), func(candidate Candidate) bool { return parseadult.CodeKey(candidate.Listed.Code) != code })
}

// numberingAgrees says the hit carries the file's own season and episode: the strongest sign two same-titled hits can give.
func numberingAgrees(candidate Candidate, info parseadult.Info) bool {
	if info.Season == 0 && info.Episode == 0 {
		return false
	}
	_, season, episode, numbered := parseadult.SiteNumbering(candidate.Title)
	return numbered && season == info.Season && episode == info.Episode
}

// ofStudio is the one of the same title and day that the file most plainly is: the studio it names, then the performers
// its name ends in, then the length it has, else the provider's best ranked (one scene listed under two sites).
func ofStudio(candidates []Candidate, info parseadult.Info) Candidate {
	best, bestScore := candidates[0], -1
	for _, candidate := range candidates {
		score := 0
		if info.Studio != "" && studioKey(candidate.Studio) == studioKey(info.Studio) {
			score += 1000
		}
		score += 10 * namedIn(candidate.Performers, info.Performer)
		if numberingAgrees(candidate, info) {
			score += 500
		}
		if lengthAgrees(candidate.DurationSec, info.DurationSec) {
			score++
		}
		if score > bestScore {
			best, bestScore = candidate, score
		}
	}
	return best
}

// namedIn counts the performers whose names a file's name holds; a file lists them as one run of words.
func namedIn(performers []string, named string) int {
	words := " " + NameKey(named) + " "
	count := 0
	for _, performer := range performers {
		if key := NameKey(performer); key != "" && strings.Contains(words, " "+key+" ") {
			count++
		}
	}
	return count
}

// lengthAgrees says two lengths in seconds are one scene's: both known and within a few seconds or two percent.
func lengthAgrees(provider, file int) bool {
	if provider <= 0 || file <= 0 {
		return false
	}
	return max(provider-file, file-provider) <= max(3, file/50)
}

// siblingDays says the providers list the file's title on more than one other day, as a studio numbering its scenes alike does.
func siblingDays(candidates []Candidate, info parseadult.Info) bool {
	days := map[string]bool{}
	for _, candidate := range candidates {
		if candidate.Date != "" && titleMatches(candidate.Title, info.Title, false) {
			days[candidate.Date] = true
		}
	}
	return len(days) > 1
}

// studioKey is a name's key without the apostrophes sites spell differently ("Night's Film", "Nights Film").
func studioKey(name string) string {
	return NameKey(strings.NewReplacer("'", "", "\u2019", "").Replace(name))
}

// titleMatches says two titles are the same scene's: equal, or on the same day one holding the other ("Title" and
// "Title - Scene 3").
func titleMatches(found, wanted string, sameDay bool) bool {
	// Both sides are compared bare: a provider's "Title - S33:E12" and a file's "Title".
	found, _, _, _ = parseadult.SiteNumbering(found)
	wanted, _, _, _ = parseadult.SiteNumbering(wanted)
	foundKey, wantedKey := numberedKey(extraPrefix.ReplaceAllString(found, "")), numberedKey(extraPrefix.ReplaceAllString(wanted, ""))
	if foundKey == "" || wantedKey == "" {
		return false
	}
	if sameDay && cutShort(wanted) && len(wantedKey) >= minCutTitleKey && strings.HasPrefix(foundKey, wantedKey) {
		return true
	}
	return foundKey == wantedKey || (sameDay && !titlekey.LaterPart(wanted, found) && (holdsTitle(foundKey, wantedKey) || holdsTitle(wantedKey, foundKey)))
}

// numberedKey is NameKey with numbers unpadded: one source writes "Scene #01" where a file says "Scene 1".
func numberedKey(title string) string {
	// NameKey keeps every rune beyond ASCII, so a long dash or a curly apostrophe would stand as a letter.
	words := strings.Fields(NameKey(strings.Map(func(r rune) rune {
		if r > unicode.MaxASCII && (unicode.IsPunct(r) || unicode.IsSymbol(r)) {
			return ' '
		}
		return r
	}, title)))
	for i, word := range words {
		if trimmed := strings.TrimLeft(word, "0"); trimmed != word && trimmed != "" && trimmed[0] >= '1' && trimmed[0] <= '9' {
			words[i] = trimmed
		}
	}
	return strings.Join(words, " ")
}

// holdsTitle says long holds short without cutting a number in two: "scene 1" is not in "scene 10", while a name a
// file system cut mid-word ("... can us") still is in its full title.
func holdsTitle(long, short string) bool {
	digit := func(at int) bool { return at >= 0 && at < len(long) && long[at] >= '0' && long[at] <= '9' }
	for from := 0; ; {
		at := strings.Index(long[from:], short)
		if at < 0 {
			return false
		}
		start, end := from+at, from+at+len(short)
		splitsNumber := digit(start-1) && digit(start) || digit(end-1) && digit(end)
		if !splitsNumber {
			return true
		}
		from = start + 1
	}
}

// minCutTitleKey is how much of a cut-short title must be left to name a scene.
const minCutTitleKey = 12

// cutShort says a file's title ends in the ellipsis a file system's name limit leaves.
func cutShort(title string) bool {
	trimmed := strings.TrimSpace(title)
	return strings.HasSuffix(trimmed, "...") || strings.HasSuffix(trimmed, "\u2026")
}

// identifications are the hits a person picks from in Review, the provider's own ranking kept.
func (r Resolver) identifications(candidates []Candidate) []model.Identification {
	out := make([]model.Identification, 0, len(candidates))
	for rank, candidate := range candidates {
		provider, externalID := CandidateID(candidate.IDs)
		if externalID == "" {
			continue
		}
		detail := candidate.Title
		if candidate.Studio != "" {
			detail += " (" + candidate.Studio + ")"
		}
		evidence := []model.MatchEvidence{{Kind: "parse", Detail: detail}}
		evidence = append(evidence, model.ExternalID{Date: cmp.Or(candidate.Date, model.YearDate(candidate.Year))}.Evidence()...)
		if candidate.Studio != "" {
			evidence = append(evidence, model.MatchEvidence{Kind: "studio", Detail: candidate.Studio})
		}
		if candidate.Year != 0 {
			evidence = append(evidence, model.MatchEvidence{Kind: "year", Detail: strconv.Itoa(candidate.Year)})
		}
		out = append(out, model.Identification{
			Strategy:   "parse",
			ExternalID: &model.ExternalID{Provider: provider, ExternalID: externalID, Confidence: 1 - 0.05*float64(rank)},
			Precedence: model.PrecedenceSearched,
			Confidence: max(0.1, 0.6-0.05*float64(rank)),
			Evidence:   model.WithPicture(evidence, candidate.Cover),
		})
	}
	return out
}

// fitted are the hits a person picks from, each scored for the clear-lead rule.
func (r Resolver) fitted(candidates []Candidate, info parseadult.Info) []model.Identification {
	claim := match.Facts{Titles: []string{info.Title}, Date: info.Date, Maker: info.Studio, Seconds: info.DurationSec}
	if claim.Date == "" && info.Year > 0 {
		claim.Date = strconv.Itoa(info.Year)
	}
	out := r.identifications(candidates)
	next := 0
	for _, candidate := range candidates {
		if _, externalID := CandidateID(candidate.IDs); externalID == "" {
			continue
		}
		listing := match.Facts{Titles: append([]string{candidate.Title}, candidate.Known...), Date: candidate.Date, Maker: candidate.Studio, Seconds: candidate.DurationSec}
		if listing.Date == "" && candidate.Year > 0 {
			listing.Date = strconv.Itoa(candidate.Year)
		}
		out[next].Fit = match.Fit(claim, listing)
		next++
	}
	return out
}

// CandidateID is the one id a found scene is named by to a person and back: StashDB's, else ThePornDB's, else FansDB's.
func CandidateID(ids IDs) (provider, externalID string) {
	switch {
	case ids.StashDB != "":
		return ProviderStashDB, ids.StashDB
	case ids.ThePornDB != "":
		return ProviderThePornDB, ids.ThePornDB
	case ids.FansDB != "":
		return ProviderFansDB, ids.FansDB
	}
	return "", ""
}

// NamedIDs reads a scene a person named by provider and id.
func NamedIDs(provider, externalID string) (IDs, bool) {
	externalID = strings.TrimSpace(externalID)
	switch provider {
	case ProviderStashDB:
		return IDs{StashDB: externalID}, externalID != ""
	case ProviderThePornDB:
		return IDs{ThePornDB: externalID}, externalID != ""
	case ProviderFansDB:
		return IDs{FansDB: externalID}, externalID != ""
	}
	return IDs{}, false
}

// dateToleranceDays is how far a file's day may sit from the provider's when the title is otherwise identical.
const dateToleranceDays = 2

// extraPrefix is the "BONUS-" or "BTS-" a network puts before the title of an extra on its site.
var extraPrefix = regexp.MustCompile(`(?i)^\s*(?:bonus|bts)\s*[-:]\s*`)

// withinDays says two yyyy-mm-dd dates are at most n days apart; unreadable dates are not.
func withinDays(a, b string, n int) bool {
	first, firstErr := time.Parse(time.DateOnly, a)
	second, secondErr := time.Parse(time.DateOnly, b)
	if firstErr != nil || secondErr != nil {
		return false
	}
	return first.Sub(second).Abs() <= time.Duration(n)*24*time.Hour
}

// pickDiagnosis is why pickCandidate left a file open: the gate that rejected the best title match.
type pickDiagnosis struct {
	// Reason is one of no_candidates, title_mismatch, file_date_missing, provider_date_missing, rank_too_low,
	// sibling_days, date_off, numbering_differs, title_not_identical_off_day, several_named, other.
	Reason string
	// DaysOff is the gap between the file's day and the best title match's, when both are known.
	DaysOff       int
	StudioDiffers bool
	Rank          int
	// TitleMatches is how many of the hits carry the file's title.
	TitleMatches int
}

// diagnosePick names the gate that rejected the best title match of a file nothing was picked for.
func diagnosePick(candidates []Candidate, info parseadult.Info) pickDiagnosis {
	if len(candidates) == 0 {
		return pickDiagnosis{Reason: "no_candidates"}
	}
	var best *Candidate
	matches := 0
	for index := range candidates {
		if titleMatches(candidates[index].Title, info.Title, true) {
			matches++
			if best == nil || (numberingDiffers(*best, info) && !numberingDiffers(candidates[index], info)) {
				best = &candidates[index]
			}
		}
	}
	if best == nil {
		return pickDiagnosis{Reason: "title_mismatch"}
	}
	if numberingDiffers(*best, info) {
		return pickDiagnosis{Reason: "numbering_differs", Rank: best.Rank, TitleMatches: matches}
	}
	diagnosis := pickDiagnosis{Rank: best.Rank, TitleMatches: matches,
		StudioDiffers: info.Studio != "" && best.Studio != "" && studioKey(best.Studio) != studioKey(info.Studio)}
	first, firstErr := time.Parse(time.DateOnly, info.Date)
	second, secondErr := time.Parse(time.DateOnly, best.Date)
	if firstErr == nil && secondErr == nil {
		diagnosis.DaysOff = int(first.Sub(second).Abs().Hours() / 24)
	}
	switch {
	case info.Date == "":
		diagnosis.Reason = "file_date_missing"
	case best.Date == "":
		diagnosis.Reason = "provider_date_missing"
	case best.Date != info.Date && best.Rank >= rankedWell:
		diagnosis.Reason = "rank_too_low"
	case best.Date != info.Date && siblingDays(candidates, info):
		diagnosis.Reason = "sibling_days"
	case best.Date != info.Date && !withinDays(info.Date, best.Date, dateToleranceDays):
		diagnosis.Reason = "date_off"
	case best.Date != info.Date && !titleMatches(best.Title, info.Title, false):
		diagnosis.Reason = "title_not_identical_off_day"
	case matches > 1:
		diagnosis.Reason = "several_named"
	default:
		diagnosis.Reason = "other"
	}
	return diagnosis
}

// logPick says at debug level why a file stayed open (SOLARR_LOG_LEVEL=debug): one line per file, the reason a field.
func (r Resolver) logPick(info parseadult.Info, candidates []Candidate, reason string) {
	if r.Logger == nil || !r.Logger.Enabled(context.Background(), slog.LevelDebug) {
		return
	}
	diagnosis := diagnosePick(candidates, info)
	if reason != "" {
		diagnosis.Reason = reason
	}
	r.Logger.Debug("adult pick", slog.String("media_type", MediaType), slog.String("title", info.Title), slog.String("studio", info.Studio),
		slog.String("date", info.Date), slog.String("reason", diagnosis.Reason), slog.Int("days_off", diagnosis.DaysOff),
		slog.Bool("studio_differs", diagnosis.StudioDiffers), slog.Int("rank", diagnosis.Rank),
		slog.Int("title_matches", diagnosis.TitleMatches), slog.Int("hits", len(candidates)))
}

// listed adds what the alias lists say the title stands for: that title's hits, and the name for those it means.
func (r Resolver) listed(ctx context.Context, categoryID int64, info parseadult.Info, found []Candidate) []Candidate {
	standing := works.ListsSay(ctx, r.Lists, MediaType, categoryID, works.ListedWork, info.Title)
	found = slices.Clone(found)
	for _, name := range standing.Names() {
		more, err := r.Service.SearchUntil(ctx, categoryID, Query{Title: name, Studio: info.Studio, Date: info.Date, ScenesOnly: !r.wantsFilms(categoryID)}, searchLimit, nil)
		if err != nil {
			r.warn("scene lookup failed", name, err)
		}
		for _, hit := range more {
			if !slices.ContainsFunc(found, func(have Candidate) bool { return have.IDs == hit.IDs }) {
				found = append(found, hit)
			}
		}
	}
	standing.Mark(len(found), func(i int) works.Candidate {
		ids := found[i].IDs
		return works.Candidate{IDs: map[string]string{ProviderStashDB: ids.StashDB, ProviderThePornDB: ids.ThePornDB, ProviderFansDB: ids.FansDB}, Titles: []string{found[i].Title}}
	}, func(i int, said string) {
		found[i].Known = append(slices.Clone(found[i].Known), said)
	})
	return found
}

// named says the file's title names the scene, by its source's title or a listed one.
func (c Candidate) named(info parseadult.Info, sameDay bool) bool {
	return namesTitle(c.Title, info, sameDay) || slices.ContainsFunc(c.Known, func(known string) bool { return namesTitle(known, info, sameDay) })
}
