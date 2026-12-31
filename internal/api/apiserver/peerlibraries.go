package apiserver

import (
	"errors"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/platform/previewstore"
)

// ListFederationLibraries describes the libraries the calling instance's key may read (G12).
func (s *Server) ListFederationLibraries(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.pairedAccess(w, r); !ok {
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	libraries, err := s.federation.Libraries(r.Context(), access.Categories(settings.PermissionRead))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	answer := gen.FederationLibraries{Libraries: []gen.FederationLibrary{}}
	for _, library := range libraries {
		view := gen.FederationLibrary{Id: library.ID, Name: library.Name, MediaType: library.MediaType, WorkCount: library.WorkCount, Roots: []gen.FederationRoot{}}
		for _, root := range library.Roots {
			folder := gen.FederationRoot{RootFolderId: root.RootFolderID, Path: root.Path, Samples: []gen.FederationFileSample{}, Proof: proofView(root.Proof)}
			for _, sample := range root.Samples {
				folder.Samples = append(folder.Samples, gen.FederationFileSample{RelPath: sample.RelPath, SizeBytes: sample.SizeBytes, QuickHash: sample.QuickHash})
			}
			view.Roots = append(view.Roots, folder)
		}
		answer.Libraries = append(answer.Libraries, view)
	}
	writeJSON(w, s.logger, http.StatusOK, answer)
}

// SampleFederationLibrary answers external ids of some works of a library the calling instance may read.
func (s *Server) SampleFederationLibrary(w http.ResponseWriter, r *http.Request, id int64) {
	if _, ok := s.pairedAccess(w, r); !ok {
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if _, err := access.Category(id, settings.PermissionRead); err != nil {
		writeError(w, s.logger, err)
		return
	}
	works, err := s.federation.SampleLibrary(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if works == nil {
		works = []map[string]string{}
	}
	writeJSON(w, s.logger, http.StatusOK, gen.FederationSample{Works: works})
}

// accessiblePeer is an administrator's request about one pairing that exists.
func (s *Server) accessiblePeer(w http.ResponseWriter, r *http.Request, id int64) (Federation, bool) {
	federation, ok := s.peerAccess(w, r)
	if !ok {
		return nil, false
	}
	if _, found := s.auth.Settings.Snapshot().Peer(id); !found {
		s.notFound(w, "no such instance")
		return nil, false
	}
	return federation, true
}

// ListPeerTransfers lists the files on their way from paired instances. Administrator only.
func (s *Server) ListPeerTransfers(w http.ResponseWriter, r *http.Request) {
	federation, ok := s.peerAccess(w, r)
	if !ok {
		return
	}
	transfers, err := federation.Transfers(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	snapshot := s.auth.Settings.Snapshot()
	items := make([]gen.PeerTransfer, 0, len(transfers))
	for _, one := range transfers {
		peer, _ := snapshot.Peer(one.PeerID)
		var reason *gen.PeerTransferReason
		if one.Reason != "" {
			kind := gen.PeerTransferReason(one.Reason)
			reason = &kind
		}
		items = append(items, gen.PeerTransfer{
			Id: one.ID, Peer: peer.Name, WorkId: one.WorkID, Title: one.Title, Artist: one.Artist, File: one.File,
			SizeBytes: one.SizeBytes, ReceivedBytes: one.ReceivedBytes, Importing: one.Importing, Failed: one.Failed, Problem: one.Problem, Reason: reason,
		})
	}
	writeJSON(w, s.logger, http.StatusOK, gen.PeerTransferList{Items: items})
}

// RetryPeerTransfers tries failed files from paired instances again. Administrator only.
func (s *Server) RetryPeerTransfers(w http.ResponseWriter, r *http.Request) {
	federation, ok := s.peerAccess(w, r)
	if !ok {
		return
	}
	var body gen.RetryPeerTransfersJSONRequestBody
	if !s.decodeBody(w, r, maxPeerBody, &body, "expected a JSON object") {
		return
	}
	var id int64
	if body.Id != nil {
		id = *body.Id
	}
	count, err := federation.RetryTransfers(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, gen.PeerTransferRetried{Retried: count})
}

// GetPeerDetail shows a paired instance's folders and libraries and their links. Administrator only.
func (s *Server) GetPeerDetail(w http.ResponseWriter, r *http.Request, id int64) {
	s.writeAccessiblePeerDetail(w, r, id, false)
}

// DetectPeer looks at a paired instance again. Administrator only.
func (s *Server) DetectPeer(w http.ResponseWriter, r *http.Request, id int64) {
	s.writeAccessiblePeerDetail(w, r, id, true)
}

func (s *Server) writeAccessiblePeerDetail(w http.ResponseWriter, r *http.Request, id int64, again bool) {
	federation, ok := s.accessiblePeer(w, r, id)
	if !ok {
		return
	}
	detection, err := federation.Detected(r.Context(), id, again)
	// The stored mappings and links stand without the peer; only its libraries are unknown.
	if err != nil && again {
		s.peerError(w, err)
		return
	}
	paths, err := s.auth.Settings.PeerPaths(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	detail := gen.PeerDetail{Folders: []gen.PeerFolder{}, Libraries: []gen.PeerRemoteLibrary{}}
	if !detection.At.IsZero() {
		detail.DetectedAt = &detection.At
	}
	for _, one := range paths {
		folder := gen.PeerFolder{RootId: one.PeerRootID, Path: one.PeerPath, State: gen.PeerFolderState(one.State), Source: gen.PeerFolderSource(one.Source), Confirmed: one.Confirmed}
		if one.LocalPath != "" {
			folder.LocalPath = &one.LocalPath
		}
		detail.Folders = append(detail.Folders, folder)
	}
	var linked []settings.PeerLibrary
	for _, link := range s.auth.Settings.Snapshot().PeerLibraries() {
		if link.PeerID == id {
			linked = append(linked, link)
		}
	}
	for _, library := range detection.Libraries {
		view := gen.PeerRemoteLibrary{
			Id: library.ID, Name: library.Name, MediaType: library.MediaType, WorkCount: library.WorkCount,
			Links: []gen.PeerLink{}, Suggestions: []gen.PeerSuggestion{},
		}
		for _, suggestion := range library.Suggestions {
			reasons := make([]gen.PeerSuggestionReasons, len(suggestion.Reasons))
			for at, reason := range suggestion.Reasons {
				reasons[at] = gen.PeerSuggestionReasons(reason)
			}
			view.Suggestions = append(view.Suggestions, gen.PeerSuggestion{CategoryId: suggestion.CategoryID, Reasons: reasons})
		}
		for _, link := range linked {
			if link.PeerCategoryID == library.ID {
				view.Links = append(view.Links, s.peerLinkView(link))
			}
		}
		detail.Libraries = append(detail.Libraries, view)
	}
	// A link stays listed while the peer cannot say what its library is called.
	for _, link := range linked {
		if slices.ContainsFunc(detection.Libraries, func(one instancelink.RemoteLibrary) bool { return one.ID == link.PeerCategoryID }) {
			continue
		}
		at := slices.IndexFunc(detail.Libraries, func(one gen.PeerRemoteLibrary) bool { return one.Id == link.PeerCategoryID })
		if at < 0 {
			at = len(detail.Libraries)
			detail.Libraries = append(detail.Libraries, gen.PeerRemoteLibrary{Id: link.PeerCategoryID, Name: link.PeerName, Links: []gen.PeerLink{}, Suggestions: []gen.PeerSuggestion{}})
		}
		detail.Libraries[at].Links = append(detail.Libraries[at].Links, s.peerLinkView(link))
	}
	writeJSON(w, s.logger, http.StatusOK, detail)
}

func (s *Server) peerLinkView(link settings.PeerLibrary) gen.PeerLink {
	view := gen.PeerLink{
		CategoryId: link.CategoryID, Direction: gen.PeerLinkDirection(link.Direction), Files: gen.PeerLinkFiles(link.Files),
		SyncRemovals: link.SyncRemovals, Acquire: gen.PeerLinkAcquire(link.Acquire), SyncWatch: link.SyncWatch,
		SendNew: link.SendNew, AcceptNew: link.AcceptNew, KeepRemovals: link.KeepRemovals,
		Cold: &link.Cold, ColdNext: &link.ColdNext, ColdNewDays: &link.ColdNewDays, ColdWatchedDays: &link.ColdWatchedDays, ColdLimitGb: &link.ColdLimit,
	}
	if counts, found := s.federation.LastSync(instancelink.Pair{PeerID: link.PeerID, CategoryID: link.CategoryID, PeerCategoryID: link.PeerCategoryID}); found {
		view.LastSync = &gen.PeerSync{At: counts.At, Added: counts.Added, Updated: counts.Updated, Removed: counts.Removed,
			Declined: counts.Declined, Ambiguous: counts.Ambiguous, NoIds: counts.NoIDs, Failed: counts.Failed}
	}
	if s.cold != nil && link.Cold {
		if reasons := s.cold.Kept(link); len(reasons) > 0 {
			kept := coldReasons(reasons)
			view.ColdKept = &kept
		}
	}
	return view
}

// accessiblePeerFolder is one folder a detection found on the peer.
func (s *Server) accessiblePeerFolder(w http.ResponseWriter, r *http.Request, id, rootID int64) (settings.PeerPath, bool) {
	if _, ok := s.accessiblePeer(w, r, id); !ok {
		return settings.PeerPath{}, false
	}
	paths, err := s.auth.Settings.PeerPaths(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return settings.PeerPath{}, false
	}
	at := slices.IndexFunc(paths, func(one settings.PeerPath) bool { return one.PeerRootID == rootID })
	if at < 0 {
		s.notFound(w, "no such folder")
		return settings.PeerPath{}, false
	}
	return paths[at], true
}

// SetPeerFolder maps a paired instance's folder by hand, or says it is not shared. Administrator only.
func (s *Server) SetPeerFolder(w http.ResponseWriter, r *http.Request, id, rootID int64) {
	folder, ok := s.accessiblePeerFolder(w, r, id, rootID)
	if !ok {
		return
	}
	var body gen.PeerFolderChange
	if !s.decodeBody(w, r, maxPeerBody, &body, "expected a JSON object with local_path") {
		return
	}
	folder.Source, folder.State, folder.LocalPath, folder.CheckedAt = settings.PeerPathManual, settings.PeerPathDisabled, "", s.wall.Now()
	if body.LocalPath != nil && strings.TrimSpace(*body.LocalPath) != "" {
		local := path.Clean(strings.TrimSpace(*body.LocalPath))
		if info, err := s.fsys.Stat(local); err != nil || !info.IsDir || !path.IsAbs(local) {
			s.badRequest(w, "local_path is not a folder here")
			return
		}
		folder.State, folder.LocalPath = settings.PeerPathShared, local
	}
	folder.Confirmed = false
	if err := s.auth.Settings.SetPeerPath(r.Context(), folder); err != nil {
		writeError(w, s.logger, err)
		return
	}
	// Looked at at once, so that the page says whether the folder is proven; a peer that is away is looked at later.
	if folder.State == settings.PeerPathShared && s.federation != nil {
		if _, err := s.federation.Detected(r.Context(), id, true); err != nil {
			s.logger.Debug("a folder mapped by hand is not checked yet", slog.Any("error", err))
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// ResetPeerFolder leaves a folder to detection again. Administrator only.
func (s *Server) ResetPeerFolder(w http.ResponseWriter, r *http.Request, id, rootID int64) {
	if _, ok := s.accessiblePeerFolder(w, r, id, rootID); !ok {
		return
	}
	if err := s.auth.Settings.ForgetPeerPath(r.Context(), id, rootID); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

var errLinkValue = errors.New("direction is off, pull, serve or both; files none, wanted or all; acquire either, me or peer")

// LinkPeerLibrary links a library here to one of a paired instance's. Administrator only.
func (s *Server) LinkPeerLibrary(w http.ResponseWriter, r *http.Request, id, libraryID int64) {
	federation, ok := s.accessiblePeer(w, r, id)
	if !ok {
		return
	}
	var body gen.PeerLink
	if !s.decodeBody(w, r, maxPeerBody, &body, "expected a link") {
		return
	}
	if !body.Direction.Valid() || !body.Files.Valid() || !body.Acquire.Valid() {
		s.badRequest(w, errLinkValue.Error())
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	category, err := access.Category(body.CategoryId, settings.PermissionManage)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	link := settings.PeerLibrary{
		PeerID: id, CategoryID: body.CategoryId, PeerCategoryID: libraryID,
		Direction: settings.PeerDirection(body.Direction), Files: settings.PeerFiles(body.Files), SyncRemovals: body.SyncRemovals,
		Acquire: settings.PeerAcquire(body.Acquire), SyncWatch: body.SyncWatch,
		SendNew: body.SendNew, AcceptNew: body.AcceptNew, KeepRemovals: body.KeepRemovals,
		Cold: derefOr(body.Cold, false), ColdNext: derefOr(body.ColdNext, 5), ColdNewDays: derefOr(body.ColdNewDays, 30),
		ColdWatchedDays: derefOr(body.ColdWatchedDays, 7), ColdLimit: derefOr(body.ColdLimitGb, 0),
	}
	if min(link.ColdNext, link.ColdNewDays, link.ColdWatchedDays, link.ColdLimit) < 0 {
		s.badRequest(w, "the hot-set rules are 0 or more")
		return
	}
	if link.Cold && (!link.Direction.Pulls() || link.Files == settings.PeerFilesNone) {
		s.badRequest(w, "cold storage needs a link that takes files from the other side")
		return
	}
	detection, err := federation.Detected(r.Context(), id, false)
	if err != nil {
		s.peerError(w, err)
		return
	}
	at := slices.IndexFunc(detection.Libraries, func(one instancelink.RemoteLibrary) bool { return one.ID == libraryID })
	if at < 0 {
		s.notFound(w, "the instance has no such library")
		return
	}
	if detection.Libraries[at].MediaType != category.MediaType {
		s.badRequest(w, "the two libraries hold different media types")
		return
	}
	link.PeerName = detection.Libraries[at].Name
	if err := s.auth.Settings.SetPeerLibrary(r.Context(), link); err != nil {
		writeError(w, s.logger, err)
		return
	}
	// The first pass follows at once; it is also what tells the other side that its changes are read here.
	if link.Direction.Pulls() {
		federation.Notified(id)
	}
	w.WriteHeader(http.StatusNoContent)
}

// UnlinkPeerLibrary ends a link; nothing in either library changes. Administrator only.
func (s *Server) UnlinkPeerLibrary(w http.ResponseWriter, r *http.Request, id, libraryID int64, params gen.UnlinkPeerLibraryParams) {
	if _, ok := s.accessiblePeer(w, r, id); !ok {
		return
	}
	if err := s.auth.Settings.DeletePeerLibrary(r.Context(), id, params.CategoryId, libraryID); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetFederationMetadata answers a paired instance from the metadata cache, where this pairing shares metadata.
func (s *Server) GetFederationMetadata(w http.ResponseWriter, r *http.Request, params gen.GetFederationMetadataParams) {
	peer, ok := s.pairedAccess(w, r)
	if !ok {
		return
	}
	if !peer.ShareMetadata {
		writeProblem(w, s.logger, http.StatusForbidden, TypeForbidden, "Forbidden", "metadata is not shared with this instance")
		return
	}
	answer, found, fetching := s.federation.Answer(r.Context(), params.Kind, params.Id)
	switch {
	case found:
		writeJSON(w, s.logger, http.StatusOK, gen.FederationCachedAnswer{Source: answer.Source, Body: answer.Body, FetchedAt: answer.FetchedAt})
	case fetching:
		w.WriteHeader(http.StatusAccepted)
	default:
		s.notFound(w, "not cached here")
	}
}

// ListFederationMetadata hands a paired instance a page of the kept answers. They name everything looked up here,
// whatever library it was for, so only a key of an administrator reads them.
func (s *Server) ListFederationMetadata(w http.ResponseWriter, r *http.Request, params gen.ListFederationMetadataParams) {
	peer, ok := s.pairedAccess(w, r)
	if !ok {
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if !peer.ShareMetadata || access.Role() != settings.RoleAdmin {
		writeProblem(w, s.logger, http.StatusForbidden, TypeForbidden, "Forbidden", "the kept metadata is not shared with this instance")
		return
	}
	var after instancelink.AnswerPlace
	if params.AfterAt != nil {
		after.FetchedAt = *params.AfterAt
	}
	if params.AfterKind != nil {
		after.Kind = *params.AfterKind
	}
	if params.AfterId != nil {
		after.ID = *params.AfterId
	}
	page, err := s.federation.Kept(r.Context(), after)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	answer := gen.FederationCachedAnswers{Entries: []gen.FederationKeptAnswer{}}
	for _, one := range page {
		answer.Entries = append(answer.Entries, gen.FederationKeptAnswer{Kind: one.Kind, Id: one.ID, Source: one.Source, Body: one.Body, FetchedAt: one.FetchedAt})
	}
	writeJSON(w, s.logger, http.StatusOK, answer)
}

// GetFederationPicture hands a paired instance a picture already kept here; nothing is fetched for it.
func (s *Server) GetFederationPicture(w http.ResponseWriter, r *http.Request, params gen.GetFederationPictureParams) {
	peer, ok := s.pairedAccess(w, r)
	if !ok {
		return
	}
	if !peer.ShareMetadata {
		writeProblem(w, s.logger, http.StatusForbidden, TypeForbidden, "Forbidden", "metadata is not shared with this instance")
		return
	}
	data, found := s.federation.KeptPicture(r.Context(), params.Address)
	if !found {
		s.notFound(w, "no such picture is kept here")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(data)
}

// factsShared is a pairing that may be told file facts.
func (s *Server) factsShared(w http.ResponseWriter, r *http.Request) (authz.Access, bool) {
	peer, ok := s.pairedAccess(w, r)
	if !ok {
		return authz.Access{}, false
	}
	if !peer.ShareFacts {
		writeProblem(w, s.logger, http.StatusForbidden, TypeForbidden, "Forbidden", "file facts are not shared with this instance")
		return authz.Access{}, false
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return authz.Access{}, false
	}
	return access, true
}

// LookupFederationFacts says what was computed of files the caller names by their content, in the libraries its key reads.
func (s *Server) LookupFederationFacts(w http.ResponseWriter, r *http.Request) {
	access, ok := s.factsShared(w, r)
	if !ok {
		return
	}
	var body gen.FederationFactsRequest
	if !s.decodeBody(w, r, maxPeerBody, &body, "expected a JSON object with files") {
		return
	}
	if len(body.Files) > 200 {
		s.badRequest(w, "at most 200 files at once")
		return
	}
	keys := make([]instancelink.FileKey, len(body.Files))
	for at, file := range body.Files {
		keys[at] = instancelink.FileKey{Size: file.Size, QuickHash: file.QuickHash}
	}
	roots, _ := s.visibleAt(access, settings.PermissionRead)
	facts, err := s.federation.Facts(r.Context(), keys, roots)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	answer := gen.FederationFacts{Facts: []gen.FederationFact{}}
	for _, fact := range facts {
		view := gen.FederationFact{Size: fact.Size, QuickHash: fact.QuickHash, MediaObjectId: fact.MediaObjectID,
			StashPhashVersion: fact.StashPhashVersion, FingerprintVersion: fact.FingerprintVersion,
			PreviewVersion: fact.PreviewVersion, HasFrame: fact.HasFrame, HasSheet: fact.HasSheet}
		if fact.StashPhash != nil {
			phash := int64(*fact.StashPhash)
			view.StashPhash = &phash
		}
		if len(fact.Fingerprint) > 0 {
			view.Fingerprint = &fact.Fingerprint
		}
		answer.Facts = append(answer.Facts, view)
	}
	writeJSON(w, s.logger, http.StatusOK, answer)
}

// GetFederationPreview sends a preview picture of a file the calling instance's key may read.
func (s *Server) GetFederationPreview(w http.ResponseWriter, r *http.Request, id int64, kind gen.GetFederationPreviewParamsKind) {
	access, ok := s.factsShared(w, r)
	if !ok {
		return
	}
	if string(kind) != previewstore.Frame && string(kind) != previewstore.Sheet {
		s.badRequest(w, "a preview is frame or sheet")
		return
	}
	file, ok := s.locateFile(w, r, access, id)
	if !ok {
		return
	}
	if !s.sendPreview(w, r, file.MediaObjectID, string(kind)) {
		s.notFound(w, "no such preview")
	}
}

// LookupFederationHave says what this instance has, or is getting, of items the caller wants.
func (s *Server) LookupFederationHave(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.pairedAccess(w, r); !ok {
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	var body gen.FederationHaveRequest
	if !s.decodeBody(w, r, maxPeerBody, &body, "expected a JSON object with items") {
		return
	}
	if len(body.Items) > 50 {
		s.badRequest(w, "at most 50 items at once")
		return
	}
	items := make([]instancelink.Item, len(body.Items))
	for at, item := range body.Items {
		items[at] = instancelink.Item{MediaType: item.MediaType, ExternalIDs: item.ExternalIds, MediaRef: item.MediaRef}
	}
	var readable []int64
	for _, category := range access.Categories(settings.PermissionRead) {
		readable = append(readable, category.ID)
	}
	having, err := s.federation.Having(r.Context(), items, readable)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	answer := gen.FederationHave{Items: make([]gen.FederationHaveItem, len(having))}
	for at, one := range having {
		view := gen.FederationHaveItem{Files: []gen.FederationHeldFile{}, GettingWhole: one.GettingWhole, GettingParts: []string{}}
		view.GettingParts = append(view.GettingParts, one.GettingParts...)
		for _, file := range one.Files {
			parts := append([]string{}, file.Parts...)
			view.Files = append(view.Files, gen.FederationHeldFile{MediaObjectId: file.MediaObjectID, Size: file.Size, QuickHash: file.QuickHash, Parts: parts,
				RootFolderId: file.RootFolderID, RelPath: file.RelPath, AddedAt: file.AddedAt})
		}
		answer.Items[at] = view
	}
	writeJSON(w, s.logger, http.StatusOK, answer)
}

// GetFederationFile sends a file of a library the calling instance's key may read.
func (s *Server) GetFederationFile(w http.ResponseWriter, r *http.Request, id int64) {
	peer, ok := s.pairedAccess(w, r)
	if !ok {
		return
	}
	if !peer.FetchFiles {
		writeProblem(w, s.logger, http.StatusForbidden, TypeForbidden, "Forbidden", "files are not shared with this instance")
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	s.serveLibraryFile(w, r, id, access)
}

// accessibleShared is a paired instance's request about one library its key may read.
func (s *Server) accessibleShared(w http.ResponseWriter, r *http.Request, id int64) bool {
	if _, ok := s.pairedAccess(w, r); !ok {
		return false
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return false
	}
	if _, err := access.Category(id, settings.PermissionRead); err != nil {
		writeError(w, s.logger, err)
		return false
	}
	return true
}

// ListFederationChanges says which works of a library changed after a place in the change log.
func (s *Server) ListFederationChanges(w http.ResponseWriter, r *http.Request, id int64, params gen.ListFederationChangesParams) {
	if !s.accessibleShared(w, r, id) {
		return
	}
	after := int64(0)
	if params.After != nil {
		after = *params.After
	}
	peerID, found := s.callingPeer(r)
	if found {
		s.federation.Pulled(peerID, id)
	}
	send := found && s.linkSays(peerID, id, func(link settings.PeerLibrary) bool { return link.SendNew && link.Direction.Serves() })
	changed, err := s.federation.Changes(r.Context(), id, after)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	answer := gen.FederationChanges{Works: []gen.FederationChange{}}
	for _, one := range changed {
		change := gen.FederationChange{Id: one.ID, Seq: one.Seq}
		if send {
			change.Send = &send
		}
		answer.Works = append(answer.Works, change)
	}
	writeJSON(w, s.logger, http.StatusOK, answer)
}

// callingPeer is the paired instance a federation call comes from.
func (s *Server) callingPeer(r *http.Request) (int64, bool) {
	caller, err := authz.FromContext(r.Context())
	if err != nil {
		return 0, false
	}
	peer, found := s.federation.PeerFor(caller.KeyID(), r.Header.Get(instancelink.HeaderInstance))
	return peer.ID, found
}

// linkSays says some link of a library here to the peer's has it.
func (s *Server) linkSays(peerID, categoryID int64, has func(settings.PeerLibrary) bool) bool {
	return slices.ContainsFunc(s.auth.Settings.Snapshot().PeerLibraries(), func(link settings.PeerLibrary) bool {
		return link.PeerID == peerID && link.CategoryID == categoryID && has(link)
	})
}

// LookupFederationWorks says what is known here of some works of a library.
func (s *Server) LookupFederationWorks(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.accessibleShared(w, r, id) {
		return
	}
	var body gen.FederationWorksRequest
	if !s.decodeBody(w, r, maxPeerBody, &body, "expected a JSON object with ids") {
		return
	}
	if len(body.Ids) > 200 {
		s.badRequest(w, "at most 200 works at once")
		return
	}
	works, err := s.federation.Works(r.Context(), id, body.Ids)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	answer := gen.FederationWorks{Works: []gen.FederationWork{}}
	for _, work := range works {
		view := gen.FederationWork{Files: &work.Files, FilesAt: &work.FilesAt, Id: work.ID, MediaType: work.MediaType, Title: work.Title, Year: work.Year, ExternalIds: work.ExternalIDs,
			Monitored: work.Monitored, Fields: []gen.FederationField{}, Tags: append([]string{}, work.Tags...), Parts: []gen.FederationPart{}}
		for _, part := range work.Parts {
			view.Parts = append(view.Parts, gen.FederationPart{Ref: part.Ref, ExternalIds: part.ExternalIDs, Monitored: part.Monitored})
		}
		for _, field := range work.Fields {
			view.Fields = append(view.Fields, gen.FederationField{Field: field.Field, Provider: field.Provider, Value: field.Value, FetchedAt: field.FetchedAt})
		}
		answer.Works = append(answer.Works, view)
	}
	writeJSON(w, s.logger, http.StatusOK, answer)
}

// ListFederationFollowed says whom this instance follows in a library.
func (s *Server) ListFederationFollowed(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.accessibleShared(w, r, id) {
		return
	}
	people, err := s.federation.Followed(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	answer := gen.FederationFollowed{People: []gen.FederationFollowedPerson{}}
	for _, one := range people {
		answer.People = append(answer.People, gen.FederationFollowedPerson{ExternalIds: one.ExternalIDs})
	}
	writeJSON(w, s.logger, http.StatusOK, answer)
}

// NotifyFederationChange takes a hint that a library of the caller changed.
func (s *Server) NotifyFederationChange(w http.ResponseWriter, r *http.Request, _ int64) {
	peer, ok := s.pairedAccess(w, r)
	if !ok {
		return
	}
	s.federation.Notified(peer.ID)
	w.WriteHeader(http.StatusNoContent)
}

// SyncPeer starts a sync pass now. Administrator only.
func (s *Server) SyncPeer(w http.ResponseWriter, r *http.Request, id int64) {
	federation, ok := s.accessiblePeer(w, r, id)
	if !ok {
		return
	}
	federation.Notified(id)
	w.WriteHeader(http.StatusAccepted)
}

// ListFederationRemovals says what people removed from a library after a place in the log.
func (s *Server) ListFederationRemovals(w http.ResponseWriter, r *http.Request, id int64, params gen.ListFederationRemovalsParams) {
	if !s.accessibleShared(w, r, id) {
		return
	}
	after := int64(0)
	if params.After != nil {
		after = *params.After
	}
	removals, err := s.federation.Removals(r.Context(), id, after)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	peerID, found := s.callingPeer(r)
	keeps := found && s.linkSays(peerID, id, func(link settings.PeerLibrary) bool { return link.KeepRemovals })
	answer := gen.FederationRemovals{Removals: []gen.FederationRemoval{}}
	for _, one := range removals {
		// The place in the log still moves on, so switching this off later takes nothing removed meanwhile.
		if keeps {
			one.ExternalIDs = map[string]string{}
		}
		answer.Removals = append(answer.Removals, gen.FederationRemoval{Seq: one.Seq, ExternalIds: one.ExternalIDs})
	}
	writeJSON(w, s.logger, http.StatusOK, answer)
}

// heldViews is what waits on a person for one peer, only for pairs that still take its removals.
func heldViews(peerID int64, held []instancelink.HeldRemovals, links []settings.PeerLibrary) *[]gen.PeerHeldRemovals {
	var views []gen.PeerHeldRemovals
	for _, one := range held {
		at := slices.IndexFunc(links, func(link settings.PeerLibrary) bool {
			return link.PeerID == one.PeerID && link.CategoryID == one.CategoryID && link.PeerCategoryID == one.PeerCategoryID
		})
		if one.PeerID != peerID || at < 0 || !links[at].SyncRemovals {
			continue
		}
		views = append(views, gen.PeerHeldRemovals{CategoryId: one.CategoryID, LibraryId: one.PeerCategoryID, LibraryName: links[at].PeerName, Works: one.Works})
	}
	if views == nil {
		return nil
	}
	return &views
}

// DecidePeerRemovals removes a held wave of a peer's removals here, or keeps those works. Administrator only.
func (s *Server) DecidePeerRemovals(w http.ResponseWriter, r *http.Request, id, libraryID int64) {
	federation, ok := s.accessiblePeer(w, r, id)
	if !ok {
		return
	}
	var body gen.PeerRemovalsDecision
	if !s.decodeBody(w, r, maxPeerBody, &body, "expected a JSON object with category_id and keep") {
		return
	}
	waited, err := federation.DecideRemovals(r.Context(), instancelink.HeldRemovals{PeerID: id, CategoryID: body.CategoryId, PeerCategoryID: libraryID}, body.Keep)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if !waited {
		s.notFound(w, "nothing waits for this pair")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// accessibleWatch is a pairing that may be told what was watched.
func (s *Server) accessibleWatch(w http.ResponseWriter, r *http.Request) bool {
	peer, ok := s.pairedAccess(w, r)
	if ok && !peer.SyncWatch {
		writeProblem(w, s.logger, http.StatusForbidden, TypeForbidden, "Forbidden", "watch state is not shared with this instance")
		return false
	}
	return ok
}

// ListFederationUsers says who the users here are.
func (s *Server) ListFederationUsers(w http.ResponseWriter, r *http.Request) {
	if !s.accessibleWatch(w, r) {
		return
	}
	answer := gen.FederationUsers{Users: []gen.FederationUser{}}
	for _, one := range s.federation.Users() {
		answer.Users = append(answer.Users, gen.FederationUser{Id: one.ID, Name: one.Name})
	}
	writeJSON(w, s.logger, http.StatusOK, answer)
}

// ListFederationPlayback says what users here played in a library.
func (s *Server) ListFederationPlayback(w http.ResponseWriter, r *http.Request, id int64, params gen.ListFederationPlaybackParams) {
	if !s.accessibleWatch(w, r) || !s.accessibleShared(w, r, id) {
		return
	}
	since, after := int64(0), int64(0)
	if params.Since != nil {
		since = *params.Since
	}
	if params.After != nil {
		after = *params.After
	}
	page, err := s.federation.Watched(r.Context(), id, since, after)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	answer := gen.FederationPlayback{Next: page.Next, Rows: []gen.FederationWatch{}}
	for _, one := range page.Rows {
		answer.Rows = append(answer.Rows, gen.FederationWatch{UserId: one.UserID, ExternalIds: one.ExternalIDs, MediaRef: one.MediaRef, Played: one.Played,
			PlayCount: one.PlayCount, PositionMs: one.PositionMS, DurationMs: one.DurationMS, LastPlayedAt: one.LastPlayedAt, UpdatedAt: one.UpdatedAt})
	}
	writeJSON(w, s.logger, http.StatusOK, answer)
}

// ListPeerUsers shows the other instance's users and whom they stand for here. Administrator only.
func (s *Server) ListPeerUsers(w http.ResponseWriter, r *http.Request, id int64) {
	federation, ok := s.accessiblePeer(w, r, id)
	if !ok {
		return
	}
	accounts, err := federation.Accounts(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	offered, err := federation.OfferedRoles(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	views := []gen.PeerUser{}
	for _, one := range accounts {
		view := gen.PeerUser{PeerUserId: one.PeerUserID, Name: one.PeerUsername, UserId: one.UserID}
		if role := offered[one.PeerUserID]; role != "" {
			view.OfferedRole = new(gen.PeerUserOfferedRole(role))
		}
		views = append(views, view)
	}
	writeJSON(w, s.logger, http.StatusOK, views)
}

// SetPeerUser says who a user of the other instance is here. Administrator only.
func (s *Server) SetPeerUser(w http.ResponseWriter, r *http.Request, id, peerUserID int64) {
	federation, ok := s.accessiblePeer(w, r, id)
	if !ok {
		return
	}
	var body gen.PeerUserChange
	if !s.decodeBody(w, r, maxPeerBody, &body, "expected a JSON object with user_id") {
		return
	}
	if body.UserId != 0 && !slices.ContainsFunc(s.auth.Settings.Snapshot().Users(), func(user settings.User) bool { return user.ID == body.UserId }) {
		s.badRequest(w, "no such user")
		return
	}
	err := federation.SetAccount(r.Context(), id, peerUserID, body.UserId)
	if errors.Is(err, instancelink.ErrNoAccount) {
		s.notFound(w, "no such user of the instance")
		return
	}
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
