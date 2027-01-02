package importjob

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/identify/model"
	importbatch "github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/importing/journal"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// ManualCommitter is what a person does with units the walk did not place: commit one held (best guess or a named work), commit every held one, or place what was decided before the session had a library; units sharing a folder keep their files, others re-walk theirs (reconstructUnit).
type ManualCommitter struct {
	fsys     fsx.FS
	sessions library.ImportSessions
	// packs moves a placed unit's pack membership from QUEUED to RESOLVED, as the walk's placement does.
	packs library.Packs
	// importerFor is the importer of a library's media type, nil for a type without one.
	importerFor func(categoryID int64) importbatch.Importer
	// releases keeps what a grabbed release said with the files it brought; records nothing until WithReleases.
	releases releaseNotes
	// guessFloor is the least confidence "Commit anyway" places a library's best guess at; nil takes any.
	guessFloor func(categoryID int64) float64
	// committed is told of each unit placed, as the walk's Config.OnCommitted is; nil is told nothing.
	committed func(ctx context.Context)
	// choice is what the person chose for this commit.
	choice Choice
	// journal takes back what a stopped placing left; nil journals nothing.
	journal *journal.Journal
	// taught is told what a person said of a unit's names; nil learns nothing.
	taught func(ctx context.Context, teaching library.Teaching)
}

// Choice is what a person chose for the units being imported by hand; the zero value places each as its own guess.
type Choice struct {
	// CategoryID moves a unit to this library before it is placed; 0 leaves it where it is.
	CategoryID int64 `json:"category_id,omitempty"`
	// Monitor is what an item this commit adds is monitored for: a batch.Monitor value, MonitorLibrary, or "" for
	// what the unit's import would have done.
	Monitor string `json:"monitor,omitempty"`
	// Monitors is Monitor for single units, by unit id, where a row was set on its own.
	Monitors map[int64]string `json:"monitors,omitempty"`
	// Source is the release source the files are recorded as (bluray, webdl, cd ...) instead of what the name says.
	Source string `json:"source,omitempty"`
	// Provider and ExternalID name one item every unit is placed as; both empty leaves each its own.
	Provider   string `json:"provider,omitempty"`
	ExternalID string `json:"external_id,omitempty"`
	// ExcludedIDs are units a "commit everything" leaves held.
	ExcludedIDs []int64 `json:"excluded_ids,omitempty"`
}

// With is the committer placing the way choice says.
func (m ManualCommitter) With(choice Choice) ManualCommitter {
	m.choice = choice
	return m
}

// monitorOf is what an item a commit adds is monitored for.
func (m ManualCommitter) monitorOf(session library.Session, unitID int64) string {
	chosen := cmp.Or(m.choice.Monitors[unitID], m.choice.Monitor)
	switch {
	case chosen == MonitorLibrary:
		return ""
	case chosen != "":
		return chosen
	case session.Origin == library.ImportOriginWatched || session.Origin == library.ImportOriginClient:
		return importbatch.MonitorNone
	default:
		return ""
	}
}

// WithCommitted has what follows an import (tracklists, probing, counts) follow a unit placed by hand too.
func (m ManualCommitter) WithCommitted(committed func(ctx context.Context)) ManualCommitter {
	m.committed = committed
	return m
}

// WithGuessFloor makes "Commit anyway" refuse a guess below its library's type's floor, one rule for every type.
func (m ManualCommitter) WithGuessFloor(floor func(categoryID int64) float64) ManualCommitter {
	m.guessFloor = floor
	return m
}

// WithReleases makes the committer keep a grabbed release's name facts with the files it places (QUAL-1).
func (m ManualCommitter) WithReleases(acquisitions importbatch.AcquisitionSource, clk clock.Clock) ManualCommitter {
	m.releases = releaseNotes{acquisitions: acquisitions, clock: clk}
	return m
}

// WithJournal makes a placing by hand survive a stop: the process's one journal, shared with the import job.
func (m ManualCommitter) WithJournal(placings *journal.Journal) ManualCommitter {
	m.journal = placings
	return m
}

// ErrHeldCommitNotBuilt is a library whose media type cannot place a held unit by hand.
var ErrHeldCommitNotBuilt = errors.New("importjob: this library's media type does not commit held units by hand")

// WithTaught hands every placement a person made to the knowledge base.
func (m ManualCommitter) WithTaught(taught func(ctx context.Context, teaching library.Teaching)) ManualCommitter {
	m.taught = taught
	return m
}

// NewManualCommitter builds one; every argument is required.
func NewManualCommitter(
	fsys fsx.FS, sessions library.ImportSessions, packs library.Packs, importerFor func(categoryID int64) importbatch.Importer,
) ManualCommitter {
	return ManualCommitter{fsys: fsys, sessions: sessions, packs: packs, importerFor: importerFor}
}

// ErrSessionHasNoCategory means the session must be given a category
// (AssignCategory) before anything of its own can be placed.
var ErrSessionHasNoCategory = errors.New("importjob: import session has no category to place into")

// ErrSessionReverted means every placement this session made has already
// been undone -- refused rather than silently re-creating what a revert just
// removed.
var ErrSessionReverted = errors.New("importjob: import session was reverted")

// ErrUnitNotQueued means CommitHeld was asked to override a unit that is not
// currently QUEUE -- only a below-threshold unit has a held decision to
// override.
var ErrUnitNotQueued = errors.New("importjob: unit is not queued for review")

// ErrNoCandidate means a unit has nothing IDENTIFY ever ranked to commit --
// true of a FAILED unit and of a QUEUE unit GROUP alone could not resolve at
// all.
var ErrNoCandidate = errors.New("importjob: unit has no candidate to commit")

// ErrUnitChanged means a re-walk no longer matches what WALK recorded (a different file count): the source changed, and placing a stale unit would commit the wrong thing.
var ErrUnitChanged = errors.New("importjob: unit's own files no longer match what was inspected")

// CommitHeld force-commits one QUEUE-decision unit as its own best guess: a person overriding DECIDE's threshold,
// not a second identification.
func (m ManualCommitter) CommitHeld(ctx context.Context, unitID int64) (library.Placement, error) {
	return m.commitHeld(ctx, unitID, nil)
}

// CommitHeldAs force-commits one QUEUE-decision unit as the work a person named ("Identify as...", for a unit
// IDENTIFY found nothing for, or found the wrong thing): a stated identifier outranks any guess.
func (m ManualCommitter) CommitHeldAs(ctx context.Context, unitID int64, provider, externalID string) (library.Placement, error) {
	return m.commitHeld(ctx, unitID, &importbatch.Named{Provider: provider, ExternalID: externalID})
}

// CommitHeldPaired places the files a person paired with tracks of one release; the rest stay where they are.
func (m ManualCommitter) CommitHeldPaired(ctx context.Context, unitID int64, named importbatch.Named, releaseID string, pairs []importbatch.Pair) (library.Placement, error) {
	session, unit, err := m.heldUnit(ctx, unitID)
	if err != nil {
		return library.Placement{}, err
	}
	// A unit with a work already has its files in the library, and a media type without a matcher would place every file.
	if _, ok := m.importerFor(*unit.PlacesInto(session)).(importbatch.Pairer); !ok || unit.WorkID != nil {
		return library.Placement{}, fmt.Errorf("importjob: unit %d: %w", unit.ID, importbatch.ErrNoPairing)
	}
	return m.placeHeld(ctx, session, unit, &named, pairedOn{named: named, releaseID: releaseID, pairs: pairs})
}

// DismissUnpaired gives up the files a pairing left out, on a person's word: the download may then be cleaned up.
func (m ManualCommitter) DismissUnpaired(ctx context.Context, unitID int64) error {
	unit, err := m.sessions.GetUnit(ctx, unitID)
	if err != nil {
		return fmt.Errorf("importjob: get unit %d: %w", unitID, err)
	}
	if unit.Decision != library.UnitQueue || unit.Reason != library.UnitReasonUnpaired {
		return fmt.Errorf("importjob: unit %d: %w", unitID, ErrUnitNotQueued)
	}
	if err := m.sessions.SetUnitDecisions(ctx, unit.SessionID, []library.UnitDecision{{
		UnitID: unit.ID, Decision: library.UnitSkip, CandidatesJSON: unit.CandidatesJSON, Reason: library.UnitReasonDismissed,
	}}); err != nil {
		return fmt.Errorf("importjob: dismiss unit %d: %w", unit.ID, err)
	}
	return nil
}

// pairedOn is a person's own file-by-file placing; the zero value leaves the pairing to the media type.
type pairedOn struct {
	named     importbatch.Named
	releaseID string
	pairs     []importbatch.Pair
	copyOnly  bool
}

// Pairing shows how a held unit's files line up with the tracks of the album named, else of its top candidate.
func (m ManualCommitter) Pairing(ctx context.Context, unitID int64, named *importbatch.Named, fingerprint bool) (importbatch.Pairing, error) {
	session, unit, err := m.heldUnit(ctx, unitID)
	if err != nil {
		return importbatch.Pairing{}, err
	}
	if unit.WorkID != nil {
		return importbatch.Pairing{}, fmt.Errorf("importjob: unit %d: %w", unit.ID, importbatch.ErrNoPairing)
	}
	categoryID := *unit.PlacesInto(session)
	importer := m.importerFor(categoryID)
	pairer, ok := importer.(importbatch.Pairer)
	if !ok {
		return importbatch.Pairing{}, fmt.Errorf("importjob: unit %d: %w", unit.ID, ErrHeldCommitNotBuilt)
	}
	reconstructed, err := m.rewalk(ctx, session, unit, importer)
	if err != nil {
		return importbatch.Pairing{}, err
	}
	if named == nil {
		top, err := topCandidate(unit)
		if err != nil {
			return importbatch.Pairing{}, err
		}
		if top.ExternalID == nil {
			return importbatch.Pairing{}, fmt.Errorf("importjob: unit %d: %w", unit.ID, ErrNoCandidate)
		}
		named = &importbatch.Named{Provider: top.ExternalID.Provider, ExternalID: top.ExternalID.ExternalID}
	}
	root, own := unitsRoot(m.fsys, session.SourcePath)
	return pairer.Pairing(ctx, importbatch.HeldRequest{
		SessionID: session.ID, CategoryID: categoryID, SourcePath: root, Loose: own != nil, Unit: reconstructed, As: named,
	}, fingerprint)
}

func (m ManualCommitter) commitHeld(ctx context.Context, unitID int64, named *importbatch.Named) (library.Placement, error) {
	session, unit, err := m.heldUnit(ctx, unitID)
	if err != nil {
		return library.Placement{}, err
	}
	return m.placeHeld(ctx, session, unit, named, pairedOn{})
}

// heldUnit is a unit waiting for a person, in a session that can still place it, with a library to go to.
func (m ManualCommitter) heldUnit(ctx context.Context, unitID int64) (library.Session, library.Unit, error) {
	unit, err := m.sessions.GetUnit(ctx, unitID)
	if err != nil {
		return library.Session{}, library.Unit{}, fmt.Errorf("importjob: get unit %d: %w", unitID, err)
	}
	if unit.Decision != library.UnitQueue {
		return library.Session{}, library.Unit{}, fmt.Errorf("importjob: unit %d: %w", unitID, ErrUnitNotQueued)
	}
	session, err := m.sessions.Get(ctx, unit.SessionID)
	if err != nil {
		return library.Session{}, library.Unit{}, fmt.Errorf("importjob: get session %d: %w", unit.SessionID, err)
	}
	if err := checkPlaceable(session); err != nil {
		return library.Session{}, library.Unit{}, err
	}
	if unit.PlacesInto(session) == nil {
		return library.Session{}, library.Unit{}, fmt.Errorf("importjob: session %d: %w", session.ID, ErrSessionHasNoCategory)
	}
	return session, unit, nil
}

// minimumGuess keeps a guess of no confidence at all distinguishable from a person's naming.
const minimumGuess = 0.001

// placeHeld hands one unit to its library's media type, re-walked from its own folder, and records what was placed. The
// unit has a library: its own or its session's.
func (m ManualCommitter) placeHeld(
	ctx context.Context, session library.Session, unit library.Unit, named *importbatch.Named, paired pairedOn,
) (library.Placement, error) {
	categoryID := *unit.PlacesInto(session)
	importer := m.importerFor(categoryID)
	committer, ok := importer.(importbatch.HeldCommitter)
	if !ok {
		return library.Placement{}, fmt.Errorf("importjob: unit %d: %w", unit.ID, ErrHeldCommitNotBuilt)
	}
	if err := m.journal.Ready(ctx, session.SourcePath); err != nil {
		return library.Placement{}, fmt.Errorf("importjob: unit %d: %w", unit.ID, err)
	}
	reconstructed, err := m.rewalk(ctx, session, unit, importer)
	if err != nil {
		return library.Placement{}, err
	}
	if named == nil && m.choice.Provider != "" {
		named = &importbatch.Named{Provider: m.choice.Provider, ExternalID: m.choice.ExternalID}
	}
	monitor := m.monitorOf(session, unit.ID)
	ctx = importbatch.WithMonitor(ctx, monitor)
	root, own := unitsRoot(m.fsys, session.SourcePath)
	request := importbatch.HeldRequest{
		Monitor:   monitor,
		SessionID: session.ID, CategoryID: categoryID, AcquisitionID: session.AcquisitionID,
		SourcePath: root, Loose: own != nil, Unit: reconstructed, As: named,
		ReleaseTitle: m.releases.titleOf(ctx, session.AcquisitionID), ReleaseID: paired.releaseID, Pairs: paired.pairs, CopyOnly: paired.copyOnly,
	}
	top, topErr := topCandidate(unit)
	if topErr == nil {
		request.Top = &top
	}
	if named == nil && unit.WorkID == nil && request.Top == nil {
		return library.Placement{}, topErr
	}
	switch {
	case unit.WorkID != nil:
		request.WorkID = *unit.WorkID
	case named == nil && request.Top.Strategy == importbatch.StrategyResolved && request.Top.WorkID != nil:
		request.WorkID = *request.Top.WorkID
	case named == nil && request.Top.ExternalID != nil:
		// Commit anyway means the best guess for every type: here the top-ranked candidate's own id.
		request.As = &importbatch.Named{Provider: request.Top.ExternalID.Provider, ExternalID: request.Top.ExternalID.ExternalID}
		request.Guess = max(request.Top.Confidence, minimumGuess)
	}
	if request.As != nil {
		as := *request.As
		as.Seen = seenOf(unit, as)
		request.As = &as
	}
	if request.Guess > 0 && m.guessFloor != nil && request.Guess < m.guessFloor(categoryID) {
		return library.Placement{}, fmt.Errorf("importjob: unit %d: %w", unit.ID, importbatch.ErrGuessTooWeak)
	}
	placing, run, err := m.journal.Begin(ctx)
	if err != nil {
		return library.Placement{}, err
	}
	defer run.End(ctx)
	placement, err := committer.CommitHeld(placing, request)
	if err != nil {
		return library.Placement{}, fmt.Errorf("importjob: commit unit %d: %w", unit.ID, err)
	}
	placement.ByHand = named != nil
	placement.Release = m.releases.originOf(ctx, importer, session.AcquisitionID, nameOfSource(session.SourcePath, own != nil))
	if m.choice.Source != "" {
		origin := library.ReleaseOrigin{Title: nameOfSource(session.SourcePath, own != nil), Revision: 1}
		if placement.Release != nil {
			origin = *placement.Release
		} else if m.releases.clock != nil {
			origin.GrabbedAt = m.releases.clock.Now().Unix()
		}
		origin.Source = m.choice.Source
		placement.Release = &origin
	}
	// A held unit records the override; a retried one drops why its library could not take it.
	if unit.Decision == library.UnitQueue || unit.Reason != "" {
		reason := "manual override"
		if unit.Decision == library.UnitCommit {
			reason = ""
		}
		decision := library.UnitDecision{
			UnitID: unit.ID, Decision: library.UnitCommit, Confidence: 1, WorkID: &placement.WorkID,
			CandidatesJSON: unit.CandidatesJSON, Reason: reason, Placed: &placement,
		}
		if err := m.recordOverride(run.Recording(ctx), session.ID, unit, decision, reconstructed, paired, placement); err != nil {
			return library.Placement{}, fmt.Errorf("importjob: record decision override for unit %d: %w", unit.ID, err)
		}
	} else if err := m.sessions.RecordPlacement(run.Recording(ctx), unit.ID, placement); err != nil {
		return library.Placement{}, fmt.Errorf("importjob: record placement for unit %d: %w", unit.ID, err)
	}
	if unit.PackID != nil {
		if err := m.packs.ResolveItem(ctx, unit.ID, placement.WorkID, placement.EditionID); err != nil {
			return library.Placement{}, fmt.Errorf("importjob: resolve pack item for unit %d: %w", unit.ID, err)
		}
	}
	if m.taught != nil && !paired.copyOnly {
		source := nameOfSource(session.SourcePath, own != nil)
		m.taught(ctx, teachingOf(categoryID, reconstructed, source, m.ownFolders(ctx, session, unit, reconstructed, source, request.Loose), request, placement))
	}
	if m.committed != nil {
		m.committed(ctx)
	}
	return placement, nil
}

// ownFolders says which folder names a unit's correction may speak for.
type ownFolders struct {
	// source is the session's source folder being the unit's own release folder.
	source bool
	// shared answers for a folder below it that holds other units too.
	shared func(folder string) bool
}

// ownFolders keeps a correction from naming a place: a folder other units lie in, or the source, unless it is the
// release grabbed or reads as the release its one unit's files are.
func (m ManualCommitter) ownFolders(
	ctx context.Context, session library.Session, unit library.Unit, walked inspect.Unit, source string, loose bool,
) ownFolders {
	own := ownFolders{shared: func(folder string) bool {
		if folder != unit.RelPath {
			return false
		}
		sharing, err := m.sessions.UnitsInFolder(ctx, session.ID, folder)
		return err != nil || len(sharing) > 1
	}}
	if loose || session.UnitsTotal != 1 || learned.NameKey(source) == "" {
		return own
	}
	relPaths := make([]string, len(walked.Media))
	for index, file := range walked.Media {
		relPaths[index] = file.RelPath
	}
	atRoot := unit.RelPath == "" || unit.RelPath == "."
	own.source = session.AcquisitionID != nil || atRoot && learned.ReleaseRoot(source, relPaths)
	return own
}

// recordOverride records a person's placing; files the person left unpaired, and files the library did not take (no
// better than its own), stay held in a unit of their own.
func (m ManualCommitter) recordOverride(
	ctx context.Context, sessionID int64, unit library.Unit, decision library.UnitDecision, walked inspect.Unit, paired pairedOn, placement library.Placement,
) error {
	rest := library.NewUnit{
		RelPath: unit.RelPath, Shape: unit.Shape, EvidenceJSON: unit.EvidenceJSON,
		Reason: library.UnitReasonUnpaired, CategoryID: unit.CategoryID,
	}
	// What was placed, else what was asked for.
	placed := placement.SourceRels
	if placed == nil {
		for _, pair := range paired.pairs {
			placed = append(placed, pair.RelPath)
		}
	}
	var keptFiles, keptBytes int64
	for _, file := range walked.Media {
		if placed == nil || slices.Contains(placed, file.RelPath) {
			keptFiles++
			keptBytes += file.SizeBytes
			continue
		}
		within := file.RelPath
		if unit.RelPath != "" && unit.RelPath != "." {
			within = strings.TrimPrefix(within, unit.RelPath+"/")
		}
		rest.Media = append(rest.Media, library.UnitMedia{RelPath: within, SizeBytes: file.SizeBytes})
		rest.FileCount++
		rest.Bytes += file.SizeBytes
	}
	if rest.FileCount == 0 {
		return m.sessions.SetUnitDecisions(ctx, sessionID, []library.UnitDecision{decision})
	}
	// The album just chosen is what the matcher opens on for the rest.
	candidates := unit.CandidatesJSON
	if paired.named.ExternalID != "" {
		candidates = library.CandidatesJSON([]model.Identification{{
			Strategy: "manual", Confidence: 1,
			ExternalID: &model.ExternalID{Provider: paired.named.Provider, ExternalID: paired.named.ExternalID},
		}})
	}
	return m.sessions.SplitUnit(ctx, sessionID, decision, keptFiles, keptBytes, rest, candidates)
}

// PlaceUnplaced places every unit this session decided COMMIT but never placed, which is what a session walked before
// it had a library holds once it is given one. Best-effort: one bad unit does not stop the rest, and one with no
// library yet waits.
func (m ManualCommitter) PlaceUnplaced(ctx context.Context, sessionID int64) (placed int, errs []error) {
	session, err := m.sessions.Get(ctx, sessionID)
	if err != nil {
		return 0, []error{fmt.Errorf("importjob: get session %d: %w", sessionID, err)}
	}
	if err := checkPlaceable(session); err != nil {
		return 0, []error{err}
	}
	units, err := m.sessions.ListUnplacedCommitUnits(ctx, sessionID)
	if err != nil {
		return 0, []error{fmt.Errorf("importjob: list unplaced units for session %d: %w", sessionID, err)}
	}
	units, err = placeable(session, units)
	if err != nil {
		return 0, []error{err}
	}
	for _, unit := range units {
		if ctx.Err() != nil {
			return placed, append(errs, ctx.Err())
		}
		if _, err := topCandidate(unit); err != nil {
			errs = append(errs, err)
			continue
		}
		if _, err := m.placeHeld(ctx, session, unit, nil, pairedOn{}); err != nil {
			errs = append(errs, err)
			if noteErr := m.noteRefusal(ctx, unit, err); noteErr != nil {
				errs = append(errs, noteErr)
			}
			if closeErr := m.closeUnplaceable(ctx, session.ID, unit, err); closeErr != nil {
				errs = append(errs, closeErr)
			}
			continue
		}
		placed++
	}
	return placed, errs
}

// closeUnplaceable ends a unit no later try can place, so its download is failed rather than kept for ever: nothing
// in it is new any more, or its files are gone. A library that still cannot take it leaves it waiting.
func (m ManualCommitter) closeUnplaceable(ctx context.Context, sessionID int64, unit library.Unit, placeErr error) error {
	decision := library.UnitDecision{UnitID: unit.ID, CandidatesJSON: unit.CandidatesJSON, Reason: placeErr.Error()}
	switch {
	case errors.Is(placeErr, importbatch.ErrNothingToPlace):
		decision.Decision, decision.Reason = library.UnitSkip, importbatch.ReasonNothingNew
	case errors.Is(placeErr, ErrUnitChanged):
		decision.Decision = library.UnitFailed
	default:
		return nil
	}
	if err := m.sessions.SetUnitDecisions(ctx, sessionID, []library.UnitDecision{decision}); err != nil {
		return fmt.Errorf("importjob: close unit %d: %w", unit.ID, err)
	}
	return nil
}

// CommitAllHeld force-commits the units a preview run held for review (revision.md 7.9's "commit all / selected"):
// CommitHeld repeated. only, when non-empty, names the subset; best-effort as PlaceUnplaced is.
func (m ManualCommitter) CommitAllHeld(ctx context.Context, sessionID int64, only []int64) (committed int, errs []error) {
	session, err := m.sessions.Get(ctx, sessionID)
	if err != nil {
		return 0, []error{fmt.Errorf("importjob: get session %d: %w", sessionID, err)}
	}
	if err := checkPlaceable(session); err != nil {
		return 0, []error{err}
	}
	units, err := m.sessions.ListUnits(ctx, sessionID)
	if err != nil {
		return 0, []error{fmt.Errorf("importjob: list units for session %d: %w", sessionID, err)}
	}
	if m.choice.CategoryID == 0 {
		if units, err = placeable(session, units); err != nil {
			return 0, []error{err}
		}
	}
	for _, unit := range units {
		if ctx.Err() != nil {
			return committed, append(errs, ctx.Err())
		}
		// Files a person left out of a pairing are not placed by a bulk guess.
		if unit.Decision != library.UnitQueue || unit.Reason == library.UnitReasonUnpaired || (len(only) > 0 && !slices.Contains(only, unit.ID)) ||
			slices.Contains(m.choice.ExcludedIDs, unit.ID) {
			continue
		}
		target, err := m.moved(ctx, unit)
		if err != nil {
			errs = append(errs, err)
			if noteErr := m.noteRefusal(ctx, unit, err); noteErr != nil {
				errs = append(errs, noteErr)
			}
			continue
		}
		unit = target
		if _, err := m.placeHeld(ctx, session, unit, nil, pairedOn{}); err != nil {
			errs = append(errs, err)
			if noteErr := m.noteRefusal(ctx, unit, err); noteErr != nil {
				errs = append(errs, noteErr)
			}
			continue
		}
		committed++
	}
	return committed, errs
}

// moved is the unit after it went to the library the choice names, read again there; unchanged without one.
func (m ManualCommitter) moved(ctx context.Context, unit library.Unit) (library.Unit, error) {
	if m.choice.CategoryID == 0 || unit.CategoryID != nil && *unit.CategoryID == m.choice.CategoryID {
		return unit, nil
	}
	if err := m.MoveUnit(ctx, unit.ID, m.choice.CategoryID); err != nil {
		return library.Unit{}, err
	}
	return m.sessions.GetUnit(ctx, unit.ID)
}

// checkPlaceable refuses a session whose placements were already undone: ClearImportUnitPlacement leaves the decision,
// so a reverted session's COMMIT units would otherwise look unplaced again.
func checkPlaceable(session library.Session) error {
	if session.State == library.ImportReverted {
		return fmt.Errorf("importjob: session %d: %w", session.ID, ErrSessionReverted)
	}
	return nil
}

// placeable are the units that have a library, their own or the session's; a session none of whose units has one is
// refused, so it is given a library first.
func placeable(session library.Session, units []library.Unit) ([]library.Unit, error) {
	if session.CategoryID != nil {
		return units, nil
	}
	var routed []library.Unit
	for _, unit := range units {
		if unit.CategoryID != nil {
			routed = append(routed, unit)
		}
	}
	if len(routed) == 0 {
		return nil, fmt.Errorf("importjob: session %d: %w", session.ID, ErrSessionHasNoCategory)
	}
	return routed, nil
}

// seenOf is what the unit's own suggestion of an id said of itself, empty when none names it.
func seenOf(unit library.Unit, named importbatch.Named) model.Seen {
	candidates, err := library.UnitCandidates(unit.CandidatesJSON)
	if err != nil {
		return model.Seen{}
	}
	for _, candidate := range candidates {
		if id := candidate.ExternalID; id != nil && id.Provider == named.Provider && id.ExternalID == named.ExternalID {
			return model.Seen{Title: candidate.Parsed(), Date: candidate.Dated()}
		}
	}
	return model.Seen{}
}

// topCandidate decodes a unit's own ranked candidates (IDENTIFY's merged
// result, best first -- model.ChainResult.Candidates' own doc comment) and
// answers the first.
func topCandidate(unit library.Unit) (model.Identification, error) {
	if unit.CandidatesJSON == "" {
		return model.Identification{}, fmt.Errorf("importjob: unit %d: %w", unit.ID, ErrNoCandidate)
	}
	candidates, err := library.UnitCandidates(unit.CandidatesJSON)
	if err != nil {
		return model.Identification{}, fmt.Errorf("importjob: decode candidates for unit %d: %w", unit.ID, err)
	}
	if len(candidates) == 0 {
		return model.Identification{}, fmt.Errorf("importjob: unit %d: %w", unit.ID, ErrNoCandidate)
	}
	// The best reading is another type's: nothing this library holds is the unit's to confirm.
	if other := candidates[0].OtherType(); other != "" {
		return model.Identification{}, fmt.Errorf("importjob: unit %d: %w", unit.ID, OtherTypeReading{MediaType: other, Title: candidates[0].Parsed()})
	}
	return candidates[0], nil
}

// rewalk is a unit as its library's type finds it now, its files named from the session's source as a batch's are.
func (m ManualCommitter) rewalk(ctx context.Context, session library.Session, unit library.Unit, importer importbatch.Importer) (inspect.Unit, error) {
	floor, books := typeWalk(importer)
	root, own := unitsRoot(m.fsys, session.SourcePath)
	walked, err := m.reconstructUnit(ctx, path.Join(root, unit.RelPath), unit, floor, books)
	if err != nil {
		return inspect.Unit{}, err
	}
	if own != nil {
		// The other files of the folder belong to other downloads.
		walked.Other = slices.DeleteFunc(walked.Other, func(file inspect.File) bool { return !slices.Contains(own, file.RelPath) })
	}
	for _, files := range [][]inspect.File{walked.Media, walked.Other} {
		for index := range files {
			files[index].RelPath = path.Join(unit.RelPath, files[index].RelPath)
		}
	}
	return walked, nil
}

// reconstructUnit re-derives a unit's file list by re-walking its decided boundary (unit.RelPath under the session's source_path); one unit per directory uses a plain inspect.Run.
// Several rows sharing a rel_path (GROUP's track-continuity split of a flat drop) go through inspect.SplitDirectory and match back by ascending id, the order Walker emitted them; inspect.Run's group() re-sorts, so it is not equivalent. A file-count mismatch is refused.
func (m ManualCommitter) reconstructUnit(ctx context.Context, root string, unit library.Unit, floorBytes int64, books bool) (inspect.Unit, error) {
	var reconstructed inspect.Unit
	stored, err := m.sessions.ListUnitMedia(ctx, unit.ID)
	if err != nil {
		return inspect.Unit{}, fmt.Errorf("importjob: list media of unit %d: %w", unit.ID, err)
	}
	if len(stored) > 0 {
		// Found by what it was when inspected, never by its position in a new split of the folder.
		return m.storedUnit(ctx, root, unit, stored, floorBytes, books)
	}
	sharing, err := m.sessions.UnitsInFolder(ctx, unit.SessionID, unit.RelPath)
	if err != nil {
		return inspect.Unit{}, err
	}
	if len(sharing) <= 1 {
		found, err := inspect.Run(ctx, m.fsys, root, inspect.Options{MediaSizeFloorBytes: floorBytes, Books: books, Folder: unit.RelPath != ""})
		if errors.Is(err, fs.ErrNotExist) {
			return inspect.Unit{}, fmt.Errorf("importjob: unit %d: its folder is gone: %w", unit.ID, ErrUnitChanged)
		}
		if err != nil {
			return inspect.Unit{}, fmt.Errorf("importjob: re-walk unit %d: %w", unit.ID, err)
		}
		reconstructed, err = wholeFolder(found.Units)
		if err != nil {
			return inspect.Unit{}, fmt.Errorf("importjob: unit %d: %w", unit.ID, err)
		}
	} else {
		units, err := inspect.SplitDirectory(ctx, m.fsys, root, nil, floorBytes, books)
		if err != nil {
			return inspect.Unit{}, fmt.Errorf("importjob: re-split directory for unit %d: %w", unit.ID, err)
		}
		if len(units) != len(sharing) {
			return inspect.Unit{}, fmt.Errorf(
				"importjob: unit %d: re-split found %d unit(s) sharing %q, expected %d: %w",
				unit.ID, len(units), unit.RelPath, len(sharing), ErrUnitChanged)
		}
		index := slices.Index(sharing, unit.ID)
		if index < 0 {
			return inspect.Unit{}, fmt.Errorf("importjob: unit %d: not found among its own siblings sharing %q",
				unit.ID, unit.RelPath)
		}
		reconstructed = units[index]
	}

	if int64(len(reconstructed.Media)) != unit.FileCount {
		return inspect.Unit{}, fmt.Errorf("importjob: unit %d: re-walk found %d file(s), expected %d: %w",
			unit.ID, len(reconstructed.Media), unit.FileCount, ErrUnitChanged)
	}
	// reconstructed.Directory is "" (re-walked/re-split at its own root) --
	// restore the real rel_path, which CommitUnit's own error messages and
	// its directory-name naming fallback both read.
	reconstructed.Directory = unit.RelPath
	return reconstructed, nil
}

// wholeFolder is the one unit of a folder a unit had to itself. This walk reads no tags and knows no type's names, so it
// may split what the first one kept together; folders below with units of their own stay theirs.
func wholeFolder(units []inspect.Unit) (inspect.Unit, error) {
	var whole inspect.Unit
	found := false
	for _, unit := range units {
		if unit.Directory != "" {
			continue
		}
		if !found {
			whole, found = unit, true
			continue
		}
		whole.Media = append(whole.Media, unit.Media...)
		for _, file := range unit.Other {
			if !slices.ContainsFunc(whole.Other, func(have inspect.File) bool { return have.RelPath == file.RelPath }) {
				whole.Other = append(whole.Other, file)
			}
		}
	}
	if !found {
		return inspect.Unit{}, fmt.Errorf("re-walk found nothing of its own: %w", ErrUnitChanged)
	}
	return whole, nil
}

// besides is the folder's other files a unit of these media keeps: not those named after a media file of another unit.
func besides(folder inspect.Unit, own []inspect.File) []inspect.File {
	stem := func(file inspect.File) string {
		return strings.TrimSuffix(path.Base(file.RelPath), path.Ext(file.RelPath)) + "."
	}
	return slices.DeleteFunc(folder.Other, func(other inspect.File) bool {
		name := path.Base(other.RelPath)
		named := func(media inspect.File) bool { return strings.HasPrefix(name, stem(media)) }
		return !slices.ContainsFunc(own, named) && slices.ContainsFunc(folder.Media, named)
	})
}

// storedUnit rebuilds a unit that shares its folder from the media files kept for it: each must still be there at the
// size it had. The folder's other files (artwork, sidecars) are the ones no unit owns.
func (m ManualCommitter) storedUnit(ctx context.Context, root string, unit library.Unit, stored []library.UnitMedia, floorBytes int64, books bool) (inspect.Unit, error) {
	var evidence inspect.Evidence
	if err := json.Unmarshal([]byte(unit.EvidenceJSON), &evidence); err != nil {
		return inspect.Unit{}, fmt.Errorf("importjob: decode evidence of unit %d: %w", unit.ID, err)
	}
	reconstructed := inspect.Unit{Directory: unit.RelPath, Evidence: evidence}
	for _, file := range stored {
		info, err := m.fsys.Stat(path.Join(root, file.RelPath))
		if err != nil {
			return inspect.Unit{}, fmt.Errorf("importjob: unit %d: %s is gone: %w", unit.ID, file.RelPath, ErrUnitChanged)
		}
		if info.Size != file.SizeBytes {
			return inspect.Unit{}, fmt.Errorf("importjob: unit %d: %s changed size: %w", unit.ID, file.RelPath, ErrUnitChanged)
		}
		reconstructed.Media = append(reconstructed.Media, inspect.File{
			RelPath: file.RelPath, SizeBytes: info.Size, ModTime: info.ModTime, Class: inspect.ClassMedia,
		})
	}
	found, err := inspect.Run(ctx, m.fsys, root, inspect.Options{MediaSizeFloorBytes: floorBytes, Books: books, Folder: unit.RelPath != ""})
	if err != nil {
		return inspect.Unit{}, fmt.Errorf("importjob: re-walk unit %d: %w", unit.ID, err)
	}
	if folder, err := wholeFolder(found.Units); err == nil {
		reconstructed.Other = besides(folder, reconstructed.Media)
	}
	return reconstructed, nil
}

// teachingOf is what placing a held unit says of its names: these files are that work.
func teachingOf(categoryID int64, unit inspect.Unit, source string, own ownFolders, request importbatch.HeldRequest, placement library.Placement) library.Teaching {
	relPaths := make([]string, len(unit.Media))
	for index, file := range unit.Media {
		relPaths[index] = file.RelPath
	}
	teaching := library.Teaching{
		CategoryID: categoryID, Names: learned.CorrectedNames(relPaths, own.shared), WorkID: placement.WorkID, Origin: learned.OriginImport,
	}
	if own.source {
		teaching.Names = append(teaching.Names, source)
	}
	if request.As != nil {
		teaching.Provider, teaching.ExternalID = request.As.Provider, request.As.ExternalID
	}
	if top := request.Top; top != nil && top.ExternalID != nil {
		teaching.Over = top.ExternalID.Provider
	}
	return teaching
}
