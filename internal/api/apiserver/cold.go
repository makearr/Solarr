package apiserver

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
)

// ColdStorage is the hot set of cold-storage pairs; cmd composes it.
type ColdStorage interface {
	Preview(ctx context.Context, link settings.PeerLibrary) (leave, arrive ColdSet, err error)
	Pinned(ctx context.Context, workID int64) (bool, error)
	SetPinned(ctx context.Context, workID int64, pinned bool) error
}

// ColdSet is what a preview counts, with the first of its titles.
type ColdSet struct {
	Files  int
	Bytes  int64
	Titles []ColdTitle
}

// ColdTitle is one part of a work in a preview.
type ColdTitle struct {
	Title, Ref string
	Size       int64
}

// PreviewColdStorage says what these rules would move. Administrator only.
func (s *Server) PreviewColdStorage(w http.ResponseWriter, r *http.Request, id, libraryID int64, params gen.PreviewColdStorageParams) {
	if _, ok := s.accessiblePeer(w, r, id); !ok {
		return
	}
	if s.cold == nil {
		s.unavailable(w, "cold storage is not available")
		return
	}
	links := s.auth.Settings.Snapshot().PeerLibraries()
	at := slices.IndexFunc(links, func(link settings.PeerLibrary) bool {
		return link.PeerID == id && link.PeerCategoryID == libraryID && link.CategoryID == params.CategoryId
	})
	if at < 0 {
		s.notFound(w, "the libraries are not linked")
		return
	}
	link := links[at]
	link.ColdNext, link.ColdNewDays = derefOr(params.ColdNext, link.ColdNext), derefOr(params.ColdNewDays, link.ColdNewDays)
	link.ColdWatchedDays, link.ColdLimit = derefOr(params.ColdWatchedDays, link.ColdWatchedDays), derefOr(params.ColdLimitGb, link.ColdLimit)
	leave, arrive, err := s.cold.Preview(r.Context(), link)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	view := func(set ColdSet) gen.ColdPreviewSet {
		out := gen.ColdPreviewSet{Files: set.Files, Bytes: set.Bytes, Titles: []gen.ColdPreviewTitle{}}
		for _, one := range set.Titles {
			out.Titles = append(out.Titles, gen.ColdPreviewTitle{Title: cmp.Or(one.Title, "?"), Ref: one.Ref, Size: one.Size})
		}
		return out
	}
	writeJSON(w, s.logger, http.StatusOK, gen.ColdPreview{Leave: view(leave), Arrive: view(arrive)})
}

// GetWorkPin says whether cold storage keeps a work here. Administrator only.
func (s *Server) GetWorkPin(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	on := slices.ContainsFunc(s.auth.Settings.Snapshot().PeerLibraries(), func(link settings.PeerLibrary) bool { return link.Cold })
	view := gen.WorkPin{ColdStorage: on && s.cold != nil}
	if view.ColdStorage {
		pinned, err := s.cold.Pinned(r.Context(), id)
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
		view.Pinned = pinned
	}
	writeJSON(w, s.logger, http.StatusOK, view)
}

// SetWorkPin keeps a work here or lets the rules decide. Administrator only.
func (s *Server) SetWorkPin(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var body gen.WorkPinChange
	if !s.decodeBody(w, r, maxPeerBody, &body, "expected pinned") {
		return
	}
	if s.cold == nil {
		s.unavailable(w, "cold storage is not available")
		return
	}
	err := s.cold.SetPinned(r.Context(), id, body.Pinned)
	if errors.Is(err, sql.ErrNoRows) {
		s.notFound(w, "no such work")
		return
	}
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
