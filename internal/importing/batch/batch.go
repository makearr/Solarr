// Package batch is the contract between the import job and a media type that identifies and places a walked batch of
// units in its own way (ADR-23).
package batch

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// ReasonPreview is why a unit a preview run would otherwise have placed waits for a person.
const ReasonPreview = "held for review"

// ReasonNoLibrary is why a unit of an import without a library waits.
const ReasonNoLibrary = "it waits for a library"

// HeldReason is why a unit waits although its candidates are listed; none is the reason when there are none.
func HeldReason(candidates []model.Identification, none string) string {
	switch {
	case len(candidates) == 0:
		return none
	case len(candidates) > 1 && candidates[0].Fit != nil && candidates[1].Fit != nil && candidates[0].Fit.Score == candidates[1].Fit.Score:
		return "several suggestions fit equally well"
	}
	return "no suggestion is sure enough"
}

// ReasonNothingNew skips a unit that adds nothing its work lacks; the download brought nothing usable, so it fails and is
// blocklisted (user, 2026-10-24), as Sonarr's "not an upgrade" release.
const ReasonNothingNew = "nothing in it is missing from the library or better than what it holds"

// ReasonDuplicate skips a unit whose pictures a file of the library already shows and that is no upgrade of it. Whether
// its release is blocklisted is the person's choice (settings import.duplicate_blocklist), unlike ReasonNothingNew.
const ReasonDuplicate = library.UnitReasonDuplicate

// ReasonClip skips a small video lying beside the full one of its folder, as Sonarr and Radarr leave a sample behind.
const ReasonClip = library.UnitReasonClip

// StrategyResolved is the candidate a unit was resolved to before its library could not take it.
const StrategyResolved = "resolved"

// WaitToPlace is a unit resolved to workID that its library could not take yet (no root, an episode still TBA): decided
// but not placed, so the download is kept and the import retry places it once it can. A work id would mean placed.
func WaitToPlace(decision library.UnitDecision, workID int64, err error) library.UnitDecision {
	decision.Decision, decision.Confidence, decision.Reason, decision.WorkID = library.UnitCommit, 1, err.Error(), nil
	// The whole form, not library.CandidatesJSON's compact one, which has no work id.
	resolved, _ := json.Marshal([]model.Identification{{
		Strategy: StrategyResolved, WorkID: &workID, Precedence: model.PrecedenceAsserted, Confidence: 1,
	}})
	decision.CandidatesJSON = string(resolved)
	return decision
}

type monitorKey struct{}

// WithMonitor carries what a person asked an item added by a manual commit to be monitored for, down to the type's adder.
func WithMonitor(ctx context.Context, monitor string) context.Context {
	return context.WithValue(ctx, monitorKey{}, monitor)
}

// AskedMonitor is WithMonitor's value, "" when none was asked.
func AskedMonitor(ctx context.Context) string {
	monitor, _ := ctx.Value(monitorKey{}).(string)
	return monitor
}

// Unknown is what an import does with an item no library tracks yet; the zero value adds it with the library's own monitoring.
type Unknown struct {
	// Hold leaves the unit in Review, with the library it would go to, instead of adding the item.
	Hold    bool
	Monitor string
}

// What an added item is monitored for; each media type takes the nearest thing it offers.
const (
	MonitorNone   = "none"
	MonitorAll    = "all"
	MonitorFuture = "future"
)

// Request is one walked batch of units a media type identifies and places in its own way.
type Request struct {
	Unknown   Unknown
	SessionID int64
	// CategoryID is the library to place into; 0 for a session that has none yet, which is identified and placed nowhere.
	CategoryID int64
	// AcquisitionID is the download this import brings in, nil for a folder a person pointed at.
	AcquisitionID *int64
	// ItemID is the desired item the files were brought for when no download says so (a paired instance); its work is not guessed at.
	ItemID     *int64
	SourcePath string
	// Loose says the unit is a file with no folder of its own: SourcePath is a folder of unrelated downloads, whose name says nothing.
	Loose bool
	// ReleaseTitle is the release name the download was grabbed as, the one place an obfuscated download keeps it;
	// empty for a folder a person pointed at.
	ReleaseTitle string
	// ExpectedParts are the media refs the grabbed release was judged to hold; empty expects anything (a manual import, or a whole item).
	ExpectedParts []string
	Units         []inspect.Unit
	// UnitIDs is parallel to Units: the import_unit rows already recorded for them.
	UnitIDs []int64
	// Preview holds every unit that would commit for a person instead.
	Preview bool
	// Ladder overrides the configured transfer methods when set.
	Ladder []string
	// Threshold is the confidence a unit must reach to be placed without a person: the session's, or higher for another
	// type's second opinion. An importer neither adds nor places a work it is less sure of (Floor).
	Threshold float64
	// Rivals are other media types' readings of the one unit asked (MatchRequest.Rivals).
	Rivals []model.Identification
	// DeferLead is MatchRequest.DeferLead.
	DeferLead bool
	// Names is what the name stage matched each unit to before any file was read, parallel to Units; nil when it ran for none.
	Names []UnitMatch
	// Route asks the libraries' rules where a unit of a Best match import belongs before it is placed: the library to
	// use instead of CategoryID, 0 to keep it. Nil where the library was chosen by a person or a download.
	Route func(ctx context.Context, unitID int64, facts Facts) int64
	// Target is what the download was grabbed for; nil for a folder a person pointed at and for a type whose units are
	// placed below the wanted work, where the two cannot be compared.
	Target *Target
}

// Wanted is what files were brought in for: a download, or else the desired item itself; both nil for a folder a person pointed at.
type Wanted struct {
	AcquisitionID, ItemID *int64
}

// Known says the files were brought for something.
func (w Wanted) Known() bool { return w.AcquisitionID != nil || w.ItemID != nil }

// Target is the work a download was grabbed for.
type Target struct {
	WorkID int64
	// Held is the work a unit was identified as, by itself or by its provider id (0 when there is none yet), and whether
	// a library holds that work whole.
	Held func(ctx context.Context, workID int64, external *model.ExternalID) (id int64, complete bool)
}

// Facts is what a library's rules read of a unit once it is identified.
type Facts struct {
	// External is the provider id it was identified as, nil when unknown.
	External      *model.ExternalID
	Title, Artist string
	Genres        []string
}

// FolderName is the name the download's own folder says, empty for a loose file.
func (r Request) FolderName() string { return folderName(r.SourcePath, r.Loose) }

// Wanted is what the request's files were brought in for.
func (r Request) Wanted() Wanted { return Wanted{AcquisitionID: r.AcquisitionID, ItemID: r.ItemID} }

// FolderName is Request.FolderName.
func (r HeldRequest) FolderName() string { return folderName(r.SourcePath, r.Loose) }

// FolderName is Request.FolderName.
func (r MatchRequest) FolderName() string { return folderName(r.SourcePath, r.Loose) }

func folderName(sourcePath string, loose bool) string {
	// A folder that only sorts files is no name to any type.
	if loose || sourcePath == "" || releasename.FolderSaysNothing(path.Base(sourcePath)) {
		return ""
	}
	return path.Base(sourcePath)
}

// NameOf is what the name stage matched unit index to, the zero match when it ran for none.
func (r Request) NameOf(index int) UnitMatch {
	if index < len(r.Names) {
		return r.Names[index]
	}
	return UnitMatch{}
}

// Floor is the confidence a resolver of this request needs before it adds or places a work: the configured one (nil takes
// the default), or the request's own when that is higher, as for a second opinion.
func (r Request) Floor(configured func() float64) func() float64 {
	return func() float64 {
		floor := model.FolderLooseMatch
		if configured != nil {
			floor = configured()
		}
		return max(floor, r.Threshold)
	}
}

// BestConfidence is how sure an importer is of a unit it holds with these candidates: the best one's confidence, 0 for none.
func BestConfidence(candidates []model.Identification) float64 {
	var best float64
	for _, candidate := range candidates {
		best = max(best, candidate.Confidence)
	}
	return best
}

// NameMatchFloor is the confidence a name-only match needs to show its work on a unit before its files are read.
const NameMatchFloor = 0.90

// MatchRequest asks a media type which of its works each unit's files are: IDENTIFY, the one step an import and a library
// scan share (plan/09 section 11). A scan asks InPlace, so its files stay where they are and PLACE is skipped.
type MatchRequest struct {
	CategoryID int64
	// SourcePath is what the units' paths are relative to: a download, or the library root a scan sweeps.
	SourcePath string
	// Loose is Request.Loose.
	Loose bool
	// RootFolderID is the library root a scan sweeps; 0 for an import.
	RootFolderID int64
	// AcquisitionID is the download an import brings in, nil for a folder a person pointed at and for a scan.
	AcquisitionID *int64
	Units         []inspect.Unit
	// Scanned is what a scan already read of each media file, by path; an import has read none.
	Scanned map[string]ScannedFile
	// InPlace is a library scan's question: the files are the library's own, and what holds them may name the work.
	InPlace bool
	// NamesOnly reads no file at all (no tag, nfo or fingerprint): the names stage an import shows before its files are read.
	NamesOnly bool
	// Threshold raises the confidence a match needs, as for another type's second opinion; 0 keeps the configured one.
	Threshold float64
	// Rivals are other media types' readings of the one unit asked: they compete for the clear lead, raised floor or not.
	Rivals []model.Identification
	// DeferLead keeps the clear-lead rule from placing: the caller asks the other media types first.
	DeferLead bool
}

// Floor is the confidence a matcher of this request needs before it adds or places a work: the configured one (nil
// takes the default), or the request's own when that is higher.
func (r MatchRequest) Floor(configured func() float64) func() float64 {
	return Request{Threshold: r.Threshold}.Floor(configured)
}

// ScannedFile is what a library scan read of a file before asking which work it is.
type ScannedFile struct {
	Probe  mediatool.Probe
	OSHash string
}

// Matcher is a media type's IDENTIFY: the whole unit against what the type knows, one answer per unit, parallel to
// request.Units. The import and the library scan both ask it.
type Matcher interface {
	MatchUnits(ctx context.Context, request MatchRequest) []UnitMatch
}

// MatchRequestOf is the question an import's batch asks of its type: the same units, read or by their names only.
func MatchRequestOf(request Request, namesOnly bool) MatchRequest {
	return MatchRequest{
		CategoryID: request.CategoryID, SourcePath: request.SourcePath, Loose: request.Loose, AcquisitionID: request.AcquisitionID,
		Units: request.Units, NamesOnly: namesOnly, Threshold: request.Threshold, Rivals: request.Rivals, DeferLead: request.DeferLead,
	}
}

// UnitMatch is what a media type matched a unit to. The zero value says nothing.
type UnitMatch struct {
	// WorkID is the work of the library the unit resolved to, 0 when the type has no work for it yet, Excluded for a
	// work a person removed and asked not to see again.
	WorkID int64
	// External is the provider id the unit resolved to when no work of the library holds it yet.
	External *model.ExternalID
	// Title is how to show the match; empty lets the import job read the work's title.
	Title      string
	Confidence float64
	Candidates []model.Identification
	// ClearLead says the unit was placed because its first candidate is clearly ahead, not by a rule of its type.
	ClearLead bool
	// Rivals are the other media types' readings a library scan weighed the unit against.
	Rivals []model.Identification
	// Files are the unit's media files the match says more of, by path: the parts each is, or why it is left out.
	Files map[string]FileMatch
}

// UnitMatchOf is the match of a unit resolved to workID, sure of it, or unsure with the candidates it might be.
func UnitMatchOf(workID int64, candidates []model.Identification) UnitMatch {
	match := UnitMatch{WorkID: workID, Candidates: candidates, Confidence: BestConfidence(candidates)}
	if workID > 0 {
		match.Confidence = 1
	}
	return match
}

// Lead places an unresolved unit as the candidate clearly ahead under rule; a resolved one and one with no clear leader stay.
func (m UnitMatch) Lead(rule model.LeadRule) UnitMatch {
	if m.WorkID != 0 || m.External != nil {
		return m
	}
	pick, ok := rule.Pick(m.Candidates)
	switch {
	case !ok:
		return m
	case pick.WorkID != nil:
		m.WorkID = *pick.WorkID
	case pick.ExternalID != nil && !pick.ExternalID.Local():
		external := *pick.ExternalID
		external.Confidence = pick.Confidence
		if pick.Fit != nil && external.Title == "" {
			external.Title = pick.Fit.Title
		}
		m.External = &external
	default:
		return m
	}
	m.Confidence, m.ClearLead = pick.Confidence, true
	// The pick goes first, carrying the fits it was placed on.
	rest := slices.DeleteFunc(slices.Clone(m.Candidates), func(other model.Identification) bool {
		return other.ExternalID != nil && pick.ExternalID != nil && *other.ExternalID == *pick.ExternalID
	})
	m.Candidates = append([]model.Identification{pick}, model.RankReadings(rest, rule.Rivals)...)
	return m
}

// UnitMatchOfResolved is the match of a unit a type resolved to a work the library holds (workID), to one it does not hold
// yet (external, which ENSURE adds), or to neither with the candidates it might be.
func UnitMatchOfResolved(workID int64, external *model.ExternalID, candidates []model.Identification) UnitMatch {
	if workID == 0 && external == nil {
		candidates = model.ByFit(candidates)
	}
	match := UnitMatchOf(workID, candidates)
	if workID == 0 && external != nil {
		match.External, match.Confidence = external, external.Confidence
	}
	return match
}

// WorkAdder is a media type's ENSURE for a work it does not hold yet: the type stores it with what it gives a new work
// (profile, monitoring, provider data), which IDENTIFY, a pure read, never does. It answers Excluded for a work a person removed, and whether this call created the work (a revert removes only those).
type WorkAdder interface {
	// monitor is one of the Monitor values, "" for the library's own choice.
	EnsureWork(ctx context.Context, categoryID int64, external model.ExternalID, monitor string) (workID int64, created bool, err error)
}

// FileMatcher is a Matcher whose answers per file need the unit's work to exist (a series' episodes): the unit is first matched
// to the work alone, and once ENSURE has added it core asks for the files.
type FileMatcher interface {
	// MatchFiles completes match, whose WorkID is now the added work, with its Files; index is the unit of request.
	MatchFiles(ctx context.Context, request MatchRequest, index int, match UnitMatch) UnitMatch
}

// FileMatch is what a match says of one file of its unit.
type FileMatch struct {
	// Parts are the parts of the work the file is, for a work that holds its files per part; empty attaches the file to
	// the work as a whole, or leaves it unplaced when Unplaced.
	Parts []library.PartKey
	// Unplaced is a file of a matched unit none of whose parts could be told; it waits with Candidates.
	Unplaced   bool
	Candidates []model.Identification
	// Ignored is a file not worth a person's time (a sample): neither placed nor queued.
	Ignored bool
	// Work is the work the file is when no work of the library holds it yet, a folder may hold several; nil leaves the
	// unit's. A local identity is an unverified work: the file is linked to it and still waits in Review.
	Work *FileWork
	// Claim is where in its work the file says it sits, for a type that aligns its files to the work's parts itself.
	Claim *PartClaim
	// Passes are the identification passes the file went through beyond what it carries: its attempt record.
	Passes []library.AttemptPass
	// Retry is a file a source failed on, no answer: unplaced it waits with no try counted, else only its attempt is kept.
	Retry bool
}

// FileWork is a work to find or create for a file: the id it resolved to, how to name a new one, and its edition.
type FileWork struct {
	External model.ExternalID
	Work     library.WorkIdentity
	Edition  *library.EditionLink
	// Lead names whom a work known only by its name is credited to (an unverified album's artist).
	Lead string
}

// PartClaim is where a file says it sits in its work; its type aligns it to the work's parts.
type PartClaim struct {
	Group, Position int
	// GroupFrom and PositionFrom say where each number was read ("tag", "folder", "name"); empty when unknown.
	GroupFrom, PositionFrom string
	// Side and SidePosition are a lettered position ("B2") that no group or position number says.
	Side, SidePosition int
	Title              string
	// AltRef is a source's id of the part (a recording), AltScheme the source.
	AltScheme, AltRef string
}

// Excluded is the work a match answers for one a person removed and asked not to see again: not a place to put the
// files, and not a question for the Review queue either.
const Excluded int64 = -1

// Matched says the names named something sure enough to show.
func (m UnitMatch) Matched() bool {
	return m.Confidence >= NameMatchFloor && (m.WorkID > 0 || m.External != nil)
}

// Disagrees says the file evidence settled on something else than the names did; a names stage that matched nothing
// disagrees with nothing.
func (m UnitMatch) Disagrees(workID int64, external *model.ExternalID) bool {
	if !m.Matched() {
		return false
	}
	if m.WorkID != 0 && workID != 0 {
		return m.WorkID != workID
	}
	if m.External != nil && external != nil {
		return m.External.Provider != external.Provider || m.External.ExternalID != external.ExternalID
	}
	return false
}

// ReasonNameDisagrees holds a unit whose files point to another work than its names did, for a person to settle.
const ReasonNameDisagrees = "the names and the files point to different works"

// Result is what a media type decided and placed for a batch; both are parallel to Request.Units.
type Result struct {
	Decisions []library.UnitDecision
	// Placements holds an entry for each unit that was placed, nil for the rest.
	Placements []*library.Placement
	// Released marks a unit whose work was added for it and removed again, so its decision no longer names it; nil for none.
	Released []bool
}

// NamedThenReleased says unit k resolved to a work that was added for it and removed again.
func (r Result) NamedThenReleased(k int) bool { return k < len(r.Released) && r.Released[k] }

// Importer identifies and places a batch of units for one media type, so the import job knows nothing of what a
// season or an album is (ADR-23).
type Importer interface {
	ImportBatch(ctx context.Context, request Request) (Result, error)
	// Matcher is the type's IDENTIFY; asked NamesOnly first, so the import shows a provisional match before the files
	// are read and the files then confirm it.
	Matcher
}

// ReleaseFacts is what a media type reads from a release name: where it came from, who made it, and which revision.
type ReleaseFacts struct {
	Source, Group string
	// Revision is 1 for an original, 2 and up for a PROPER, REPACK or vN.
	Revision int
}

// ReleaseReader is an Importer that can read a release name, so the import keeps what it says with the files (QUAL-1).
// The answer is false for a name that states nothing, such as an ordinary folder.
type ReleaseReader interface {
	ReleaseFactsOf(title string) (ReleaseFacts, bool)
}

// AcquisitionSource finds the desired item a finished download was grabbed for.
type AcquisitionSource interface {
	Get(ctx context.Context, id int64) (library.Acquisition, error)
}

// Named is the work a person said a unit is, by a provider's id.
type Named struct {
	Provider, ExternalID string
	// Seen is what the suggestion the person picked said of itself.
	Seen model.Seen
}

// HeldRequest is one unit a session held for a person, to be placed by hand.
type HeldRequest struct {
	SessionID  int64
	CategoryID int64
	// AcquisitionID is the download the unit came in, nil for a folder a person pointed at.
	AcquisitionID *int64
	SourcePath    string
	Unit          inspect.Unit
	// Loose is Request.Loose.
	Loose bool
	// ReleaseTitle is Request.ReleaseTitle.
	ReleaseTitle string
	// WorkID is what the import resolved the unit to, 0 when it found nothing.
	WorkID int64
	// As is the work a person named instead; nil places the unit as resolved.
	As *Named
	// Guess is As's confidence when As is the import's own best guess ("Commit anyway"), not a person's; 0 otherwise.
	Guess float64
	// Top is the unit's own top-ranked identification, nil when it has none.
	Top *model.Identification
	// ReleaseID and Pairs are a person's own file-by-file placing on one release of As: only the paired files are
	// placed, each as the track named. Empty leaves the pairing to the media type.
	ReleaseID string
	Pairs     []Pair
	// CopyOnly places copies of files the person keeps: the source is never moved or linked.
	CopyOnly bool
	// Monitor is Unknown.Monitor for an item this commit adds.
	Monitor string
}

// Pair is one file and the track a person says it is.
type Pair struct {
	RelPath     string
	Disc, Track int
}

// ErrNoPairing is a pairing asked of an identity whose tracklist the media type cannot read.
var ErrNoPairing = errors.New("batch: files can only be paired with the tracks of an album from the metadata source")

// ErrPairNotOnRelease is a person's pairing naming a track the release does not have, or one track or file twice.
var ErrPairNotOnRelease = errors.New("batch: the pairing does not fit the release's tracklist")

// Pairer is a media type that can show how a held unit's files line up with a release's tracks before it is placed.
type Pairer interface {
	// Pairing proposes the release of request.As and which track each file is; fingerprint asks the audio too.
	Pairing(ctx context.Context, request HeldRequest, fingerprint bool) (Pairing, error)
}

// Planner is a Pairer that can say where a paired file would be placed, without placing it.
type Planner interface {
	PlannedPath(ctx context.Context, request HeldRequest) (string, error)
}

// Pairing is a unit's files beside a release's tracks.
type Pairing struct {
	// As is what it was paired against.
	As            Named
	ReleaseID     string
	Title, Artist string
	Files         []PairedFile
	Tracks        []PairTrack
	// Fingerprinted counts the files the audio recognised, when it was asked.
	Fingerprinted int
}

// PairedFile is one of the unit's files with what was measured of it and the track proposed for it, 0 for none.
type PairedFile struct {
	RelPath, Title, Codec string
	DurationMs            int64
	BitrateKbps           int
	Disc, Track           int
}

// PairTrack is one track of the release.
type PairTrack struct {
	Disc, Position int
	Title          string
	DurationMs     int64
}

// ErrGuessTooWeak is "Commit anyway" on a guess the media type will not place without a person naming the work.
var ErrGuessTooWeak = errors.New("batch: the best guess is too weak to place; say what it is with Identify as")

// ErrUnresolved is a held unit that resolved to no work and was given none.
var ErrUnresolved = errors.New("batch: the unit was matched to nothing; say what it is")

// ErrNothingToPlace is a held unit none of whose files adds anything to the work.
var ErrNothingToPlace = errors.New("batch: none of the unit's files is something the library does not already hold")

// ErrWaitToPlace marks what a library gets past on its own (an episode title still TBA): the unit waits decided, unplaced.
var ErrWaitToPlace = errors.New("batch: the library cannot take it yet")

// HoldError is a unit whose files are good but that waits for a person, Reason saying why (which episode it is).
type HoldError struct {
	Reason string
	// Candidates, when given, are what the person picks from.
	Candidates []model.Identification
}

func (e *HoldError) Error() string { return e.Reason }

// SkipError is a unit its type will not place for a reason no person settles (no probed file meets a profile): skipped with Reason.
type SkipError struct {
	Reason string
}

func (e *SkipError) Error() string { return e.Reason }

// RejectedError is a unit whose files the import rules refused: Error is for logs, Reason is what the unit keeps.
type RejectedError struct {
	MediaType  string
	Rejections []model.Rejection
}

// RefusedRulesPrefix starts the reason of a unit the import rules refused; a JSON list of RefusedRule follows it.
const RefusedRulesPrefix = "REFUSED|rules|"

// RefusedRule is one rule that refused a unit; Got and Wanted are set only for a file too short for its work.
type RefusedRule struct {
	Rule   string `json:"rule"`
	Got    string `json:"got,omitempty"`
	Wanted string `json:"wanted,omitempty"`
}

// rules names each rule once, however many files it refused.
func (e *RejectedError) rules() []RefusedRule {
	var named []RefusedRule
	for _, rejection := range e.Rejections {
		one := RefusedRule{Rule: rejection.Rule}
		if rejection.Field == "runtime" && strings.HasSuffix(rejection.Got, " min") {
			one.Got, one.Wanted = rejection.Got, rejection.Wanted
		}
		if at := slices.IndexFunc(named, func(r RefusedRule) bool { return r.Rule == one.Rule }); at < 0 {
			named = append(named, one)
		} else if named[at].Got == "" {
			named[at] = one
		}
	}
	return named
}

// Reason is worded by the web; a failed audio check keeps its sentence, which the download poll looks for.
func (e *RejectedError) Reason() string {
	if len(e.audioFailures()) > 0 {
		return e.Error()
	}
	listed, err := json.Marshal(e.rules())
	if err != nil {
		return e.Error()
	}
	return RefusedRulesPrefix + string(listed)
}

func (e *RejectedError) Error() string {
	if failed := e.audioFailures(); len(failed) > 0 {
		return library.UnitReasonAudioGate + ": " + strings.Join(failed, ", ")
	}
	return e.MediaType + ": " + rulesText(e.rules())
}

func rulesText(refused []RefusedRule) string {
	names := make([]string, len(refused))
	for index, one := range refused {
		names[index] = one.Rule
		if one.Got != "" {
			names[index] = "length does not fit: file " + one.Got + ", expected " + one.Wanted
		}
	}
	return "refused by the import rules: " + strings.Join(names, ", ")
}

// ReasonText is a unit's reason for a plain-text place such as the history, which has no wording of its own for rules.
func ReasonText(reason string) string {
	listed, found := strings.CutPrefix(reason, RefusedRulesPrefix)
	var refused []RefusedRule
	if !found || json.Unmarshal([]byte(listed), &refused) != nil {
		return reason
	}
	return rulesText(refused)
}

// audioFailures words the measured audio gates that refused files, with what was measured.
func (e *RejectedError) audioFailures() []string {
	words := map[string]string{
		model.RuleAudioTruncated: "cut short", model.RuleAudioSilencePadded: "mostly silence", model.RuleAudioCorrupt: "damaged",
	}
	var failed []string
	for _, rejection := range e.Rejections {
		if word := words[rejection.Rule]; word != "" {
			failed = append(failed, word+" ("+rejection.Got+")")
		}
	}
	return failed
}

// OnlyWorse says every refusal is that the file does not beat the one held: nothing is wrong with it or its match.
func (e *RejectedError) OnlyWorse() bool {
	return len(e.Rejections) > 0 && !slices.ContainsFunc(e.Rejections, func(r model.Rejection) bool { return r.Rule != model.RuleNotAnUpgrade })
}

// SizeFloor is an Importer whose walk leaves out media files smaller than MediaSizeFloorBytes.
type SizeFloor interface {
	MediaSizeFloorBytes() int64
}

// TagEvidence is an Importer that can read the embedded tags of a folder's files, so the walk groups them by album
// instead of by their names (ADR-48); files it has no use for are left unread.
type TagEvidence interface {
	InspectTags(ctx context.Context, root string, relPaths []string) (inspect.TagGrouper, error)
}

// NameEvidence is an Importer whose unit is one work: a folder whose files' names say two is walked as two.
type NameEvidence interface {
	InspectNames(root string) inspect.TagGrouper
}

// BookFiles is an Importer whose walk counts ebook files as media: a book library's.
type BookFiles interface {
	TakesBookFiles() bool
}

// FolderPacker is an Importer whose media may arrive as a folder of loose files (a comic's page images) that it packs
// into one file of its own before the walk, so the library only ever holds files (ADR-23 extension point).
type FolderPacker interface {
	// PackFolders writes one file below workspace for each folder under source it takes, never writing to source; what
	// it packed is returned even when another folder failed.
	PackFolders(ctx context.Context, source, workspace string) ([]PackedFolder, error)
}

// PackedFolder is one packed file and the source files it was made from, by absolute path.
type PackedFolder struct {
	File  string
	Pages []string
}

// HeldCommitter is an Importer whose held units a person commits by hand: as resolved, or as a work named.
type HeldCommitter interface {
	CommitHeld(ctx context.Context, request HeldRequest) (library.Placement, error)
}

// Fitter is an Importer that says how well a walked unit's own files suit its media type, for a Best match import that
// routes each unit to the library that fits it. 0 is not this type; the highest fit wins, a tie routes nowhere.
type Fitter interface {
	Fit(unit inspect.Unit) float64
}

// VideoHolder is an Importer whose libraries can hold video (ADR-23); a Best match asks no other type about a video.
type VideoHolder interface {
	// HoldsVideo says the library takes video; a type without this takes none.
	HoldsVideo(categoryID int64) bool
}

// Screener is an Importer whose type claims units before another type commits them (ADR-23): Screen answers why a unit
// is this type's, "" when it is not. categoryID is the library of this type that would take it.
type Screener interface {
	Screen(ctx context.Context, categoryID int64, sourcePath string, unit inspect.Unit) string
}

// ReasonNoLibraryFits skips a unit of a Best match import that no library's media type takes.
const ReasonNoLibraryFits = library.UnitReasonNoLibraryFits

// ReasonTooSmall skips a unit of a Best match import that only its size keeps out of a library.
const ReasonTooSmall = library.UnitReasonTooSmall

// The fits a Fitter answers, on one scale so that types compare.
const (
	// FitDecisive is a name that says outright it is the type's.
	FitDecisive = 1.0
	// FitCertain is files of a shape only the type has: an episode's name, an ebook, an audiobook's own file.
	FitCertain = 0.9
	// FitLikely is files of the type's kind that nothing says otherwise of.
	FitLikely = 0.6
	// FitPossible is files the type could hold although another type usually does.
	FitPossible = 0.3
	// FitFallback is files of the type's kind whose names say nothing the type can read.
	FitFallback = 0.1
)
