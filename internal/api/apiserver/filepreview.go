package apiserver

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/makearr/Solarr/internal/platform/artwork"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/previewstore"
)

// GetFilePreview serves a video's single frame or thumbnail sheet straight off disk, to whoever may read the file.
func (s *Server) GetFilePreview(w http.ResponseWriter, r *http.Request, _ int64, _ string) {
	s.routeGetFilePreview(w, r)
}

func (s *Server) routeGetFilePreview(w http.ResponseWriter, r *http.Request) {
	kind := chi.URLParam(r, "kind")
	if kind != previewstore.Frame && kind != previewstore.Sheet {
		s.badRequest(w, "a preview is frame or sheet")
		return
	}
	// Any file the caller may read: a document or an audio file simply has no picture (204), like a video not yet previewed.
	file, ok := s.visibleFile(w, r)
	if !ok {
		return
	}
	if !s.sendPreview(w, r, file.MediaObjectID, kind) {
		w.WriteHeader(http.StatusNoContent)
	}
}

// sendPreview sends a file's preview picture of one kind off disk; false when there is none.
func (s *Server) sendPreview(w http.ResponseWriter, r *http.Request, mediaObjectID int64, kind string) bool {
	if s.previewsDir == "" {
		return false
	}
	var target string
	var opened fsx.File
	var err error
	for _, format := range artwork.Preferred() {
		target = previewstore.Path(s.previewsDir, mediaObjectID, kind, format.Ext())
		if opened, err = s.fsys.Open(target); err == nil {
			break
		}
	}
	if err != nil || opened == nil {
		return false
	}
	defer func() { _ = opened.Close() }()
	var modified time.Time
	if info, err := s.fsys.Stat(target); err == nil {
		modified = info.ModTime
	}
	w.Header().Set("Content-Type", artwork.ContentTypeOfPath(target))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, "", modified, opened)
	return true
}
