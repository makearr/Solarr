package apiserver

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"path"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
)

// SubtitleTrackRow is one subtitle of a video file: an embedded stream or a sidecar file.
type SubtitleTrackRow struct {
	Sidecar         bool
	FileName        string
	Language        string
	Forced          bool
	HearingImpaired bool
	Format          string
}

// SubtitleFileRow is one video file of a work with its subtitles.
type SubtitleFileRow struct {
	MediaObjectID int64
	RootFolderID  int64
	RelPath       string
	Tracks        []SubtitleTrackRow
}

// SubtitleReader reads the subtitles a work's files have. Optional: without it the subtitle routes answer 503.
type SubtitleReader interface {
	WorkSubtitles(ctx context.Context, workID int64) ([]SubtitleFileRow, error)
}

// visibleWork answers whether the caller may see the work, writing the 404 or 503 itself when not.
func (s *Server) visibleWork(w http.ResponseWriter, r *http.Request, id int64) bool {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return false
	}
	if s.workDetail == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "the library is not available")
		return false
	}
	roots, categories, err := s.workDetail.WorkPlaces(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such work")
		return false
	}
	if err != nil {
		writeError(w, s.logger, err)
		return false
	}
	visibleRoots, visibleCategories, err := s.visibility(access, nil)
	if err != nil {
		writeError(w, s.logger, err)
		return false
	}
	if !workDetailVisible(visibleRoots, visibleCategories, WorkDetailRow{RootFolderIDs: roots, CategoryIDs: categories}) || s.keptFromWork(r.Context(), access, id) {
		writeProblem(w, s.logger, http.StatusNotFound, TypeNotFound, "Not found", "no such work")
		return false
	}
	return true
}

func (s *Server) routeGetWorkSubtitles(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(w, s, r, "id", "a work id must be a number")
	if err != nil {
		return
	}
	s.GetWorkSubtitles(w, r, id)
}

// GetWorkSubtitles answers the subtitles of each of a work's video files, embedded and beside the file.
func (s *Server) GetWorkSubtitles(w http.ResponseWriter, r *http.Request, id int64) {
	if s.subtitles == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "subtitles are not available")
		return
	}
	if !s.visibleWork(w, r, id) {
		return
	}
	rows, err := s.subtitles.WorkSubtitles(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	rootPath := map[int64]string{}
	for _, folder := range s.auth.Settings.Snapshot().RootFolders() {
		rootPath[folder.ID] = folder.Path
	}
	files := make([]gen.FileSubtitles, len(rows))
	for index, row := range rows {
		tracks := make([]gen.SubtitleTrack, len(row.Tracks))
		for at, track := range row.Tracks {
			source := gen.SubtitleTrackSourceEmbedded
			if track.Sidecar {
				source = gen.SubtitleTrackSourceSidecar
			}
			tracks[at] = gen.SubtitleTrack{
				Source: source, FileName: nonEmpty(track.FileName), Language: nonEmpty(track.Language),
				Forced: track.Forced, HearingImpaired: track.HearingImpaired, Format: nonEmpty(track.Format),
			}
		}
		files[index] = gen.FileSubtitles{MediaObjectId: row.MediaObjectID, Path: path.Join(rootPath[row.RootFolderID], row.RelPath), Tracks: tracks}
	}
	writeJSON(w, s.logger, http.StatusOK, gen.WorkSubtitles{Files: files})
}
