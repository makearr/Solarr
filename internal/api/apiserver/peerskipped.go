package apiserver

import (
	"errors"
	"net/http"
	"slices"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

// linkedLibrary answers 404 unless the library here exists and takes something from the peer or gives to it.
func (s *Server) linkedLibrary(w http.ResponseWriter, r *http.Request, peerID, categoryID int64) bool {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return false
	}
	if _, err := access.Category(categoryID, settings.PermissionManage); err != nil {
		writeError(w, s.logger, err)
		return false
	}
	if !slices.ContainsFunc(s.auth.Settings.Snapshot().PeerLibraries(), func(link settings.PeerLibrary) bool {
		return link.PeerID == peerID && link.CategoryID == categoryID
	}) {
		s.notFound(w, "the library is not linked with the instance")
		return false
	}
	return true
}

// ListPeerSkipped lists the peer's titles a library here does not take. Administrator only.
func (s *Server) ListPeerSkipped(w http.ResponseWriter, r *http.Request, id int64, params gen.ListPeerSkippedParams) {
	federation, ok := s.accessiblePeer(w, r, id)
	if !ok || !s.linkedLibrary(w, r, id, params.CategoryId) {
		return
	}
	afterTitle, afterID := "", int64(0)
	if params.AfterTitle != nil {
		afterTitle = *params.AfterTitle
	}
	if params.AfterId != nil {
		afterID = *params.AfterId
	}
	page, err := federation.Skipped(r.Context(), id, params.CategoryId, afterTitle, afterID)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	answer := gen.PeerSkippedPage{
		Titles: []gen.PeerSkippedTitle{}, More: page.More, Declined: page.Declined, Ambiguous: page.Ambiguous, NoIds: page.NoIDs,
		Failed: page.Failed, FilesPending: page.FilesPending,
	}
	for _, one := range page.Titles {
		answer.Titles = append(answer.Titles, gen.PeerSkippedTitle{
			PeerWorkId: one.PeerWorkID, Title: one.Title, Year: one.Year, Reason: gen.PeerSkippedTitleReason(one.Reason), Asked: one.Asked,
		})
	}
	writeJSON(w, s.logger, http.StatusOK, answer)
}

// ComparePeerLibrary lists a linked library's titles by where their files are. Administrator only.
func (s *Server) ComparePeerLibrary(w http.ResponseWriter, r *http.Request, id int64, params gen.ComparePeerLibraryParams) {
	federation, ok := s.accessiblePeer(w, r, id)
	if !ok || !s.linkedLibrary(w, r, id, params.CategoryId) {
		return
	}
	side, afterTitle, afterID := "all", "", int64(0)
	if params.Side != nil {
		side = string(*params.Side)
	}
	switch side {
	case "all", "here", "there", "both":
	default:
		s.badRequest(w, "side is all, here, there or both")
		return
	}
	if params.AfterTitle != nil {
		afterTitle = *params.AfterTitle
	}
	if params.AfterId != nil {
		afterID = *params.AfterId
	}
	page, err := federation.Compare(r.Context(), id, params.CategoryId, side, afterTitle, afterID)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	answer := gen.PeerComparePage{Titles: []gen.PeerComparedTitle{}, More: page.More}
	for _, one := range page.Titles {
		answer.Titles = append(answer.Titles, gen.PeerComparedTitle{WorkId: one.WorkID, Title: one.Title, SortTitle: one.SortTitle, Year: one.Year, Here: one.Here, There: one.There})
	}
	writeJSON(w, s.logger, http.StatusOK, answer)
}

// AddPeerSkippedAgain takes a title removed here over again. Administrator only.
func (s *Server) AddPeerSkippedAgain(w http.ResponseWriter, r *http.Request, id int64) {
	federation, ok := s.accessiblePeer(w, r, id)
	if !ok {
		return
	}
	var body gen.PeerSkippedAgain
	if !s.decodeBody(w, r, maxPeerBody, &body, "expected a JSON object with category_id and peer_work_id") || !s.linkedLibrary(w, r, id, body.CategoryId) {
		return
	}
	err := federation.SkipAgain(r.Context(), id, body.CategoryId, body.PeerWorkId)
	if errors.Is(err, instancelink.ErrNoSkipped) {
		s.notFound(w, "no such title removed here")
		return
	}
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
