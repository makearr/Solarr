package apiserver

import (
	"context"
	"net/http"
	"path"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
)

// DuplicateGroupRow is one track a library holds more than once and which copy to keep.
type DuplicateGroupRow struct {
	Artist, Title string
	Copies        []DuplicateCopyRow
	// Keep indexes Copies; KeepReason says why that one.
	Keep       int
	KeepReason string
}

// DuplicateCopyRow is one stored file of the track.
type DuplicateCopyRow struct {
	MediaObjectID, WorkID int64
	Album                 string
	SizeBytes, DurationMs int64
	BitrateKbps           int64
	AudioCodec            string
	Lossless              bool
	Paths                 []DuplicatePathRow
}

// DuplicatePathRow is one path of a copy.
type DuplicatePathRow struct {
	RootFolderID int64
	RelPath      string
}

// DuplicateReader finds the tracks a library holds more than once.
type DuplicateReader interface {
	Duplicates(ctx context.Context, categoryID int64, rootFolderIDs []int64, limit int) ([]DuplicateGroupRow, error)
}

// DuplicateDrop is one copy to give up, and how: "link" turns each of its paths into a link to the kept copy, so the
// folders it was in stay complete; "recycle" moves it to the recycle bin.
type DuplicateDrop struct {
	MediaObjectID int64
	Action        string
}

// DuplicateOutcome is what a resolution did.
type DuplicateOutcome struct {
	Linked, Recycled int
	FreedBytes       int64
	// Problems say, one line each, what was left alone and why.
	Problems []string
}

// DuplicateResolver acts on a group of copies: keeps one and gives up the rest.
type DuplicateResolver interface {
	ResolveDuplicates(ctx context.Context, categoryID, keepMediaObjectID int64, drops []DuplicateDrop) (DuplicateOutcome, error)
	// ResolveDuplicatesEverywhere is the same across every library; a link needs both copies in one library.
	ResolveDuplicatesEverywhere(ctx context.Context, keepMediaObjectID int64, drops []DuplicateDrop) (DuplicateOutcome, error)
}

// FingerprintProgress is what a DuplicateReader that matches by audio fingerprint may also answer: how many audio files
// the roots hold and how many still wait for the background sweep, so an empty report can say why.
type FingerprintProgress interface {
	FingerprintProgress(ctx context.Context, rootFolderIDs []int64) (total, pending int64, err error)
}

// duplicateGroupLimit bounds one report.
const duplicateGroupLimit = 300

// duplicateReport is what one library's duplicate scan found, kept so a read never waits for the scan.
type duplicateReport struct {
	Groups         []DuplicateGroupRow
	Total, Pending int64
	Limited        bool
}

// readDuplicates is the scan of one library: its duplicate groups and how far the fingerprint sweep has come.
func (s *Server) readDuplicates(ctx context.Context, id int64) (duplicateReport, error) {
	folders := s.auth.Settings.Snapshot().RootFoldersForCategory(id)
	roots := make([]int64, len(folders))
	for i, folder := range folders {
		roots[i] = folder.ID
	}
	groups, err := s.duplicates.Duplicates(ctx, id, roots, duplicateGroupLimit)
	if err != nil {
		return duplicateReport{}, err
	}
	report := duplicateReport{Groups: groups, Limited: len(groups) >= duplicateGroupLimit}
	if progress, ok := s.duplicates.(FingerprintProgress); ok {
		if total, pending, err := progress.FingerprintProgress(ctx, roots); err == nil {
			report.Total, report.Pending = total, pending
		}
	}
	return report, nil
}

// withoutResolved drops the groups holding a copy a resolution acted on, so they leave the cached report at once.
func withoutResolved(report *duplicateReport, keepID int64, drops []DuplicateDrop) {
	touched := map[int64]bool{keepID: true}
	for _, drop := range drops {
		touched[drop.MediaObjectID] = true
	}
	report.Groups = slices.DeleteFunc(slices.Clone(report.Groups), func(group DuplicateGroupRow) bool {
		return slices.ContainsFunc(group.Copies, func(copy DuplicateCopyRow) bool { return touched[copy.MediaObjectID] })
	})
}

// GetCategoryDuplicates answers one library's duplicate tracks from the last scan, which runs in the background when
// missing, old or asked for; a library the caller cannot read is 404.
func (s *Server) GetCategoryDuplicates(w http.ResponseWriter, r *http.Request, id int64, params gen.GetCategoryDuplicatesParams) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if _, err := access.Category(id, settings.PermissionRead); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.duplicates == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "duplicates are not available")
		return
	}
	folders := s.auth.Settings.Snapshot().RootFoldersForCategory(id)
	rootPath := make(map[int64]string, len(folders))
	for _, folder := range folders {
		rootPath[folder.ID] = folder.Path
	}
	answer := s.duplicateScans.Get(id, derefOr(params.Refresh, false))
	groups := answer.Value.Groups
	type copyView struct {
		MediaObjectID int64    `json:"media_object_id"`
		WorkID        int64    `json:"work_id"`
		Album         string   `json:"album"`
		SizeBytes     int64    `json:"size_bytes"`
		DurationMs    int64    `json:"duration_ms"`
		BitrateKbps   int64    `json:"bitrate_kbps"`
		AudioCodec    string   `json:"audio_codec"`
		Lossless      bool     `json:"lossless"`
		Keep          bool     `json:"keep"`
		Paths         []string `json:"paths"`
	}
	type groupView struct {
		Artist           string     `json:"artist"`
		Title            string     `json:"title"`
		KeepReason       string     `json:"keep_reason"`
		ReclaimableBytes int64      `json:"reclaimable_bytes"`
		Copies           []copyView `json:"copies"`
	}
	report := struct {
		ReclaimableBytes int64       `json:"reclaimable_bytes"`
		Limited          bool        `json:"limited"`
		FilesTotal       int64       `json:"files_total"`
		FilesPending     int64       `json:"files_pending"`
		Checking         bool        `json:"checking"`
		CheckedAt        *time.Time  `json:"checked_at,omitempty"`
		Groups           []groupView `json:"groups"`
	}{
		Groups: make([]groupView, 0, len(groups)), Limited: answer.Value.Limited, Checking: answer.Checking,
		FilesTotal: answer.Value.Total, FilesPending: answer.Value.Pending,
	}
	if answer.Has {
		report.CheckedAt = &answer.At
	}
	for _, group := range groups {
		view := groupView{Artist: group.Artist, Title: group.Title, KeepReason: group.KeepReason}
		for index, copy := range group.Copies {
			paths := make([]string, len(copy.Paths))
			for i, one := range copy.Paths {
				paths[i] = path.Join(rootPath[one.RootFolderID], one.RelPath)
			}
			if index != group.Keep {
				view.ReclaimableBytes += copy.SizeBytes
			}
			view.Copies = append(view.Copies, copyView{
				MediaObjectID: copy.MediaObjectID, WorkID: copy.WorkID, Album: copy.Album, SizeBytes: copy.SizeBytes,
				DurationMs: copy.DurationMs, BitrateKbps: copy.BitrateKbps, AudioCodec: copy.AudioCodec, Lossless: copy.Lossless,
				Keep: index == group.Keep, Paths: paths,
			})
		}
		report.Groups = append(report.Groups, view)
		report.ReclaimableBytes += view.ReclaimableBytes
	}
	writeJSON(w, s.logger, http.StatusOK, report)
}

// duplicateChoice reads a resolve request; a request that keeps no copy (keepID 0) may only recycle.
func duplicateChoice(request gen.DuplicateResolveRequest) (keepID int64, drops []DuplicateDrop, valid bool) {
	if request.KeepMediaObjectId != nil {
		keepID = *request.KeepMediaObjectId
	}
	drops = make([]DuplicateDrop, len(request.Drop))
	for i, drop := range request.Drop {
		if keepID == 0 && drop.Action != gen.DuplicateResolveRequestDropActionRecycle {
			return 0, nil, false
		}
		drops[i] = DuplicateDrop{MediaObjectID: drop.MediaObjectId, Action: string(drop.Action)}
	}
	return keepID, drops, len(drops) > 0
}

// ResolveCategoryDuplicates keeps the named copy of a track and links or recycles the others; manage access to the library.
func (s *Server) ResolveCategoryDuplicates(w http.ResponseWriter, r *http.Request, id int64) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if _, err := access.Category(id, settings.PermissionManage); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.duplicateResolver == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "duplicates cannot be resolved here")
		return
	}
	var body gen.ResolveCategoryDuplicatesJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "keep and at least one copy to drop are required") {
		return
	}
	keepID, drops, valid := duplicateChoice(body)
	if !valid {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "at least one copy to drop is required, and merging needs a copy to keep")
		return
	}
	outcome, err := s.duplicateResolver.ResolveDuplicates(r.Context(), id, keepID, drops)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	s.duplicateScans.Edit(func(report *duplicateReport) { withoutResolved(report, keepID, drops) })
	problems := outcome.Problems
	if problems == nil {
		problems = []string{}
	}
	writeJSON(w, s.logger, http.StatusOK, gen.DuplicateResolution{
		Linked: outcome.Linked, Recycled: outcome.Recycled, FreedBytes: outcome.FreedBytes, Problems: problems,
	})
}
