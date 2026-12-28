package apiserver

import (
	"cmp"
	"context"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strconv"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/paginate"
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

// duplicateReport is what one library's duplicate scan found, kept so a read never waits for the scan.
type duplicateReport struct {
	Groups         []DuplicateGroupRow
	Total, Pending int64
}

// reclaimable is what giving up every copy but the recommended one of the group would free.
func (g DuplicateGroupRow) reclaimable() int64 {
	var total int64
	for index, copy := range g.Copies {
		if index != g.Keep {
			total += copy.SizeBytes
		}
	}
	return total
}

// cursor names the group's place in a report: what it frees, then its lowest file id, which no other group holds.
func (g DuplicateGroupRow) cursor() paginate.TextCursor {
	var lowest int64
	for _, copy := range g.Copies {
		if lowest == 0 || copy.MediaObjectID < lowest {
			lowest = copy.MediaObjectID
		}
	}
	return paginate.TextCursor{Sort: strconv.FormatInt(g.reclaimable(), 10), ID: lowest}
}

// comparePlaces orders two places of a report: most to free first, then the lower id.
func comparePlaces(a, b paginate.TextCursor) int {
	freed := func(c paginate.TextCursor) int64 {
		value, _ := strconv.ParseInt(c.Sort, 10, 64)
		return value
	}
	return cmp.Or(cmp.Compare(freed(b), freed(a)), cmp.Compare(a.ID, b.ID))
}

// readDuplicates is the scan of one library: its duplicate groups and how far the fingerprint sweep has come.
func (s *Server) readDuplicates(ctx context.Context, id int64) (duplicateReport, error) {
	folders := s.auth.Settings.Snapshot().RootFoldersForCategory(id)
	roots := make([]int64, len(folders))
	for i, folder := range folders {
		roots[i] = folder.ID
	}
	groups, err := s.duplicates.Duplicates(ctx, id, roots, 0)
	if err != nil {
		return duplicateReport{}, err
	}
	slices.SortFunc(groups, func(a, b DuplicateGroupRow) int { return comparePlaces(a.cursor(), b.cursor()) })
	report := duplicateReport{Groups: groups}
	if progress, ok := s.duplicates.(FingerprintProgress); ok {
		if total, pending, err := progress.FingerprintProgress(ctx, roots); err == nil {
			report.Total, report.Pending = total, pending
		}
	}
	s.recordDuplicates(ctx, id, len(groups))
	return report, nil
}

// recordDuplicates keeps the figure tabs and badges show in step with the list just read; best effort.
func (s *Server) recordDuplicates(ctx context.Context, id int64, groups int) {
	if s.filesCounters == nil {
		return
	}
	if err := s.filesCounters.RecordDuplicates(ctx, id, groups); err != nil {
		s.logger.WarnContext(ctx, "record duplicate figure", slog.Int64("category", id), slog.Any("error", err))
	}
}

// withoutResolved drops the groups holding a copy a resolution acted on, so they leave the cached report at once.
func withoutResolved(report *duplicateReport, keepID int64, drops []DuplicateDrop) {
	touched := map[int64]bool{keepID: true}
	for _, drop := range drops {
		touched[drop.MediaObjectID] = true
	}
	report.Groups = slices.DeleteFunc(slices.Clone(report.Groups), func(group DuplicateGroupRow) bool {
		return slices.ContainsFunc(group.Copies, func(row DuplicateCopyRow) bool { return touched[row.MediaObjectID] })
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
		s.unavailable(w, "duplicates are not available")
		return
	}
	after, limit, ok := s.pageRequest(w, params.Cursor, params.Limit)
	if !ok {
		return
	}
	folders := s.auth.Settings.Snapshot().RootFoldersForCategory(id)
	rootPath := make(map[int64]string, len(folders))
	for _, folder := range folders {
		rootPath[folder.ID] = folder.Path
	}
	answer := s.duplicateScans.Get(id, derefOr(params.Refresh, false))
	groups := answer.Value.Groups
	start := 0
	if !after.Zero() {
		start, _ = slices.BinarySearchFunc(groups, after, func(group DuplicateGroupRow, place paginate.TextCursor) int {
			// The group the cursor names was on the page before, so it sorts before the start.
			return cmp.Or(comparePlaces(group.cursor(), place), -1)
		})
	}
	page, next := cutPage(groups[start:min(start+limit+1, len(groups))], limit, DuplicateGroupRow.cursor)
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
		Total            int         `json:"total"`
		NextCursor       *string     `json:"next_cursor,omitempty"`
		FilesTotal       int64       `json:"files_total"`
		FilesPending     int64       `json:"files_pending"`
		Checking         bool        `json:"checking"`
		CheckedAt        *time.Time  `json:"checked_at,omitempty"`
		Groups           []groupView `json:"groups"`
	}{
		Groups: make([]groupView, 0, len(page)), Total: len(groups), NextCursor: next, Checking: answer.Checking,
		FilesTotal: answer.Value.Total, FilesPending: answer.Value.Pending,
	}
	if answer.Has {
		report.CheckedAt = &answer.At
	}
	for _, group := range groups {
		report.ReclaimableBytes += group.reclaimable()
	}
	for _, group := range page {
		view := groupView{Artist: group.Artist, Title: group.Title, KeepReason: group.KeepReason, ReclaimableBytes: group.reclaimable()}
		for index, copy := range group.Copies {
			paths := make([]string, len(copy.Paths))
			for i, one := range copy.Paths {
				paths[i] = path.Join(rootPath[one.RootFolderID], one.RelPath)
			}
			view.Copies = append(view.Copies, copyView{
				MediaObjectID: copy.MediaObjectID, WorkID: copy.WorkID, Album: copy.Album, SizeBytes: copy.SizeBytes,
				DurationMs: copy.DurationMs, BitrateKbps: copy.BitrateKbps, AudioCodec: copy.AudioCodec, Lossless: copy.Lossless,
				Keep: index == group.Keep, Paths: paths,
			})
		}
		report.Groups = append(report.Groups, view)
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
		s.unavailable(w, "duplicates cannot be resolved here")
		return
	}
	var body gen.ResolveCategoryDuplicatesJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "keep and at least one copy to drop are required") {
		return
	}
	keepID, drops, valid := duplicateChoice(body)
	if !valid {
		s.badRequest(w, "at least one copy to drop is required, and merging needs a copy to keep")
		return
	}
	outcome, err := s.duplicateResolver.ResolveDuplicates(r.Context(), id, keepID, drops)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	s.duplicateScans.Edit(func(report *duplicateReport) { withoutResolved(report, keepID, drops) })
	if answer := s.duplicateScans.Get(id, false); answer.Has {
		s.recordDuplicates(r.Context(), id, len(answer.Value.Groups))
	}
	problems := outcome.Problems
	if problems == nil {
		problems = []string{}
	}
	writeJSON(w, s.logger, http.StatusOK, gen.DuplicateResolution{
		Linked: outcome.Linked, Recycled: outcome.Recycled, FreedBytes: outcome.FreedBytes, Problems: problems,
	})
}
