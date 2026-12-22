package apiserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"path"
	"slices"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/quality"
	"github.com/makearr/Solarr/internal/identify/score"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/paginate"
)

// WorkDetailReader reads one work's full detail (WorksReader's own doc
// comment explains why this package never imports the library store).
type WorkDetailReader interface {
	// GetWorkDetail answers a missing id with an error wrapping sql.ErrNoRows.
	GetWorkDetail(ctx context.Context, id int64) (WorkDetailRow, error)
	// WorkPlaces answers the root folders and libraries a work is in, what deciding who may see it needs.
	WorkPlaces(ctx context.Context, id int64) (rootFolderIDs, categoryIDs []int64, err error)
	// ListWorkParts answers one page of a work's parts, of one group or of all with group "".
	ListWorkParts(ctx context.Context, id int64, group string, after paginate.TextCursor, limit int) ([]PartRow, error)
	// WorkFileDetails answers every path of a work's files and the files that may duplicate them.
	WorkFileDetails(ctx context.Context, id int64) ([]FileDetailRow, error)
}

// FileDetailRow is one file's paths, with the root folder each is under, and its duplicate candidates.
type FileDetailRow struct {
	MediaObjectID          int64
	Paths                  []FilePathRow
	SameBytes, SamePicture int
}

// FilePathRow is one place a file is held and how it was placed there.
type FilePathRow struct {
	RootFolderID int64
	RelPath      string
	LinkKind     string
	Primary      bool
}

// GroupRow is one group of a work: its ref, its label and its wanted item.
type GroupRow struct {
	Ref    string
	Label  string
	Wanted WantedRow
}

// ExternalIDRow is one provider's id for a work, edition or part.
type ExternalIDRow struct {
	Provider   string
	ExternalID string
}

// EditionRow is one edition of a work.
type EditionRow struct {
	ID              int64
	Kind            string
	Label           string
	Year            *int64
	Format          *string
	CatalogueNumber *string
	Barcode         *string
	RuntimeMs       *int64
	IsDefault       bool
	// Disambiguation, Packaging, Language and Script are empty when no provider said.
	Disambiguation, Packaging, Language, Script string
	ExternalIDs                                 []ExternalIDRow
}

// EditionLink is a work that holds a part on behalf of another.
type EditionLink struct {
	WorkID int64
	Title  string
}

// PartRow is one part (track, episode, chapter, ...) of a work.
type PartRow struct {
	ID       int64
	MediaRef string
	SortKey  string
	Title    *string
	// MediumTitle and ArtistCredit are empty when the disc has no name and the track has the album's artist.
	MediumTitle, ArtistCredit string
	// InEdition names the held collected edition that stands for the part, nil when none does.
	InEdition *EditionLink
	RuntimeMs *int64
	Date      *string
	// Rating is the part's own score, 0 to 10, with its votes; zero when none.
	Rating      float64
	Votes       int64
	Monitored   bool
	ExternalIDs []ExternalIDRow
	// Wanted is the track's own SINGLE desired_item, nil until someone
	// explicitly wants this one track on its own (todo 4.4).
	Wanted *WantedRow
	// File is what is on disk for this part, nil when nothing is.
	File *PartFileRow
	// AvailableAt is when the part is out, zero when unknown.
	AvailableAt time.Time
	// AvailableBasis and AvailableConfidence say how that time is known and how sure it is.
	AvailableBasis, AvailableConfidence string
	// AvailableGrace is how long after that time the part is waited for before it counts as out.
	AvailableGrace time.Duration
	// Section and Number place the part as its type does: "Disc 2", "3".
	Section, Number string
	AltNumbers      map[string]string
	Credits         []CreditRow
}

// PartFileRow is the file covering one part, and what probing measured.
type PartFileRow struct {
	MediaObjectID int64
	AudioCodec    string
	VideoCodec    string
	Container     string
	BitrateKbps   int64
	Lossless      bool
	Extension     string
	RelPath       string
	SizeBytes     int64
	// What the probe measured of a video; empty for a field it did not read.
	Resolution, HDR, AudioChannels string
	VideoBitrateKbps               int64
	AudioLanguages, Subtitles      []string
	FrameRate, CRF                 float64
	HeightPx, DurationMs           int64
	PageCount, PageShort, PageLong int64
	ImageFormat                    string
	ColourDepth, ChapterCount      int64
	ReleaseGroup                   string
}

// CreditRow is one work-level credit, the person's own name included so a
// client never needs a second round-trip just to display it.
type CreditRow struct {
	PersonID   int64
	PersonName string
	Role       string
	Character  string
	ImageURL   string
}

// WantedRow is the work's own album-level SET desired_item, when one exists.
type WantedRow struct {
	ID             int64
	Monitored      bool
	RequiredCount  *int64
	PresentCount   int64
	State          string
	LastSearchedAt int64
	// NextSearchAt and AutomaticSearch are set for an album only (F2); zero and empty otherwise.
	NextSearchAt    int64
	AutomaticSearch string
	// AvailableFrom is when the next part comes out while nothing is owed yet; 0 otherwise.
	AvailableFrom int64
}

// WorkDetailRow is a work's full detail. RootFolderIDs and CategoryIDs are not
// rendered -- GetWork uses them to run ListWorks' ADR-27 visibility check
// (both halves) against one item.
type WorkDetailRow struct {
	ID          int64
	MediaType   string
	Title       string
	SortTitle   string
	Year        *int64
	RuntimeMs   *int64
	Language    *string
	Description *string
	OnDisk      bool
	AddedAt     time.Time
	UpdatedAt   time.Time
	ExternalIDs []ExternalIDRow
	Editions    []EditionRow
	PartCount   int64
	Credits     []CreditRow
	Genres      []string
	// Tags are the work's tags with their ids, each once.
	Tags []TagRef
	// Rating is the work's certification ("" for none), RatingAge its youngest age (-1 unrated), AboveLimit whether a
	// library holding it does not admit it.
	Rating     string
	RatingAge  int64
	AboveLimit bool
	// Scores are provider ratings on a 0..10 scale.
	Scores        []ScoreRow
	RootFolderIDs []int64
	CategoryIDs   []int64
	// Wanted is nil when nothing has ever wanted this album.
	Wanted *WantedRow
	// LeadID is the person the work is listed under, 0 with none; Facets the type's own fields.
	LeadID int64
	Facets map[string][]string
	Groups []GroupRow
	// Pictures are the work's provider pictures by kind (poster, fanart, logo).
	Pictures map[string]string
	// Files are the files of a work with no parts.
	Files []PartFileRow
	// Organisations are the studios, networks or labels the work belongs to.
	Organisations []WorkOrganisationRow
	// Provisional is whether its metadata came only from a media server of the person's own.
	Provisional bool
}

// WorkOrganisationRow is one organisation of a work.
type WorkOrganisationRow struct {
	ID         int64
	Name, Role string
}

// BulkSelection is a selection as a query (section 21.7): every work visible under RootFolderIDs or CategoryIDs
// (ADR-27's two halves) that passes the list's own filters and whose id is in IDs (when non-empty) or is not in
// ExcludedIDs otherwise.
type BulkSelection struct {
	RootFolderIDs, CategoryIDs, IDs, ExcludedIDs []int64
	Fresh, Wanted, CutoffUnmet                   bool
	// Where is the list's custom filter as the JSON it carried; malformed answers ErrInvalidChoice.
	Where string
	// TagIDs and ExcludedTagIDs are the list's tag chips.
	TagIDs, ExcludedTagIDs []int64
	// AboveRating is the list's Above rating filter.
	AboveRating bool
	// OwnProfile is the list's own quality profile filter.
	OwnProfile bool
	// MediaType is the All list's type chip, "" for every type.
	MediaType string
	// PersonID is the list's person filter, 0 for none.
	PersonID int64
	// FavoriteUserID is the list's favorites-only filter as the viewer's id, 0 for none.
	FavoriteUserID int64
	// Watched and WatchPairs are the list's watch-status filter as the viewer sees it.
	Watched    string
	WatchPairs []WatchPair
}

// WorksMonitor toggles monitored state at the album and part level (section
// 19.6). Defined here and implemented by the caller, same reasoning as
// WorksReader's own doc comment.
type WorksMonitor interface {
	// MonitorWork monitors or unmonitors what scope names and answers the work's groups after. A missing work
	// answers an error wrapping sql.ErrNoRows, an option the type does not have ErrInvalidChoice.
	MonitorWork(ctx context.Context, workID int64, scope MonitorScope) ([]GroupRow, error)
	// SetTrackWanted ensures the track's SINGLE desired_item exists and sets monitored; unlike SetPartMonitored it does not resize required_count; missing ids wrap sql.ErrNoRows.
	SetTrackWanted(ctx context.Context, workID, partID int64, wanted bool) (WantedRow, error)
	// BulkSetMonitored is SetWorkMonitored over a selection (section 21.7). It returns how many works matched and the
	// ids whose monitored state actually changed (none for a preview, which changes nothing).
	BulkSetMonitored(ctx context.Context, selection BulkSelection, monitored, preview bool) (BulkMonitorOutcome, error)
	// RemoveWork drops the work's desired items and the work only when no files remain; deleteFiles recycles files (section 10.8); a missing id wraps sql.ErrNoRows.
	RemoveWork(ctx context.Context, workID int64, deleteFiles, exclude bool) (RemoveWorkResult, error)
	// RemovePart stops wanting one track; deleteFiles also recycles its file.
	// Answers a part outside the work with an error wrapping sql.ErrNoRows.
	RemovePart(ctx context.Context, workID, partID int64, deleteFiles bool) (RemovePartResult, error)
}

// MonitorScope is what POST /works/{id}/monitor changes: the whole work, a group, some parts, or an option.
type MonitorScope struct {
	Monitored bool
	// Group is set for one group; "" is a work's single group.
	Group   *string
	Parts   []int64
	Option  string
	Special bool
}

// RemovePartResult is what removing a track did.
type RemovePartResult struct {
	FilesRecycled int64
}

// RemoveWorkResult is what removing an album did.
type RemoveWorkResult struct {
	WorkDeleted bool
	FilesKept   int64
	// FilesRecycled counts what deleteFiles moved out of the library.
	FilesRecycled int64
}

// GetWork answers a work's structural detail; no scoring or Decision content
// yet (stage 4). A work under no readable root folder answers 404, same as missing.
func (s *Server) GetWork(w http.ResponseWriter, r *http.Request, id int64) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}

	if s.workDetail == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable,
			"Unavailable", "the library is not available")
		return
	}

	row, err := s.workDetail.GetWorkDetail(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such work")
		return
	}
	if err != nil {
		writeError(w, s.logger, err)
		return
	}

	rootFolderIDs, categoryIDs, err := s.visibility(access, nil)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if !workDetailVisible(rootFolderIDs, categoryIDs, row) || s.keptFromWork(r.Context(), access, id) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such work")
		return
	}

	view := buildWorkDetailView(row)
	requestRoots, requestCategories := s.visibleAt(access, actionLevels[actionSetMonitored])
	view.CanRequest = workDetailVisible(requestRoots, requestCategories, row)
	if view.Files != nil {
		annotateWholeFiles(access, row.CategoryIDs, s.ownTarget(r.Context(), access, id), *view.Files)
	}
	writeJSON(w, s.logger, http.StatusOK, view)
}

// ownTarget is the quality target a work was given of its own, nil when it follows its library's.
func (s *Server) ownTarget(ctx context.Context, access authz.Access, workID int64) *settings.QualityTarget {
	if s.workEditor == nil {
		return nil
	}
	row, err := s.workEditor.GetWorkEdit(ctx, workID)
	if err != nil || row.TargetID == nil {
		return nil
	}
	target, found := access.Snapshot().QualityTarget(*row.TargetID)
	if !found {
		return nil
	}
	return &target
}

// annotateFileQuality marks each file against the target and cutoff of the work's first library
// the caller can see (2026-09-19: "items show whether a file satisfies the target or cutoff").
func annotateFileQuality(access authz.Access, categoryIDs []int64, own *settings.QualityTarget, parts []gen.WorkPart) {
	files := make([]*gen.PartFile, len(parts))
	for index := range parts {
		files[index] = parts[index].File
	}
	annotateFiles(access, categoryIDs, own, files)
}

// annotateWholeFiles marks the files of a work with no parts the same way.
func annotateWholeFiles(access authz.Access, categoryIDs []int64, own *settings.QualityTarget, files []gen.PartFile) {
	pointers := make([]*gen.PartFile, len(files))
	for index := range files {
		pointers[index] = &files[index]
	}
	annotateFiles(access, categoryIDs, own, pointers)
}

// own is the work's target of its own, which replaces its library's.
func annotateFiles(access authz.Access, categoryIDs []int64, own *settings.QualityTarget, files []*gen.PartFile) {
	for _, id := range categoryIDs {
		category, err := access.Category(id, settings.PermissionRead)
		if err != nil {
			continue
		}
		if own != nil {
			category.QualityTarget = own
		}
		for _, file := range files {
			// A file the probe has not measured yet is not judged, rather than shown as failing.
			if file == nil || file.AudioCodec == nil && file.VideoCodec == nil {
				continue
			}
			judgement, judged := quality.Judge(access.Snapshot(), category, partFileFacts(*file))
			if !judged {
				return
			}
			meetsTarget, meetsCutoff := judgement.MeetsTarget, judgement.MeetsCutoff
			if category.QualityTarget != nil {
				file.MeetsTarget = &meetsTarget
			}
			file.MeetsCutoff = &meetsCutoff
			if category.QualityTarget != nil {
				setTargetCloseness(file, *category.QualityTarget, wantedLanguages(access.Snapshot(), category), judgement)
			}
		}
		return
	}
}

// setTargetCloseness shows how the file's size stands against the library's target, how each tag fits, and the parts that differ.
func setTargetCloseness(file *gen.PartFile, target settings.QualityTarget, languages *settings.LanguageProfile, judgement quality.File) {
	facts := partFileFacts(*file).File
	actual := float64(file.BitrateKbps)
	if file.SizeBytes != nil && file.DurationMs != nil && *file.DurationMs > 0 {
		actual = float64(*file.SizeBytes) * 8 / float64(*file.DurationMs)
	}
	if ratio, expected, ok := quality.SizeRatio(target, actual); ok {
		percent, kbps := int64(math.Round(ratio*100)), int64(math.Round(expected))
		file.TargetSizePct, file.TargetExpectedKbps = &percent, &kbps
	}
	// The languages a person wants are the library's language profile; the target's own list only fills in where there is none.
	fitTarget := target
	if languages != nil {
		if audio := append(slices.Clone(languages.AudioRequired), languages.AudioPreferred...); len(audio) > 0 {
			fitTarget.AudioLanguages = audio
		}
		if subtitles := append(slices.Clone(languages.SubtitleRequired), languages.SubtitlePreferred...); len(subtitles) > 0 {
			fitTarget.SubtitleLanguages = subtitles
		}
	}
	fits := quality.Fits(fitTarget, facts)
	notes := make([]gen.FitNote, 0, len(fits.Notes))
	for _, note := range fits.Notes {
		notes = append(notes, gen.FitNote{Tag: gen.FitNoteTag(note.Tag), Dimension: note.Dimension, Want: note.Want, Have: note.Have})
	}
	file.TargetFit = &gen.TargetFit{Notes: &notes,
		Resolution: fitLevel(fits.Resolution), VideoCodec: fitLevel(fits.VideoCodec), AudioCodec: fitLevel(fits.AudioCodec),
		AudioLanguage: fitLevel(fits.AudioLanguage), SubtitleLanguage: fitLevel(fits.SubtitleLanguage),
	}
	if judgement.Target == nil {
		return
	}
	gaps := make([]gen.TargetGap, 0)
	for _, gap := range judgement.Target.Gaps() {
		gaps = append(gaps, gen.TargetGap{Dimension: gap.Dimension, Want: gap.Want, Have: gap.Have})
	}
	file.TargetGaps = &gaps
}

// wantedLanguages is the language profile of a library, nil when it has none.
func wantedLanguages(snapshot *settings.Snapshot, category settings.Category) *settings.LanguageProfile {
	if category.LanguageProfileID == nil {
		return nil
	}
	profile, found := snapshot.LanguageProfile(*category.LanguageProfileID)
	if !found {
		return nil
	}
	return &profile
}

func fitLevel(fit quality.Fit) *gen.FitLevel {
	if fit == "" {
		return nil
	}
	level := gen.FitLevel(fit)
	return &level
}

// partFileFacts is what probing measured of a file, as the facts a profile judges.
func partFileFacts(file gen.PartFile) score.Facts {
	facts := score.Facts{File: score.FileFacts{
		AudioBitrate: file.BitrateKbps * 1000, OverallBitrate: file.BitrateKbps * 1000, Lossless: file.Lossless,
		AudioCodec: derefOr(file.AudioCodec, ""), Container: derefOr(file.Container, ""),
		// The file's own type, not ffprobe's demuxer list ("mov,mp4,m4a,3gp,3g2,mj2").
		Extension:  derefOr(file.Extension, ""),
		Resolution: derefOr(file.Resolution, ""), VideoCodec: derefOr(file.VideoCodec, ""), HDR: derefOr(file.Hdr, ""),
		AudioChannels: derefOr(file.AudioChannels, ""), AudioLanguages: derefOr(file.AudioLanguages, nil),
		SubtitleLanguages: derefOr(file.Subtitles, nil), VideoBitrate: derefOr(file.VideoBitrateKbps, 0) * 1000,
		FrameRate: float64(derefOr(file.FrameRate, 0)), CRF: float64(derefOr(file.Crf, 0)),
		Height: int(derefOr(file.Height, 0)), ColourDepth: int(derefOr(file.ColourDepth, 0)),
		ChapterCount: int(derefOr(file.ChapterCount, 0)), ChaptersProbed: file.ChapterCount != nil,
	}}
	return facts
}

// SetWorkMonitored toggles a work's album-level monitored state. The
// request body is decoded here, not by a generated wrapper, same as
// SubscribePerson/ImportSettings (ADR-31).
func (s *Server) SetWorkMonitored(w http.ResponseWriter, r *http.Request, id int64) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.workDetail == nil || s.worksMonitor == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable,
			"Unavailable", "monitoring is not available")
		return
	}

	var body gen.SetWorkMonitoredJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") {
		return
	}

	// Monitoring decides what is searched and downloaded: request, as search itself (2026-09-28).
	if !s.workPermitted(w, r, access, id, actionLevels[actionSetMonitored]) {
		return
	}

	if body.Option == nil && body.Monitored == nil {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "monitored is required without an option")
		return
	}
	scope := MonitorScope{
		Monitored: derefOr(body.Monitored, false), Group: body.Group, Parts: derefOr(body.Parts, nil),
		Option: derefOr(body.Option, ""), Special: derefOr(body.Specials, false),
	}
	groups, err := s.worksMonitor.MonitorWork(r.Context(), id, scope)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if scope.Monitored && derefOr(body.Search, false) {
		s.searchNowMonitored(r, id)
	}
	views := make([]gen.WorkGroup, len(groups))
	for index, group := range groups {
		views[index] = groupView(group)
	}
	writeJSON(w, s.logger, http.StatusOK, struct {
		Groups []gen.WorkGroup `json:"groups"`
	}{Groups: views})
}

// searchNowMonitored queues a search for an album just monitored (D16); failing to queue one does not
// undo the monitoring, and the hunt still finds the album within 15 minutes.
func (s *Server) searchNowMonitored(r *http.Request, id int64) {
	if s.candidateSearcher == nil {
		return
	}
	detail, err := s.workDetail.GetWorkDetail(r.Context(), id)
	if err != nil || len(detail.CategoryIDs) == 0 {
		return
	}
	if _, err := s.candidateSearcher.SearchCategory(r.Context(), detail.CategoryIDs[0], []int64{id}); err != nil {
		s.logger.Warn("search after monitoring", "work_id", id, "error", err)
	}
}

// SetTrackWanted wants (or stops wanting) one track on its own, independent
// of the album -- distinct from SetPartMonitored, which only resizes the
// album's own required_count (todo 4.4).
func (s *Server) SetTrackWanted(w http.ResponseWriter, r *http.Request, id, partID int64) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.workDetail == nil || s.worksMonitor == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable,
			"Unavailable", "monitoring is not available")
		return
	}

	var body gen.SetTrackWantedJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") {
		return
	}

	// Monitoring decides what is searched and downloaded: request, as search itself (2026-09-28).
	if !s.workPermitted(w, r, access, id, actionLevels[actionSetMonitored]) {
		return
	}

	wanted, err := s.worksMonitor.SetTrackWanted(r.Context(), id, partID, body.Wanted)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such part")
			return
		}
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, buildWantedView(wanted))
}

// BulkSetWorkMonitored is SetWorkMonitored over a selection query (section 21.7); visibility is resolved from the caller's access first, like ListWorks.
func (s *Server) BulkSetWorkMonitored(w http.ResponseWriter, r *http.Request) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.worksMonitor == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable,
			"Unavailable", "monitoring is not available")
		return
	}

	var body gen.BulkSetWorkMonitoredJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") {
		return
	}

	if !bulkSelectionNamed(body) {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request",
			"the selection is empty: give ids, a category_id, filters or whole_library")
		return
	}

	// Monitoring decides what is searched, as for one work; a preview only reads.
	permission := actionLevels[actionSetMonitored]
	if derefOr(body.Preview, false) {
		permission = settings.PermissionRead
	}
	rootFolderIDs, categoryIDs, err := s.sectionVisibility(access, body.CategoryId, derefOr(body.WholeLibrary, false), body.SectionId, permission)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}

	selection := BulkSelection{
		RootFolderIDs: rootFolderIDs, CategoryIDs: categoryIDs, IDs: derefOr(body.Ids, nil), ExcludedIDs: derefOr(body.ExcludedIds, nil),
		Fresh: derefOr(body.Fresh, false), Wanted: derefOr(body.Wanted, false), CutoffUnmet: derefOr(body.CutoffUnmet, false),
		Where: derefOr(body.Where, ""), AboveRating: derefOr(body.AboveRating, false), OwnProfile: derefOr(body.OwnProfile, false), MediaType: derefOr(body.MediaType, ""),
		PersonID: derefOr(body.PersonId, 0), FavoriteUserID: favoriteViewer(body.Favorite, access),
	}
	selection.Watched, selection.WatchPairs = s.watchFilterOf(r.Context(), access, enumString(body.Watched))
	if selection.TagIDs, selection.ExcludedTagIDs, err = parseTagChips(derefOr(body.Tags, "")); err != nil {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "tags must be tag ids, a negative one to leave out")
		return
	}
	ctx, operation := r.Context(), (*jobs.Operation)(nil)
	if !derefOr(body.Preview, false) {
		ctx, operation = s.running.Begin(ctx, "Monitoring the selection", access.UserID())
		defer operation.End()
	}
	outcome, err := s.worksMonitor.BulkSetMonitored(ctx, selection, body.Monitored, derefOr(body.Preview, false))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	changed, omitted := outcome.Changed, len(outcome.Changed) > MaxUndoIDs
	if omitted || changed == nil {
		changed = []int64{}
	}
	result := gen.BulkMonitorResult{Count: outcome.Matched, ChangedIds: changed, ChangedIdsOmitted: omitted}
	if operation.Stopped() {
		result.Stopped = new(true)
	}
	writeJSON(w, s.logger, http.StatusOK, result)
}

// MaxUndoIDs caps the changed ids one bulk monitor answers with; above it no Undo is offered.
const MaxUndoIDs = 5000

// BulkMonitorOutcome is what a bulk monitor matched and which works it really changed.
type BulkMonitorOutcome struct {
	Matched int64
	Changed []int64
}

// bulkSelectionNamed refuses a body that selects nothing: without it an empty selection means every visible work.
func bulkSelectionNamed(body gen.BulkSetWorkMonitoredJSONRequestBody) bool {
	return len(derefOr(body.Ids, nil)) > 0 || body.CategoryId != nil || derefOr(body.WholeLibrary, false) ||
		derefOr(body.Fresh, false) || derefOr(body.Wanted, false) || derefOr(body.CutoffUnmet, false) ||
		derefOr(body.AboveRating, false) || derefOr(body.OwnProfile, false) || derefOr(body.Favorite, false) || body.Watched != nil || derefOr(body.Where, "") != "" ||
		derefOr(body.Tags, "") != "" || derefOr(body.MediaType, "") != "" || body.SectionId != nil || derefOr(body.PersonId, 0) != 0
}

// workVisible runs GetWork's ADR-27 check and writes 404 (Invariant 37) so no mutation reaches a work the caller cannot read.
func (s *Server) workVisible(w http.ResponseWriter, r *http.Request, access authz.Access, id int64) bool {
	return s.workPermitted(w, r, access, id, settings.PermissionRead)
}

// workPermitted is workVisible for an action needing more than read: a work the caller can read
// but not act on answers 403, one they cannot read 404. The work's libraries decide, not the login.
// blockedTagIDs are the tags an administrator keeps this account from.
func blockedTagIDs(access authz.Access) []int64 {
	if access.Snapshot() == nil {
		return nil
	}
	tags := access.Snapshot().UserBlockedTags(access.UserID())
	ids := make([]int64, len(tags))
	for index, tag := range tags {
		ids[index] = tag.TagID
	}
	return ids
}

// ViewerAge is an account's age limit: works above MaxAge are held from it, and unrated ones unless a library of the
// kids kind (KidsCategoryIDs) holds them.
type ViewerAge struct {
	MaxAge          int64
	KidsCategoryIDs []int64
}

// viewerAgeOf is the account's age limit, nil for an account with none.
func viewerAgeOf(access authz.Access) *ViewerAge {
	snapshot := access.Snapshot()
	if snapshot == nil {
		return nil
	}
	user, found := snapshot.User(access.UserID())
	if !found || user.Limits.MaxAge == nil {
		return nil
	}
	limit := &ViewerAge{MaxAge: *user.Limits.MaxAge}
	for _, category := range snapshot.Categories() {
		if category.Kind == kidsKind {
			limit.KidsCategoryIDs = append(limit.KidsCategoryIDs, category.ID)
		}
	}
	return limit
}

// kidsKind is the library kind every media type that has one names for children's content.
const kidsKind = "kids"

// viewerRestricted says something keeps works from the account: a blocked tag or an age limit.
func viewerRestricted(access authz.Access) bool {
	return len(blockedTagIDs(access)) > 0 || viewerAgeOf(access) != nil
}

// keptWorks answers which of the works the account may not see: those carrying a tag the account is blocked from or held
// back by its age limit. It reads once per restriction however many works are asked about; a failed read hides them all.
func (s *Server) keptWorks(ctx context.Context, access authz.Access, workIDs []int64) map[int64]bool {
	kept := map[int64]bool{}
	if !viewerRestricted(access) || len(workIDs) == 0 {
		return kept
	}
	hideAll := func() map[int64]bool {
		for _, id := range workIDs {
			kept[id] = true
		}
		return kept
	}
	if s.workEditor == nil {
		return hideAll()
	}
	if tags := blockedTagIDs(access); len(tags) > 0 {
		carrying, err := s.workEditor.WorksCarryingAnyTag(ctx, workIDs, tags)
		if err != nil {
			return hideAll()
		}
		maps.Copy(kept, carrying)
	}
	if limit := viewerAgeOf(access); limit != nil {
		held, err := s.workEditor.WorksHeldFromViewer(ctx, workIDs, *limit)
		if err != nil {
			return hideAll()
		}
		maps.Copy(kept, held)
	}
	return kept
}

// keptFromWork says the account may not see one work.
func (s *Server) keptFromWork(ctx context.Context, access authz.Access, workID int64) bool {
	return s.keptWorks(ctx, access, []int64{workID})[workID]
}

// onlyViewable is the one viewer-work filter every surface that lists works goes through: it drops the items whose work
// the account is kept from, with one batch read for the whole list.
func onlyViewable[T any](ctx context.Context, s *Server, access authz.Access, items []T, workID func(T) int64) []T {
	if !viewerRestricted(access) {
		return items
	}
	ids := make([]int64, 0, len(items))
	for _, item := range items {
		if id := workID(item); id != 0 {
			ids = append(ids, id)
		}
	}
	hidden := s.keptWorks(ctx, access, ids)
	kept := make([]T, 0, len(items))
	for _, item := range items {
		if id := workID(item); id == 0 || !hidden[id] {
			kept = append(kept, item)
		}
	}
	return kept
}

func (s *Server) workPermitted(
	w http.ResponseWriter, r *http.Request, access authz.Access, id int64, required settings.Permission,
) bool {
	row, err := s.workDetail.GetWorkDetail(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such work")
		return false
	}
	if err != nil {
		writeError(w, s.logger, err)
		return false
	}
	rootFolderIDs, categoryIDs := s.visibleAt(access, settings.PermissionRead)
	if !workDetailVisible(rootFolderIDs, categoryIDs, row) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such work")
		return false
	}
	if s.keptFromWork(r.Context(), access, id) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such work")
		return false
	}
	if required == settings.PermissionRead {
		return true
	}
	rootFolderIDs, categoryIDs = s.visibleAt(access, required)
	if !workDetailVisible(rootFolderIDs, categoryIDs, row) {
		writeError(w, s.logger, fmt.Errorf("%w: work %d needs %s", authz.ErrInsufficientPermission, id, required))
		return false
	}
	return true
}

func buildWantedView(row WantedRow) gen.Wanted {
	view := gen.Wanted{
		Id: row.ID, Monitored: row.Monitored, RequiredCount: row.RequiredCount,
		PresentCount: row.PresentCount, State: gen.WantedState(row.State),
	}
	if row.LastSearchedAt > 0 {
		view.LastSearchedAt = &row.LastSearchedAt
	}
	if row.NextSearchAt > 0 {
		view.NextSearchAt = &row.NextSearchAt
	}
	if row.AutomaticSearch != "" {
		why := gen.WantedAutomaticSearch(row.AutomaticSearch)
		view.AutomaticSearch = &why
	}
	return view
}

// workDetailVisible: visible if the root-folder half or the category half matches; subscription-discovered works have no root yet.
func workDetailVisible(rootFolderIDs, categoryIDs []int64, row WorkDetailRow) bool {
	return sharesAnID(rootFolderIDs, row.RootFolderIDs) || sharesAnID(categoryIDs, row.CategoryIDs)
}

// sharesAnID reports whether a and b have any element in common.
func sharesAnID(a, b []int64) bool {
	seen := make(map[int64]struct{}, len(a))
	for _, id := range a {
		seen[id] = struct{}{}
	}
	for _, id := range b {
		if _, ok := seen[id]; ok {
			return true
		}
	}
	return false
}

func buildWorkDetailView(row WorkDetailRow) gen.WorkDetail {
	view := gen.WorkDetail{
		Id: row.ID, MediaType: row.MediaType, Title: row.Title, SortTitle: row.SortTitle,
		Year: yearOf(row.Year), RuntimeMs: row.RuntimeMs, Language: row.Language,
		Description: row.Description, OnDisk: row.OnDisk, LibraryIds: &row.CategoryIDs,
		AddedAt: row.AddedAt, UpdatedAt: row.UpdatedAt,
		ExternalIds: buildExternalIDViews(row.ExternalIDs),
		Editions:    buildEditionViews(row.Editions),
		PartCount:   row.PartCount,
		Credits:     buildCreditViews(row.Credits),
		Genres:      row.Genres,
		Provisional: boolPtr(row.Provisional),
	}
	if len(row.Tags) > 0 {
		tags := make([]gen.TagRef, len(row.Tags))
		for i, tag := range row.Tags {
			tags[i] = gen.TagRef{Id: tag.ID, Name: tag.Name}
		}
		view.Tags = &tags
	}
	if row.Rating != "" || row.AboveLimit {
		view.Rating = &struct {
			AboveLimit bool   `json:"above_limit"`
			Age        int64  `json:"age"`
			Text       string `json:"text"`
		}{AboveLimit: row.AboveLimit, Age: row.RatingAge, Text: row.Rating}
	}
	if len(row.Scores) > 0 {
		scores := make([]gen.WorkScore, len(row.Scores))
		for i, score := range row.Scores {
			scores[i] = gen.WorkScore{Provider: score.Provider, Score: score.Score, Votes: score.Votes}
		}
		view.Scores = &scores
	}
	if row.Wanted != nil {
		wanted := buildWantedView(*row.Wanted)
		view.Wanted = &wanted
	}
	if row.LeadID != 0 {
		view.LeadId = &row.LeadID
	}
	facets := row.Facets
	if facets == nil {
		facets = map[string][]string{}
	}
	groups := make([]gen.WorkGroup, len(row.Groups))
	for index, group := range row.Groups {
		groups[index] = groupView(group)
	}
	view.Facets, view.Groups = &facets, &groups
	if len(row.Pictures) > 0 {
		view.Pictures = &row.Pictures
	}
	if len(row.Organisations) > 0 {
		organisations := make([]gen.WorkOrganisation, len(row.Organisations))
		for index, organisation := range row.Organisations {
			organisations[index] = gen.WorkOrganisation{Id: organisation.ID, Name: organisation.Name, Role: organisation.Role}
		}
		view.Organisations = &organisations
	}
	if len(row.Files) > 0 {
		files := make([]gen.PartFile, len(row.Files))
		for index, file := range row.Files {
			files[index] = *partFileView(file)
		}
		view.Files = &files
	}
	return view
}

func nonEmptyStrings(values []string) *[]string {
	if len(values) == 0 {
		return nil
	}
	return &values
}

// ListWorkParts answers one page of a work's parts, the work seen as GetWork sees it.
func (s *Server) ListWorkParts(w http.ResponseWriter, r *http.Request, id int64, params gen.ListWorkPartsParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.workDetail == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "the library is not available")
		return
	}
	cursor, err := paginate.DecodeText(derefOr(params.Cursor, ""))
	if err != nil {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", err.Error())
		return
	}
	roots, categories, err := s.workDetail.WorkPlaces(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such work")
		return
	}
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	visibleRoots, visibleCategories, err := s.visibility(access, nil)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if !workDetailVisible(visibleRoots, visibleCategories, WorkDetailRow{RootFolderIDs: roots, CategoryIDs: categories}) ||
		s.keptFromWork(r.Context(), access, id) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such work")
		return
	}
	limit := paginate.ClampLimit(derefOr(params.Limit, 0))
	rows, err := s.workDetail.ListWorkParts(r.Context(), id, derefOr(params.Group, ""), cursor, limit+1)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	page := gen.WorkPartPage{}
	if len(rows) > limit {
		last := rows[limit-1]
		next := paginate.TextCursor{Sort: last.SortKey, ID: last.ID}.Encode()
		page.NextCursor = &next
		rows = rows[:limit]
	}
	page.Items = buildPartViews(rows)
	annotateFileQuality(access, categories, s.ownTarget(r.Context(), access, id), page.Items)
	writeJSON(w, s.logger, http.StatusOK, page)
}

func (s *Server) routeListWorkParts(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "a work id must be a number")
		return
	}
	query := r.URL.Query()
	var params gen.ListWorkPartsParams
	if raw := query.Get("group"); raw != "" {
		params.Group = &raw
	}
	if raw := query.Get("cursor"); raw != "" {
		params.Cursor = &raw
	}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "limit must be a number")
			return
		}
		params.Limit = &limit
	}
	s.ListWorkParts(w, r, id, params)
}

func buildCreditViews(rows []CreditRow) []gen.Credit {
	views := make([]gen.Credit, len(rows))
	for index, row := range rows {
		views[index] = gen.Credit{
			PersonId: row.PersonID, PersonName: row.PersonName, Role: row.Role,
			Character: strPtr(row.Character), ImageUrl: strPtr(row.ImageURL),
		}
	}
	return views
}

func buildExternalIDViews(rows []ExternalIDRow) []gen.ExternalID {
	views := make([]gen.ExternalID, len(rows))
	for index, row := range rows {
		views[index] = gen.ExternalID{Provider: row.Provider, ExternalId: row.ExternalID}
	}
	return views
}

func buildEditionViews(rows []EditionRow) []gen.Edition {
	views := make([]gen.Edition, len(rows))
	for index, row := range rows {
		year := yearOf(row.Year)
		views[index] = gen.Edition{
			Id: row.ID, Kind: row.Kind, Label: row.Label, Year: year,
			Format: row.Format, CatalogueNumber: row.CatalogueNumber, Barcode: row.Barcode,
			RuntimeMs: row.RuntimeMs, IsDefault: row.IsDefault,
			Disambiguation: strPtr(row.Disambiguation), Packaging: strPtr(row.Packaging),
			Language: strPtr(row.Language), Script: strPtr(row.Script),
			ExternalIds: buildExternalIDViews(row.ExternalIDs),
		}
	}
	return views
}

func buildPartViews(rows []PartRow) []gen.WorkPart {
	views := make([]gen.WorkPart, len(rows))
	for index, row := range rows {
		views[index] = gen.WorkPart{
			Id: row.ID, MediaRef: row.MediaRef, SortKey: row.SortKey, Title: row.Title,
			RuntimeMs: row.RuntimeMs, Date: row.Date, Monitored: row.Monitored,
			MediumTitle: strPtr(row.MediumTitle), ArtistCredit: strPtr(row.ArtistCredit),
			ExternalIds: buildExternalIDViews(row.ExternalIDs),
		}
		if row.Wanted != nil {
			wanted := buildWantedView(*row.Wanted)
			views[index].Wanted = &wanted
		}
		if row.File != nil {
			views[index].File = partFileView(*row.File)
		}
		if !row.AvailableAt.IsZero() {
			views[index].AvailableAt = &row.AvailableAt
		}
		if row.Rating > 0 {
			views[index].Rating = &row.Rating
			if row.Votes > 0 {
				views[index].Votes = &row.Votes
			}
		}
		if row.AvailableBasis != "" {
			views[index].AvailableBasis = &row.AvailableBasis
			confidence := gen.WorkPartAvailableConfidence(row.AvailableConfidence)
			views[index].AvailableConfidence = &confidence
			hours := int64(row.AvailableGrace / time.Hour)
			views[index].OutGraceHours = &hours
		}
		if row.InEdition != nil {
			views[index].InEdition = &gen.PartEdition{WorkId: row.InEdition.WorkID, Title: row.InEdition.Title}
		}
		views[index].Section, views[index].Number = strPtr(row.Section), strPtr(row.Number)
		if len(row.AltNumbers) > 0 {
			views[index].AltNumbers = &row.AltNumbers
		}
		if len(row.Credits) > 0 {
			credits := buildCreditViews(row.Credits)
			views[index].Credits = &credits
		}
	}
	return views
}

// partFileView is one part's file as the API shows it; a measure the probe did not take is absent.
func partFileView(file PartFileRow) *gen.PartFile {
	view := &gen.PartFile{
		MediaObjectId: file.MediaObjectID, AudioCodec: strPtr(file.AudioCodec),
		VideoCodec: strPtr(file.VideoCodec), Container: strPtr(file.Container),
		BitrateKbps: file.BitrateKbps, Lossless: file.Lossless,
		Extension: strPtr(file.Extension), Path: strPtr(file.RelPath), Resolution: strPtr(file.Resolution), Hdr: strPtr(file.HDR),
		AudioChannels: strPtr(file.AudioChannels), AudioLanguages: nonEmptyStrings(file.AudioLanguages),
		Subtitles: nonEmptyStrings(file.Subtitles),
	}
	if file.SizeBytes > 0 {
		view.SizeBytes = &file.SizeBytes
	}
	if file.VideoBitrateKbps > 0 {
		view.VideoBitrateKbps = &file.VideoBitrateKbps
	}
	if file.FrameRate > 0 {
		rate := float32(file.FrameRate)
		view.FrameRate = &rate
	}
	if file.CRF > 0 {
		crf := float32(file.CRF)
		view.Crf = &crf
	}
	if file.PageCount > 0 {
		view.Pages = &file.PageCount
		view.PageShort, view.PageLong = &file.PageShort, &file.PageLong
		view.ImageFormat = strPtr(file.ImageFormat)
	}
	if file.ReleaseGroup != "" {
		view.ReleaseGroup = &file.ReleaseGroup
	}
	if file.ColourDepth > 0 {
		view.ColourDepth = &file.ColourDepth
	}
	if file.ChapterCount >= 0 {
		view.ChapterCount = &file.ChapterCount
	}
	if file.HeightPx > 0 {
		view.Height = &file.HeightPx
	}
	if file.DurationMs > 0 {
		view.DurationMs = &file.DurationMs
	}
	return view
}

// RemoveWork stops wanting an album (revision 7.3). Administrator only, and
// deliberately a POST rather than a DELETE: the files stay, and so does the
// album itself when any of them are still in the library.
func (s *Server) RemoveWork(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.worksMonitor == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable,
			"Unavailable", "works are not available")
		return
	}
	// An absent body means "stop wanting it, keep the files" -- what this
	// endpoint has always done, so an old caller is unchanged.
	var body struct {
		DeleteFiles     bool `json:"delete_files"`
		Exclude         bool `json:"exclude"`
		CancelDownloads bool `json:"cancel_downloads"`
	}
	if r.Body != nil {
		if err := decodeOptionalJSONBody(w, r, &body, maxSetupBody); err != nil {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "the request body must be valid JSON")
			return
		}
	}

	// Before the removal: a download still running would import into the title once it is gone and add it back.
	if body.CancelDownloads && s.queue != nil {
		if err := s.cancelDownloadsOf(r.Context(), id); err != nil {
			writeError(w, s.logger, err)
			return
		}
	}
	result, err := s.worksMonitor.RemoveWork(r.Context(), id, body.DeleteFiles, body.Exclude)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such work")
			return
		}
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, gen.RemoveWorkResult{
		WorkDeleted: result.WorkDeleted, FilesKept: result.FilesKept,
		FilesRecycled: &result.FilesRecycled,
	})
}

// RemovePart stops wanting one track, RemoveWork's shape one level down.
func (s *Server) RemovePart(w http.ResponseWriter, r *http.Request, id, partID int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.worksMonitor == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable,
			"Unavailable", "works are not available")
		return
	}
	// An absent body keeps the file, matching RemoveWork.
	var body gen.RemovePartJSONRequestBody
	if r.Body != nil {
		if err := decodeOptionalJSONBody(w, r, &body, maxSetupBody); err != nil {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "the request body must be valid JSON")
			return
		}
	}
	deleteFiles := body.DeleteFiles != nil && *body.DeleteFiles

	result, err := s.worksMonitor.RemovePart(r.Context(), id, partID, deleteFiles)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such track")
			return
		}
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, gen.RemovePartResult{FilesRecycled: result.FilesRecycled})
}

// decodeOptionalJSONBody permits an empty body while requiring any supplied body to contain
// exactly one JSON value. A second decode also forces the byte limit across trailing whitespace.
func decodeOptionalJSONBody(w http.ResponseWriter, r *http.Request, into any, limit int64) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	if err := decoder.Decode(into); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func groupView(group GroupRow) gen.WorkGroup {
	view := gen.WorkGroup{
		Ref: group.Ref, Label: group.Label, DesiredItemId: group.Wanted.ID, Monitored: group.Wanted.Monitored,
		PresentCount: group.Wanted.PresentCount, RequiredCount: group.Wanted.RequiredCount,
		State: gen.WorkGroupState(group.Wanted.State),
	}
	if group.Wanted.LastSearchedAt != 0 {
		at := time.Unix(group.Wanted.LastSearchedAt, 0).UTC()
		view.LastSearchedAt = &at
	}
	if group.Wanted.AvailableFrom != 0 {
		at := time.Unix(group.Wanted.AvailableFrom, 0).UTC()
		view.NextOut = &at
	}
	return view
}

// ScoreRow is one provider's rating of a work on a 0..10 scale.
type ScoreRow struct {
	Provider string
	Score    float64
	Votes    int64
}

// TagRef is one tag of a work: its id, which filters a library's list, and its name.
type TagRef struct {
	ID   int64
	Name string
}

func (s *Server) routeGetWorkFileDetails(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(w, s, r, "id", "a work id must be a number")
	if err != nil {
		return
	}
	s.GetWorkFileDetails(w, r, id)
}

// GetWorkFileDetails answers every path of a work's files, how each was placed (hardlink, reflink, copy) and how many
// other files may duplicate it; the work is visible to the caller as GetWork has it.
func (s *Server) GetWorkFileDetails(w http.ResponseWriter, r *http.Request, id int64) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.workDetail == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "the library is not available")
		return
	}
	roots, categories, err := s.workDetail.WorkPlaces(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such work")
		return
	}
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	visibleRoots, visibleCategories, err := s.visibility(access, nil)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if !workDetailVisible(visibleRoots, visibleCategories, WorkDetailRow{RootFolderIDs: roots, CategoryIDs: categories}) ||
		s.keptFromWork(r.Context(), access, id) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such work")
		return
	}
	details, err := s.workDetail.WorkFileDetails(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	rootPath := map[int64]string{}
	for _, folder := range s.auth.Settings.Snapshot().RootFolders() {
		rootPath[folder.ID] = folder.Path
	}
	files := make([]gen.WorkFileDetail, len(details))
	for index, detail := range details {
		paths := make([]gen.WorkFilePath, len(detail.Paths))
		for at, place := range detail.Paths {
			paths[at] = gen.WorkFilePath{Path: path.Join(rootPath[place.RootFolderID], place.RelPath), LinkKind: place.LinkKind, Primary: place.Primary}
		}
		files[index] = gen.WorkFileDetail{MediaObjectId: detail.MediaObjectID, Paths: paths, SameBytes: int64(detail.SameBytes), SamePicture: int64(detail.SamePicture)}
	}
	writeJSON(w, s.logger, http.StatusOK, gen.WorkFileDetails{Files: files})
}

// cancelDownloadsOf takes every download of a work out of its client, without blocklisting the release.
func (s *Server) cancelDownloadsOf(ctx context.Context, workID int64) error {
	snapshot, err := s.queue.List(ctx, nil)
	if err != nil {
		return err
	}
	for _, row := range snapshot.Rows {
		if row.WorkID == nil || *row.WorkID != workID {
			continue
		}
		if err := s.queue.Remove(ctx, row.ID, false); err != nil && !errors.Is(err, ErrQueueItemNotRemovable) {
			return err
		}
	}
	return nil
}
