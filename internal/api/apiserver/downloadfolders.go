package apiserver

import (
	"database/sql"
	"errors"
	"net/http"
	"path"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/config"
)

// DownloadFolderChecker inspects a candidate download folder -- read-only,
// unlike RootChecker's own write probe (section 5.1): a download folder is
// never written to by Solarr, only watched.
type DownloadFolderChecker interface {
	// Validate refuses a path that cannot be a download folder at all.
	Validate(path string) error
	// Readable reports whether this process can list the folder's contents.
	Readable(path string) error
}

// ListDownloadFolders answers every configured download folder.
func (s *Server) ListDownloadFolders(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}

	folders, err := s.auth.Settings.DownloadFolders(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	views := make([]gen.DownloadFolder, len(folders))
	for index, folder := range folders {
		views[index] = downloadFolderView(folder)
	}
	writeJSON(w, s.logger, http.StatusOK, views)
}

// AddDownloadFolder probes the path but accepts and flags an unreadable one: reported, never refused, since someone else's client writes there.
func (s *Server) AddDownloadFolder(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}

	var body gen.AddDownloadFolderJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object with a path") {
		return
	}

	readable, reason := true, ""
	if s.downloadRoots != nil {
		if err := s.downloadRoots.Validate(body.Path); err != nil {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "The folder cannot be used", err.Error())
			return
		}
		if err := s.downloadRoots.Readable(body.Path); err != nil {
			readable, reason = false, err.Error()
			s.logger.Warn("download folder is not readable by this process", "path", body.Path, "detail", reason)
		}
	}

	request := settings.DownloadFolderRequest{
		Path: body.Path, Readable: readable, ReadableReason: reason, CategoryID: body.CategoryId,
	}
	// Never watched unless said so: a client's folder often holds other libraries' files.
	if body.Watch != nil {
		request.Watch = *body.Watch
	}
	if body.Label != nil {
		request.Label = *body.Label
	}
	if body.TransferLadder != nil {
		request.TransferLadder = *body.TransferLadder
	}
	request.BestMatch = body.BestMatch != nil && *body.BestMatch
	request.AddUnknown = body.AddUnknown
	if body.Monitor != nil {
		request.Monitor = string(*body.Monitor)
	}

	created, err := s.auth.Settings.CreateDownloadFolder(r.Context(), request)
	if err != nil {
		var problems config.Problems
		if errors.As(err, &problems) {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest,
				"The download folder has problems", problems.Report("the download folder", "Nothing was created."))
			return
		}
		if errors.Is(err, settings.ErrNotFound) {
			s.notFound(w, "no such category")
			return
		}
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusCreated, downloadFolderView(created))
}

// UpdateDownloadFolder changes a folder's label, library hint, watching and transfer order.
func (s *Server) UpdateDownloadFolder(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var body gen.UpdateDownloadFolderJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "the request body could not be read") {
		return
	}
	update := settings.DownloadFolderUpdate{CategoryID: body.CategoryId, Watch: body.Watch, AddUnknown: body.AddUnknown}
	update.BestMatch = body.BestMatch != nil && *body.BestMatch
	if body.Monitor != nil {
		update.Monitor = string(*body.Monitor)
	}
	if body.Label != nil {
		update.Label = *body.Label
	}
	if body.TransferLadder != nil {
		update.TransferLadder = *body.TransferLadder
	}
	updated, err := s.auth.Settings.UpdateDownloadFolder(r.Context(), id, update)
	if err != nil {
		var problems config.Problems
		switch {
		case errors.As(err, &problems):
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest,
				"The download folder has problems", problems.Report("the download folder", "Nothing was changed."))
		case errors.Is(err, sql.ErrNoRows), errors.Is(err, settings.ErrNotFound):
			s.notFound(w, "no such download folder or library")
		default:
			writeError(w, s.logger, err)
		}
		return
	}
	writeJSON(w, s.logger, http.StatusOK, downloadFolderView(updated))
}

// DeleteDownloadFolder stops watching a folder. Administrator only.
func (s *Server) DeleteDownloadFolder(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if err := s.auth.Settings.DeleteDownloadFolder(r.Context(), id); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// maxUnfinishedWalk bounds the look into one entry for a file still being written.
const maxUnfinishedWalk = 2000

// ListDownloadFolderContents reads a folder's own top-level entries live,
// every call -- no cache, no comparison against what is already imported
// (stage 5's own job, not built yet).
func (s *Server) ListDownloadFolderContents(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if s.fsys == nil {
		s.unavailable(w, "download folder contents are not available")
		return
	}

	folder, err := s.auth.Settings.GetDownloadFolder(r.Context(), id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}

	entries, err := s.fsys.ReadDir(folder.Path)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	views := make([]gen.DownloadFolderEntry, len(entries))
	for index, entry := range entries {
		views[index] = gen.DownloadFolderEntry{Name: entry.Name, IsDir: entry.IsDir}
		if held := inspect.UnfinishedIn(s.fsys, path.Join(folder.Path, entry.Name), maxUnfinishedWalk); held != "" {
			views[index].UnfinishedFile = &held
		}
	}
	writeJSON(w, s.logger, http.StatusOK, views)
}

func downloadFolderView(folder settings.DownloadFolder) gen.DownloadFolder {
	view := gen.DownloadFolder{
		Id: folder.ID, Path: folder.Path, CategoryId: folder.CategoryID, Readable: folder.Readable,
		Watch: folder.Watch, AddUnknown: folder.AddUnknown,
	}
	if folder.BestMatch {
		best := true
		view.BestMatch = &best
	}
	if folder.Monitor != "" {
		monitor := gen.ImportFolderMonitor(folder.Monitor)
		view.Monitor = &monitor
	}
	if folder.TransferLadder != nil {
		ladder := folder.TransferLadder
		view.TransferLadder = &ladder
	}
	if folder.Label != "" {
		label := folder.Label
		view.Label = &label
	}
	if folder.ReadableReason != "" {
		reason := folder.ReadableReason
		view.ReadableReason = &reason
	}
	return view
}
