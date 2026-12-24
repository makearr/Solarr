package apiserver

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
)

// RestoreKey says how the secrets stored in a backup can be read here.
type RestoreKey string

const (
	// RestoreKeySame needs nothing.
	RestoreKeySame RestoreKey = "same"
	// RestoreKeyFromBackup puts the backup's key into config.yml.
	RestoreKeyFromBackup RestoreKey = "from_backup"
	// RestoreKeyDifferent leaves stored passwords unreadable.
	RestoreKeyDifferent RestoreKey = "different"
	// RestoreKeyUnknown may leave them unreadable: the backup does not say which key it had.
	RestoreKeyUnknown RestoreKey = "unknown"
)

// RestoreDatabase is one database of an uploaded backup.
type RestoreDatabase struct {
	Name   string
	Schema int
}

// RestorePreview is what checking an upload found.
type RestorePreview struct {
	Version   string
	TakenAt   time.Time
	Databases []RestoreDatabase
	Key       RestoreKey
	Problems  []string
}

// RestoreStatus is where a restore stands.
type RestoreStatus struct {
	Pending       bool
	UploadedBytes int64
	Preview       *RestorePreview
	Last          *RestoreDone
}

// RestoreDone is the newest restore that went through.
type RestoreDone struct {
	At, TakenAt time.Time
	// Kept is the folder holding the replaced databases.
	Kept string
	// SearchHeld says searching still waits for the libraries to be scanned again.
	SearchHeld bool
}

// Restores takes a backup from the web interface and swaps it in at the next start.
type Restores interface {
	// Upload takes one chunk and answers how many bytes are held.
	Upload(ctx context.Context, offset int64, chunk []byte) (int64, error)
	Check(ctx context.Context) (RestorePreview, error)
	Schedule(ctx context.Context, acceptUnreadable bool) error
	Status(ctx context.Context) (RestoreStatus, error)
	Cancel(ctx context.Context) error
	WithoutKey(ctx context.Context) (BackupDownload, error)
}

var (
	// ErrUploadOffset says a chunk does not continue what is held.
	ErrUploadOffset = errors.New("the chunk does not continue the upload")
	// ErrNoUpload says there is nothing to check.
	ErrNoUpload = errors.New("nothing has been uploaded")
	// ErrNotChecked says the upload was not checked, or did not pass.
	ErrNotChecked = errors.New("check the upload first; only one that passes can be restored")
	// ErrRestorePending says a restore already waits for the next start.
	ErrRestorePending = errors.New("a restore is already waiting for the next start; cancel it first")
	// ErrSecretsUnreadable says the restore must be confirmed to lose the stored passwords.
	ErrSecretsUnreadable = errors.New("the stored passwords and keys of this backup cannot be read here; confirm that you will enter them again")
)

// maxRestoreChunk bounds one chunk of an upload.
const maxRestoreChunk = 8 << 20

func (s *Server) restoreAvailable(w http.ResponseWriter) bool {
	if s.restores == nil {
		s.unavailable(w, "restoring is not available")
		return false
	}
	return true
}

func (s *Server) writeRestoreError(w http.ResponseWriter, err error) {
	for _, known := range []error{ErrUploadOffset, ErrNoUpload, ErrNotChecked, ErrRestorePending, ErrSecretsUnreadable} {
		if errors.Is(err, known) {
			writeProblem(w, s.logger, http.StatusConflict, TypeConflict, "The restore cannot go on", known.Error())
			return
		}
	}
	writeError(w, s.logger, err)
}

// UploadRestore takes one chunk of a backup.
func (s *Server) UploadRestore(w http.ResponseWriter, r *http.Request, params gen.UploadRestoreParams) {
	if !s.requireAdministrator(w, r) || !s.restoreAvailable(w) {
		return
	}
	chunk, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRestoreChunk))
	if err != nil || len(chunk) == 0 {
		s.badRequest(w, "a chunk is between 1 byte and 8 MiB")
		return
	}
	held, err := s.restores.Upload(r.Context(), params.Offset, chunk)
	if err != nil {
		s.writeRestoreError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, gen.RestoreUpload{UploadedBytes: held})
}

// CheckRestore unpacks the upload and says what restoring it would do.
func (s *Server) CheckRestore(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) || !s.restoreAvailable(w) {
		return
	}
	// Checking reads every database through, which the server's write timeout does not allow for.
	s.clearWriteDeadline(w)
	preview, err := s.restores.Check(r.Context())
	if err != nil {
		s.writeRestoreError(w, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, restorePreview(preview))
}

// ScheduleRestore leaves the checked upload for the next start.
func (s *Server) ScheduleRestore(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) || !s.restoreAvailable(w) {
		return
	}
	var body gen.ScheduleRestoreJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object") {
		return
	}
	s.clearWriteDeadline(w)
	if err := s.restores.Schedule(r.Context(), derefOr(body.AcceptUnreadableSecrets, false)); err != nil {
		s.writeRestoreError(w, err)
		return
	}
	s.GetRestore(w, r)
}

// GetRestore says where a restore stands.
func (s *Server) GetRestore(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) || !s.restoreAvailable(w) {
		return
	}
	status, err := s.restores.Status(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	view := gen.RestoreStatus{Pending: status.Pending, UploadedBytes: status.UploadedBytes}
	if status.Preview != nil {
		view.Preview = new(restorePreview(*status.Preview))
	}
	if last := status.Last; last != nil {
		view.Last = &gen.RestoreDone{At: last.At, Kept: last.Kept, SearchHeld: last.SearchHeld}
		if !last.TakenAt.IsZero() {
			view.Last.TakenAt = &last.TakenAt
		}
	}
	writeJSON(w, s.logger, http.StatusOK, view)
}

// CancelRestore drops the upload and a scheduled restore.
func (s *Server) CancelRestore(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) || !s.restoreAvailable(w) {
		return
	}
	if err := s.restores.Cancel(r.Context()); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DownloadBackupWithoutKey streams the newest bundle with the encryption key removed.
func (s *Server) DownloadBackupWithoutKey(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) || !s.restoreAvailable(w) {
		return
	}
	download, err := s.restores.WithoutKey(r.Context())
	if errors.Is(err, ErrNoBackup) {
		s.notFound(w, "there is no backup yet")
		return
	}
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	defer func() { _ = download.Content.Close() }()
	s.clearWriteDeadline(w)
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": download.Name}))
	if download.SizeBytes >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(download.SizeBytes, 10))
	}
	if _, err := io.Copy(w, download.Content); err != nil {
		s.logger.Warn("backup download interrupted", "error", err)
	}
}

func restorePreview(preview RestorePreview) gen.RestorePreview {
	view := gen.RestorePreview{Key: gen.RestorePreviewKey(preview.Key), Problems: []string{}, Databases: []gen.RestoreDatabase{}}
	view.Problems = append(view.Problems, preview.Problems...)
	for _, database := range preview.Databases {
		view.Databases = append(view.Databases, gen.RestoreDatabase{Name: database.Name, Schema: database.Schema})
	}
	if preview.Version != "" {
		view.Version = &preview.Version
	}
	if !preview.TakenAt.IsZero() {
		view.TakenAt = &preview.TakenAt
	}
	return view
}
