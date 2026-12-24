package apiserver

import (
	"context"
	"net/http"
	"slices"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
)

// RetagRelease is one release of an album that its files can be retagged to.
type RetagRelease struct {
	MBID, Title, Disambiguation, Status, Date, Country, Label, CatalogueNumber, Barcode string
	Discs, Tracks                                                                       int
}

// RetagChange is one tag a retag would change.
type RetagChange struct{ Field, Before, After string }

// RetagFile is what a retag would do to one file.
type RetagFile struct {
	MediaObjectID, RootFolderID int64
	RelPath, Skip, Token        string
	Changes                     []RetagChange
}

// RetagChoice is one previewed file the user wants written.
type RetagChoice struct {
	MediaObjectID, RootFolderID int64
	Token                       string
}

// Retag moves an album's files to another of its releases, preview first.
type Retag interface {
	RetagReleases(ctx context.Context, workID int64) ([]RetagRelease, error)
	RetagPreview(ctx context.Context, workID int64, releaseMBID string, rootFolderIDs []int64) ([]RetagFile, error)
	QueueRetag(ctx context.Context, workID int64, releaseMBID string, files []RetagChoice) error
}

// retagAccess is the roots whose files the caller may rewrite, or an answered error.
func (s *Server) retagAccess(w http.ResponseWriter, r *http.Request) ([]int64, bool) {
	roots, ok := s.findingsAccess(w, r, nil, settings.PermissionManage)
	if ok && s.retag == nil {
		s.unavailable(w, "retagging is not available")
		return nil, false
	}
	return roots, ok
}

// ListRetagReleases implements gen.ServerInterface.
func (s *Server) ListRetagReleases(w http.ResponseWriter, r *http.Request, id int64) {
	if _, ok := s.retagAccess(w, r); !ok {
		return
	}
	releases, err := s.retag.RetagReleases(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	out := make([]gen.RetagRelease, len(releases))
	for i, release := range releases {
		out[i] = gen.RetagRelease{
			Mbid: release.MBID, Title: release.Title, Disambiguation: release.Disambiguation, Status: release.Status, Date: release.Date,
			Country: release.Country, Label: release.Label, CatalogueNumber: release.CatalogueNumber, Barcode: release.Barcode,
			Discs: release.Discs, Tracks: release.Tracks,
		}
	}
	writeJSON(w, s.logger, http.StatusOK, out)
}

// PreviewRetag implements gen.ServerInterface.
func (s *Server) PreviewRetag(w http.ResponseWriter, r *http.Request, id int64, params gen.PreviewRetagParams) {
	roots, ok := s.retagAccess(w, r)
	if !ok {
		return
	}
	files, err := s.retag.RetagPreview(r.Context(), id, params.Release, roots)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	out := make([]gen.RetagFile, len(files))
	for i, file := range files {
		out[i] = gen.RetagFile{
			MediaObjectId: file.MediaObjectID, RootFolderId: file.RootFolderID, RelPath: file.RelPath,
			Skip: gen.RetagFileSkip(file.Skip), Token: file.Token,
		}
		out[i].Changes = emptyRetagChanges()
		for _, change := range file.Changes {
			out[i].Changes = append(out[i].Changes, struct {
				After  string `json:"after"`
				Before string `json:"before"`
				Field  string `json:"field"`
			}{After: change.After, Before: change.Before, Field: change.Field})
		}
	}
	writeJSON(w, s.logger, http.StatusOK, out)
}

// RetagWork implements gen.ServerInterface.
func (s *Server) RetagWork(w http.ResponseWriter, r *http.Request, id int64) {
	var body gen.RetagRequest
	if !s.decodeBody(w, r, maxImportBody, &body, "the release and its files are required") {
		return
	}
	if s.refusedInSafeMode(w) {
		return
	}
	roots, ok := s.retagAccess(w, r)
	if !ok {
		return
	}
	var files []RetagChoice
	for _, one := range body.Files {
		if !slices.Contains(roots, one.RootFolderId) {
			s.notFound(w, "no such file")
			return
		}
		files = append(files, RetagChoice{MediaObjectID: one.MediaObjectId, RootFolderID: one.RootFolderId, Token: one.Token})
	}
	if err := s.retag.QueueRetag(r.Context(), id, body.Release, files); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// emptyRetagChanges is a list that reaches the client as [] when nothing changes.
func emptyRetagChanges() []struct {
	After  string `json:"after"`
	Before string `json:"before"`
	Field  string `json:"field"`
} {
	return []struct {
		After  string `json:"after"`
		Before string `json:"before"`
		Field  string `json:"field"`
	}{}
}
