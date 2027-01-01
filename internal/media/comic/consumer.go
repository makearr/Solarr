package comic

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/comicinfo"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parsecomic"
	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// maxRange bounds a file naming a range ("001-006"): a range past it is a mistake, not a hundred parts.
const maxRange = 500

// Extensions are the files of a comic library.
var Extensions = []string{"cbz", "cbr", "cb7", "cbt", "pdf"}

// Includes says a library file is one of the type's: a comic archive, not a macOS resource fork.
func Includes(relPath string) bool {
	return slices.Contains(Extensions, strings.ToLower(strings.TrimPrefix(path.Ext(relPath), "."))) && !strings.HasPrefix(path.Base(relPath), "._")
}

// ConsumerConfig is what a Consumer needs.
type ConsumerConfig struct {
	Matcher      Matcher
	FS           fsx.FS
	Physical     library.Physical
	Unidentified library.Unidentified
	Service      Service
	Clock        clock.Clock
	Logger       *slog.Logger
	// Identity and Desired let a series no provider matched, known by its name, be kept as an unverified work.
	Identity library.Identity
	Desired  library.Desired
	// OtherTypes reads a unit as other media types would, to weigh a doubtful match against; nil weighs none.
	OtherTypes batch.Readings
}

// Consumer is the comic module's scan.Consumer: it registers what a sweep found, reads each file's page facts and
// embedded metadata, finds or adds the series, and records which issues or volumes each file covers. What it cannot place
// goes to the same Review queue every type uses.
type Consumer struct {
	config ConsumerConfig
	logger *slog.Logger
}

// NewConsumer builds the consumer.
func NewConsumer(config ConsumerConfig) Consumer {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return Consumer{config: config, logger: logger}
}

var _ scan.Consumer = Consumer{}

// observedFile is a registered file with what reading it gave.
type observedFile struct {
	scan.Observed
	registered library.RegisteredFile
	facts      Facts
	readable   bool
}

// Observe implements scan.Consumer.
func (c Consumer) Observe(ctx context.Context, root settings.RootFolder, categoryID int64, observedBatch []scan.Observed) error {
	now := c.config.Clock.Now()
	files := make([]library.PhysicalFile, 0, len(observedBatch))
	kept := make([]scan.Observed, 0, len(observedBatch))
	for _, observed := range observedBatch {
		hash, oshash, err := library.Hashes(c.config.FS, path.Join(root.Path, observed.File.RelPath), observed.File.SizeBytes, false)
		if library.FileVanished(err) {
			c.logger.Debug("file gone or shorter than scanned; left for the next scan", slog.String("path", observed.File.RelPath), slog.Any("error", err))
			continue
		}
		if err != nil {
			return fmt.Errorf("comic: %w", err)
		}
		kept = append(kept, observed)
		files = append(files, library.PhysicalFile{RelPath: observed.File.RelPath, SizeBytes: observed.File.SizeBytes, QuickHash: hash, OSHash: oshash, FirstSeenAt: now})
	}
	if len(kept) == 0 {
		return nil
	}
	registered, err := c.config.Physical.RegisterBatch(ctx, root.ID, files)
	if err != nil {
		return fmt.Errorf("comic: %w", err)
	}
	byGroup := map[string][]observedFile{}
	var order []string
	read := make(map[string]Facts, len(kept))
	for i, observed := range kept {
		file := observedFile{Observed: observed, registered: registered[i]}
		facts, err := Probe(ctx, c.config.FS, path.Join(root.Path, observed.File.RelPath))
		markDefect(ctx, c.config.Physical, c.logger, file.registered.MediaObjectID, observed.File.SizeBytes, path.Ext(observed.File.RelPath), facts, err, now)
		if err != nil {
			c.logger.Warn("comic file not readable; imported unidentified", slog.String("path", observed.File.RelPath), slog.Any("error", err))
		} else {
			file.facts, file.readable = facts, true
		}
		read[observed.File.RelPath] = file.facts
		group := groupOf(file)
		if _, seen := byGroup[group]; !seen {
			order = append(order, group)
		}
		byGroup[group] = append(byGroup[group], file)
	}
	request := batch.MatchRequest{CategoryID: categoryID, SourcePath: root.Path, RootFolderID: root.ID, InPlace: true}
	for _, group := range order {
		unit := inspect.Unit{}
		for _, file := range byGroup[group] {
			unit.Media = append(unit.Media, inspect.File{RelPath: file.File.RelPath, SizeBytes: file.File.SizeBytes, ModTime: file.File.ModTime, Class: inspect.ClassMedia})
		}
		request.Units = append(request.Units, unit)
	}
	matcher := c.config.Matcher
	matcher.read = read
	lead := works.LeadRule(matcher.Resolver.Categories, categoryID, nil, batch.MatchRequest{})
	ctx, heard := batch.Listen(ctx)
	matched := batch.WeighOtherTypes(ctx, c.config.OtherTypes, lead.On, request, matcher.MatchUnits(ctx, request))
	matches := works.EnsureMatched(ctx, matcher.Resolver, matcher, c.logger, MediaType, request, matched)

	var queued []library.QueueEntry
	attached := 0
	for index, key := range order {
		group, match := byGroup[key], matches[index]
		series := match.WorkID
		if series == works.Excluded {
			continue
		}
		if series > 0 {
			var err error
			if group, err = c.withoutSwitched(ctx, now, root.ID, series, match.Title, group); err != nil {
				return fmt.Errorf("comic: %w", err)
			}
		}
		if match.External != nil && match.External.Local() {
			if err := c.holdUnverified(ctx, root, categoryID, now, group, match); err != nil {
				return fmt.Errorf("comic: %w", err)
			}
		}
		var links []library.SeriesFileLink
		var leftover []observedFile
		for _, file := range group {
			matched := match.Files[file.File.RelPath]
			if series > 0 && len(matched.Parts) == 0 {
				if parts := c.config.Service.collectedParts(ctx, categoryID, series, claimsOfPath(file.File.RelPath, file.facts)); len(parts) > 0 {
					matched.Parts, matched.Unplaced = parts, false
				}
			}
			if series > 0 && len(group) == 1 && len(matched.Parts) == 0 {
				matched.Parts = c.config.Service.onlyPart(ctx, series)
				matched.Unplaced = len(matched.Parts) == 0
			}
			if series <= 0 || matched.Unplaced {
				leftover = append(leftover, file)
				continue
			}
			c.config.Service.EnsureParts(ctx, categoryID, series, matched.Parts)
			links = append(links, library.SeriesFileLink{MediaObjectID: file.registered.MediaObjectID, Parts: matched.Parts})
		}
		if len(links) > 0 {
			result, err := c.config.Service.Series.AttachFiles(ctx, now, series, root.ID, links)
			if err != nil {
				return fmt.Errorf("comic: %w", err)
			}
			attached += result.Attached
			placed := make([]int64, 0, len(links))
			for _, link := range links {
				if !slices.Contains(result.Unresolved, link.MediaObjectID) {
					placed = append(placed, link.MediaObjectID)
				}
			}
			if err := c.config.Unidentified.Clear(ctx, placed); err != nil {
				return fmt.Errorf("comic: %w", err)
			}
			if err := c.leaveUnverified(ctx, placed); err != nil {
				return fmt.Errorf("comic: %w", err)
			}
			for _, file := range group {
				if slices.Contains(result.Unresolved, file.registered.MediaObjectID) {
					leftover = append(leftover, file)
				}
			}
			c.recordFacts(ctx, group, placed, now.Unix())
		}
		candidates := match.Candidates
		if series > 0 && len(candidates) == 0 && len(leftover) > 0 {
			candidates = c.config.Service.suggested(ctx, categoryID, series)
		}
		// A source that stayed silent gave these files no real try: they wait and are asked about again.
		silence, silent := heard.Silent(request.Units[index])
		var retryAt int64
		if !silence.Until.IsZero() {
			retryAt = silence.Until.Unix()
		}
		for _, file := range leftover {
			queued = append(queued, library.QueueEntry{
				MediaObjectID: file.registered.MediaObjectID, RootFolderID: root.ID, RelPath: file.File.RelPath, Candidates: candidates, At: now.Unix(),
				ProviderUnavailable: silent, RetryAt: retryAt,
			})
		}
	}
	if err := c.config.Unidentified.Record(ctx, queued); err != nil {
		return fmt.Errorf("comic: %w", err)
	}
	if err := c.config.Unidentified.ClearPlaced(ctx); err != nil {
		return fmt.Errorf("comic: %w", err)
	}
	c.logger.Info("comic scan batch recorded", slog.Int64("root_folder_id", root.ID), slog.Int("files", len(kept)),
		slog.Int("parts_attached", attached), slog.Int("queued", len(queued)))
	return nil
}

// holdUnverified keeps a series no provider matched as an unverified work (D6): its files are linked to it, counted, and
// still wait in Review; it is never wanted.
func (c Consumer) holdUnverified(ctx context.Context, root settings.RootFolder, categoryID int64, now time.Time, group []observedFile, match batch.UnitMatch) error {
	files := make([]works.EnsureFile, len(group))
	mediaObjectIDs := make([]int64, len(group))
	for i, file := range group {
		mediaObjectIDs[i] = file.registered.MediaObjectID
		files[i] = works.EnsureFile{MediaObjectID: file.registered.MediaObjectID, RootFolderID: root.ID, Work: batch.FileWork{
			External: *match.External,
			Work:     library.WorkIdentity{MediaType: MediaType, CanonicalTitle: match.Title, SortTitle: library.SortTitle(match.Title)},
		}}
	}
	resolutions, err := works.Ensure{Identity: c.config.Identity, Clock: c.config.Clock}.Files(ctx, files)
	if err != nil {
		return err
	}
	held := works.Unverified{Desired: c.config.Desired, Series: c.config.Service.Series, Profile: c.config.Matcher.Resolver.profileOf}
	if err := held.Hold(ctx, now, root.ID, categoryID, resolutions[0].WorkID, mediaObjectIDs); err != nil {
		return err
	}
	return c.config.Desired.UnmonitorWork(ctx, resolutions[0].WorkID)
}

// leaveUnverified lets the files that were identified go from the unverified series they were on, deleting one left without files.
func (c Consumer) leaveUnverified(ctx context.Context, placed []int64) error {
	if len(placed) == 0 {
		return nil
	}
	if present, err := c.config.Identity.AnyUnverified(ctx); err != nil || !present {
		return err
	}
	_, err := c.config.Identity.LeaveUnverified(ctx, placed)
	return err
}

// recordFacts stores the page facts of the files that were placed: the median page edges as the file's size, the page
// count and the commonest image format, where the quality step reads them.
func (c Consumer) recordFacts(ctx context.Context, group []observedFile, placed []int64, at int64) {
	for _, file := range group {
		if !file.readable || !slices.Contains(placed, file.registered.MediaObjectID) {
			continue
		}
		recordPageFacts(ctx, c.config.Physical, file.registered.MediaObjectID, path.Ext(file.File.RelPath), file.facts, at)
	}
}

// groupOf groups a batch by the series its files name, a series folder keeping its files together.
func groupOf(file observedFile) string {
	ev := evidenceOf(file)
	key := titleKey(ev.Series)
	if key == "" {
		key = "/" + file.File.RelPath
	}
	return key + "|" + idsKey(ev.IDs) + "|" + strconv.Itoa(ev.Year)
}

// claimsOfPath are a file's claims, strongest first: its embedded metadata, its name, its folder, its parent folder.
func claimsOfPath(rel string, facts Facts) []parsecomic.Claim {
	var claims []parsecomic.Claim
	if info := embedded(facts); info != nil {
		claims = append(claims, claimOfInfo(*info))
	}
	claims = append(claims, claimOfFile(path.Base(rel)))
	// A folder with none above it that only sorts files names no series.
	if folder := path.Dir(rel); folder != "." && (path.Dir(folder) != "." || !releasename.FolderSaysNothing(folder)) {
		claims = append(claims, parsecomic.Parse(path.Base(folder)))
		if parent := path.Dir(folder); parent != "." {
			claims = append(claims, parsecomic.Parse(path.Base(parent)))
		}
	}
	return claims
}

// bareIssue is an archive named by its number alone, as a series folder's files often are.
var bareIssue = regexp.MustCompile(`(?i)^(\d{1,3})\.cb[zr7t]$`)

// claimOfFile is what a file's name says: a bare number is the issue, not the series.
func claimOfFile(name string) parsecomic.Claim {
	claim := parsecomic.Parse(name)
	if number := bareIssue.FindStringSubmatch(name); number != nil {
		n, _ := strconv.Atoi(number[1])
		claim.Series, claim.IssueNumber = "", strconv.Itoa(n)
	}
	return claim
}

func evidenceOf(file observedFile) Evidence { return evidenceOfPath(file.File.RelPath, file.facts) }

func evidenceOfPath(rel string, facts Facts) Evidence {
	ev := evidenceOfNames(rel, facts)
	if len(ev.IDs) == 0 {
		if id := folderSeriesID(rel, facts.Folder, ev.Series); id != "" {
			ev.IDs[ProviderComicVine] = id
		}
	}
	return ev
}

// seriesTag is how Mylar and Kapowarr tag a series' folder with its ComicVine volume; on a file the tag names an issue.
var seriesTag = regexp.MustCompile(`(?i)[\[(](?:cv-|cvdb|4050-)(\d+)[\])]`)

// folderSeriesID is the ComicVine series the file's folder names, by its files or its name's tag, where it is the series
// the file names too: a stale sidecar in a mixed folder names another.
func folderSeriesID(rel string, beside *comicinfo.Series, series string) string {
	folder := path.Base(path.Dir(rel))
	agrees := func(name string) bool { return series == "" || name == "" || sameSeriesTitle(name, series) }
	if beside != nil && beside.ComicVineID != "" {
		name := beside.Name
		if name == "" {
			name = parsecomic.Parse(folder).Series
		}
		if agrees(name) {
			return beside.ComicVineID
		}
	}
	if m := seriesTag.FindStringSubmatch(folder); m != nil && agrees(parsecomic.Parse(folder).Series) {
		return m[1]
	}
	return ""
}

func evidenceOfNames(rel string, facts Facts) Evidence {
	// The file's own name first: a folder named after the series only fills what the file's name lacks.
	ev := EvidenceOf(embedded(facts), claimsOfPath(rel, facts)...)
	if folder := path.Dir(rel); ev.Series == "" && namesASeries(path.Base(folder)) && (path.Dir(folder) != "." || !releasename.FolderSaysNothing(folder)) {
		ev.Series = path.Base(path.Dir(rel))
	}
	ev.Named = namedBy(rel, ev.Series, claimsOfPath(rel, facts))
	return ev
}

// namedBy is every bracket word read as a group and every folder above the file, but the series' own name.
func namedBy(rel, series string, claims []parsecomic.Claim) []string {
	var named []string
	for _, claim := range claims {
		if claim.Group != "" {
			named = append(named, claim.Group)
		}
	}
	for folder := path.Dir(rel); folder != "." && folder != "/"; folder = path.Dir(folder) {
		name := path.Base(folder)
		if !sameSeriesTitle(name, series) && !sameSeriesTitle(parsecomic.Parse(name).Series, series) {
			named = append(named, name)
		}
	}
	return named
}

// embedded is the file's own metadata: MetronInfo, which carries ids, before ComicInfo.
func embedded(facts Facts) *comicinfo.Info {
	if facts.MetronInfo != nil {
		return facts.MetronInfo
	}
	return facts.ComicInfo
}

func claimOfInfo(info comicinfo.Info) parsecomic.Claim {
	claim := parsecomic.Claim{Series: info.Series, IssueNumber: info.Number, Publisher: info.Publisher, Format: parsecomic.FormatOf(info.Format)}
	if info.Manga == "YesAndRightToLeft" || info.MangaFlag {
		claim.Volume = info.Volume
	}
	return claim
}

// PartKeys are the parts a file's claims name: the issue or issues, the volume or volumes, or the chapter, which a
// volume holds when a provider listed it there and which stands alone otherwise.
func PartKeys(claims []parsecomic.Claim, manga bool) []library.PartKey {
	for _, claim := range claims {
		if keys := partKeysOf(claim, manga); len(keys) > 0 {
			return keys
		}
	}
	return nil
}

func partKeysOf(claim parsecomic.Claim, manga bool) []library.PartKey {
	if manga {
		switch {
		case claim.Volume > 0 && claim.Chapter == "":
			var keys []library.PartKey
			for number := claim.Volume; number <= max(claim.Volume, claim.VolumeEnd) && number-claim.Volume < maxRange; number++ {
				keys = append(keys, library.PartKey{MediaRef: PartVolume + ":" + strconv.Itoa(number)})
			}
			return keys
		case claim.Chapter != "":
			var keys []library.PartKey
			for _, number := range numbersBetween(claim.Chapter, claim.ChapterEnd) {
				keys = append(keys, library.PartKey{MediaRef: PartChapter + ":" + number, AltScheme: AltSchemeChapter, AltRef: number})
			}
			return keys
		}
		return nil
	}
	kind := PartIssue
	switch claim.Format {
	case "annual":
		kind = PartAnnual
	case "special":
		kind = PartSpecial
	}
	switch {
	case claim.IssueNumber != "":
		var keys []library.PartKey
		for _, number := range numbersBetween(claim.IssueNumber, claim.IssueEnd) {
			keys = append(keys, library.PartKey{MediaRef: kind + ":" + number})
		}
		return keys
	case claim.Format == "one-shot" || claim.Format == "tpb" || claim.Format == "hc" || claim.Format == "gn" || claim.Format == "omnibus":
		return []library.PartKey{{MediaRef: PartIssue + ":1"}}
	}
	return nil
}

// numbersBetween lists a printed range's whole numbers; a single number, or one that is not whole, stands for itself.
func numbersBetween(from, to string) []string {
	first, errFirst := strconv.Atoi(from)
	last, errLast := strconv.Atoi(to)
	if to == "" || errFirst != nil || errLast != nil || last <= first || last-first >= maxRange {
		return []string{from}
	}
	numbers := make([]string, 0, last-first+1)
	for number := first; number <= last; number++ {
		numbers = append(numbers, strconv.Itoa(number))
	}
	return numbers
}

// wholeNumbers are the whole numbers of the parts keys name, the numbers a series' files cover.
func wholeNumbers(keys []library.PartKey) []int {
	var numbers []int
	for _, key := range keys {
		if _, number, found := strings.Cut(key.MediaRef, ":"); found {
			if whole, err := strconv.Atoi(number); err == nil && whole >= 0 {
				numbers = append(numbers, whole)
			}
		}
	}
	return numbers
}

// withoutSwitched is the group without the files a rescan reads as another series than the one they are on.
func (c Consumer) withoutSwitched(ctx context.Context, now time.Time, rootFolderID, series int64, title string, group []observedFile) ([]observedFile, error) {
	var placings []library.Placing
	for _, file := range group {
		if !file.registered.Created {
			placings = append(placings, library.Placing{MediaObjectID: file.registered.MediaObjectID, WorkID: series, Title: title, RelPath: file.File.RelPath})
		}
	}
	held, err := c.config.Physical.HoldSwitched(ctx, now.Unix(), rootFolderID, placings)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(group), func(file observedFile) bool { return held[file.registered.MediaObjectID] }), nil
}

// suggested shows a file whose issue could not be told the series it is of, for a person to place it on.
func (s Service) suggested(ctx context.Context, categoryID, workID int64) []model.Identification {
	detail, err := s.Reader.GetOf(ctx, MediaType, categoryID, workID, s.Clock.Now())
	if err != nil {
		s.warn("suggestion", strconv.FormatInt(workID, 10), err)
		return nil
	}
	for _, provider := range seriesProviders {
		if id := detail.IDs[provider]; id != "" {
			return []model.Identification{{
				Strategy: "parse", ExternalID: &model.ExternalID{Provider: provider, ExternalID: id, Confidence: unverifiedConfidence},
				Precedence: model.PrecedenceSearched, Confidence: unverifiedConfidence,
				Evidence: []model.MatchEvidence{{Kind: "parse", Detail: detail.Summary.Title}},
			}}
		}
	}
	return nil
}
