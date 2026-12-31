package apiserver

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/auth"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// maxSetupBody bounds what an unauthenticated caller can make the server read.
const maxSetupBody = 4 << 10

// newSetupCode is twelve letters and digits in groups of four, easy to read off a log.
func newSetupCode() string {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	random := make([]byte, 12)
	if _, err := rand.Read(random); err != nil {
		panic(err) // the system has no randomness; nothing safe can start
	}
	code := make([]byte, 0, 14)
	for index, value := range random {
		if index > 0 && index%4 == 0 {
			code = append(code, '-')
		}
		code = append(code, alphabet[int(value)%len(alphabet)])
	}
	return string(code)
}

// setupCodeNeeded says the caller must send the code: only a public address does, as a loopback or private one is
// someone with the machine or the network already (SEC-1 owner decision 2026-11-13).
func (s *Server) setupCodeNeeded(r *http.Request) bool {
	address := s.resolvedClientAddress(r)
	return !address.IsValid() || httpx.ClassifyAddress(address) == ""
}

// GetSetupStatus reports what the wizard still has to do. Unauthenticated, and
// reveals only the outstanding steps.
func (s *Server) GetSetupStatus(w http.ResponseWriter, r *http.Request) {
	if err := s.auth.Settings.PickUpAccounts(r.Context()); err != nil {
		writeError(w, s.logger, err)
		return
	}
	snapshot := s.auth.Settings.Snapshot()
	writeJSON(w, s.logger, http.StatusOK, gen.SetupStatus{
		NeedsAdministrator: len(snapshot.Users()) == 0,
		HasRootFolder:      len(snapshot.RootFolders()) > 0,
	})
}

// CreateFirstAdministrator claims the install once. The window closes on the
// first account, not when the wizard finishes.
func (s *Server) CreateFirstAdministrator(w http.ResponseWriter, r *http.Request) {
	if err := s.auth.Settings.PickUpAccounts(r.Context()); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if len(s.auth.Settings.Snapshot().Users()) > 0 {
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict,
			"Setup is closed", "an account already exists; sign in instead")
		return
	}

	var request gen.CreateFirstAdministratorJSONRequestBody
	if !s.decodeBody(w, r, maxSetupBody, &request, "expected a JSON object with username and password") {
		return
	}

	username := strings.TrimSpace(request.Username)
	if username == "" {
		s.badRequest(w, "a username is required")
		return
	}
	// Empty is refused: an account nobody can fail to authenticate as is auth_mode none, a deliberate file-level
	// decision, not an empty form field. A short one is refused too, with no composition rule (SEC-6).
	if problem := s.passwordProblem(request.Password); problem != "" {
		s.badRequest(w, problem)
		return
	}

	s.claim.Lock()
	defer s.claim.Unlock()
	if s.setupCode != "" && s.setupCodeNeeded(r) &&
		subtle.ConstantTimeCompare([]byte(strings.TrimSpace(derefOr(request.SetupCode, ""))), []byte(s.setupCode)) != 1 {
		writeProblem(w, s.logger, http.StatusForbidden, TypeSetupCodeRequired, "Setup code required",
			"this request comes from outside your network: enter the setup code printed in the container log (docker logs solarr)")
		return
	}
	// Hashed under the lock and after the code: it costs memory, and anyone may call this.
	hashed, err := auth.HashPassword(request.Password)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	// Checked again in the transaction that writes the account: a concurrent second claim loses there, rather than
	// becoming a second administrator nobody asked for.
	created, err := s.auth.Settings.CreateFirstUser(r.Context(), s.auth.Clock,
		username, hashed, settings.RoleAdmin)
	if errors.Is(err, settings.ErrAlreadyClaimed) {
		writeProblem(w, s.logger, http.StatusConflict, TypeConflict,
			"Setup is closed", "an account already exists; sign in instead")
		return
	}
	if err != nil {
		writeError(w, s.logger, err)
		return
	}

	s.setupCode = ""
	// Signed in immediately; re-typing the credentials adds nothing.
	http.SetCookie(w, s.sessionCookie(s.auth.Sessions.Issue(created.ID, created.SessionStamp, true),
		int(s.auth.Sessions.Lifetime(true).Seconds()), r))
	s.logger.Info("first administrator created", "username", created.Username)

	writeJSON(w, s.logger, http.StatusCreated, gen.Identity{
		UserId: created.ID, Username: created.Username, Role: gen.Role(created.Role),
	})
}

// ListRootFolders returns the configured library roots: all of them to an administrator, to anyone else only the roots
// of a library they manage, naming only those libraries (user, 2026-10-24).
func (s *Server) ListRootFolders(w http.ResponseWriter, r *http.Request) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	roots := s.rootFolderViews(r.Context())
	if access.Role() != settings.RoleAdmin {
		roots = managedRootFolders(access, roots)
	}
	writeJSON(w, s.logger, http.StatusOK, roots)
}

// managedRootFolders keeps the roots attached to a library the caller manages, each naming only such libraries.
func managedRootFolders(access authz.Access, roots []gen.RootFolder) []gen.RootFolder {
	managed := make([]gen.RootFolder, 0, len(roots))
	for _, root := range roots {
		var libraries []gen.RootFolderCategory
		for _, category := range derefOr(root.Categories, nil) {
			if access.Permission(category.Id).AtLeast(settings.PermissionManage) {
				libraries = append(libraries, category)
			}
		}
		if len(libraries) == 0 {
			continue
		}
		root.Categories = &libraries
		managed = append(managed, root)
	}
	return managed
}

// AddRootFolder accepts a library root, refusing an unusable path and flagging
// an unwritable one. See documentation/setup/container-runtime.md.
func (s *Server) AddRootFolder(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}

	var request gen.AddRootFolderJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &request, "expected a JSON object with a path") {
		return
	}

	if s.roots == nil {
		s.unavailable(w, ErrNoRootChecker.Error())
		return
	}

	path := strings.TrimSpace(request.Path)
	if err := s.roots.Validate(path); err != nil {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest,
			"The folder cannot be used", err.Error())
		return
	}

	// Reported, not refused: host ownership is the operator's decision.
	writable, readOnlyFilesystem := true, false
	if err := s.roots.Writable(path); err != nil {
		writable = false
		readOnlyFilesystem = errors.Is(err, ErrReadOnlyFilesystem)
		s.logger.Warn("root folder is not writable by this process",
			"path", path, "detail", err.Error())
	}

	var label string
	if request.Label != nil {
		label = strings.TrimSpace(*request.Label)
	}

	created, err := s.auth.Settings.CreateRootFolder(r.Context(), path, label)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}

	// A new root starts read only where the filesystem is, and may be renamed where Solarr is allowed to write at all.
	renameAllowed := writable && !s.auth.Settings.Snapshot().SolarrMode().LibrariesReadOnly()
	readOnly := readOnlyFilesystem || derefOr(request.ReadOnly, false)
	if err := s.auth.Settings.SetRootFolderPolicy(r.Context(), created.ID, readOnly, renameAllowed, created.MinFreeBytes, created.MinFreePercent); err != nil {
		s.logger.Warn("root folder default policy could not be recorded", "path", path, "error", err)
	}
	s.recordRootCapacity(r.Context(), created.ID, path, writable)
	if s.scheduler != nil {
		// Which folders share its space shows only when all are measured together.
		if err := s.scheduler.RunNow(r.Context(), capacityTaskKey, false); err != nil {
			s.logger.InfoContext(r.Context(), "measuring the root folders after adding one not started", "error", err)
		}
	}
	if refreshed, found := s.auth.Settings.Snapshot().RootFolder(created.ID); found {
		created = refreshed
	}

	view := s.rootFolderView(created)
	view.Writable = &writable
	writeJSON(w, s.logger, http.StatusCreated, view)
}

// capacityTaskKey is the task that measures every root folder.
const capacityTaskKey = "capacity"

// recordRootCapacity measures free space now, since placement refuses a root with unknown space; reported, never fatal.
func (s *Server) recordRootCapacity(ctx context.Context, id int64, path string, writable bool) bool {
	total, free, err := s.roots.Usage(path)
	if err != nil {
		s.logger.Warn("root folder capacity could not be read", "path", path, "error", err)
		return false
	}
	// Empty when unreadable: an unknown filesystem must never look like a shared one.
	var fsID string
	if s.fsys != nil {
		fsID, _ = s.fsys.FilesystemID(path)
	}
	if err := s.auth.Settings.SetRootFolderCapacity(ctx, id, settings.RootFolderCapacity{
		Writable: writable, TotalBytes: total, FreeBytes: free, CheckedAt: s.auth.Clock.Now().Unix(), FSID: fsID,
	}); err != nil {
		s.logger.Warn("root folder capacity could not be recorded", "path", path, "error", err)
		return false
	}
	return true
}

// rootFolderView renders a root with its policy, capacity (nil until the capacity job ran) and categories for the overview screen in one call.
func (s *Server) rootFolderView(folder settings.RootFolder) gen.RootFolder {
	view := gen.RootFolder{
		Id: folder.ID, Path: folder.Path, Online: folder.Online,
		ReadOnly: &folder.ReadOnly, AllowRename: &folder.AllowRename,
		TotalBytes: folder.TotalBytes, FreeBytes: folder.FreeBytes,
		MinFreeBytes: &folder.MinFreeBytes, MinFreePercent: &folder.MinFreePercent, LibraryBytes: &folder.LibraryBytes,
	}
	if folder.Label != "" {
		label := folder.Label
		view.Label = &label
	}
	if folder.CapacityCheckedAt != nil {
		checkedAt := time.Unix(*folder.CapacityCheckedAt, 0).UTC()
		view.CapacityCheckedAt = &checkedAt
	}
	if folder.DrainState != "" {
		state := gen.RootFolderDrainState(folder.DrainState)
		view.DrainState = &state
	}
	if folder.DrainJobID != nil {
		view.DrainJobId = folder.DrainJobID
	}
	if folder.FSID != "" {
		fsID := folder.FSID
		view.FilesystemId = &fsID
	}
	if folder.VolumeID != "" {
		view.VolumeId = &folder.VolumeID
	}
	if folder.OfflineAuto {
		view.OfflineAuto = &folder.OfflineAuto
	}
	if folder.OfflineReason != "" {
		view.OfflineReason = &folder.OfflineReason
	}

	snapshot := s.auth.Settings.Snapshot()
	var categories []gen.RootFolderCategory
	for _, categoryID := range snapshot.CategoriesForRootFolder(folder.ID) {
		if category, found := snapshot.Category(categoryID); found {
			attachment := attachmentFor(snapshot.CategoryRoots(), categoryID, folder.ID)
			categories = append(categories, gen.RootFolderCategory{Id: category.ID, Name: category.Name, Order: attachment.Order, Weight: attachment.Weight})
		}
	}
	if categories != nil {
		view.Categories = &categories
	}
	return view
}

// UpdateRootFolderPolicy replaces a root's read_only/allow_rename/
// min_free_bytes wholesale (Invariant 69). Administrator only.
func (s *Server) UpdateRootFolderPolicy(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}

	var body gen.UpdateRootFolderPolicyJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected read_only, allow_rename and min_free_bytes") {
		return
	}

	if err := s.auth.Settings.SetRootFolderPolicy(r.Context(), id, body.ReadOnly, body.AllowRename, body.MinFreeBytes, derefOr(body.MinFreePercent, 5)); err != nil {
		if errors.Is(err, settings.ErrNotFound) {
			s.notFound(w, "no such root folder")
			return
		}
		s.writeSettingsProblem(w, err, "The policy has problems", "the root folder", "Nothing was changed.")
		return
	}

	folder, found := s.auth.Settings.Snapshot().RootFolder(id)
	if !found {
		s.notFound(w, "no such root folder")
		return
	}
	writeJSON(w, s.logger, http.StatusOK, s.rootFolderView(folder))
}

// DeleteRootFolder removes a root folder, refused (settings.ErrInUse, via
// writeError) while any category still attaches it. Administrator only.
func (s *Server) DeleteRootFolder(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if err := s.auth.Settings.DeleteRootFolder(r.Context(), id); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SetRootFolderOnline declares a root online or offline (section 10.4).
// Administrator only. A declared-offline root stays that way indefinitely --
// nothing probes it back online (Invariant 87).
func (s *Server) SetRootFolderOnline(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}

	var body gen.SetRootFolderOnlineJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected an online flag") {
		return
	}

	if err := s.auth.Settings.SetRootFolderOnline(r.Context(), id, body.Online); err != nil {
		if errors.Is(err, settings.ErrNotFound) {
			s.notFound(w, "no such root folder")
			return
		}
		writeError(w, s.logger, err)
		return
	}

	folder, found := s.auth.Settings.Snapshot().RootFolder(id)
	if !found {
		s.notFound(w, "no such root folder")
		return
	}
	writeJSON(w, s.logger, http.StatusOK, s.rootFolderView(folder))
}

// RootChecker inspects a candidate library root, so this package never reaches
// for the filesystem itself.
type RootChecker interface {
	// Validate refuses a path that cannot be a root at all.
	Validate(path string) error
	// Writable reports whether this process can write there. A failure is
	// advisory: it is flagged, never enforced.
	Writable(path string) error
	// Usage reports the filesystem's total and free bytes.
	Usage(path string) (totalBytes, freeBytes int64, err error)
}

// ErrNoRootChecker reports a server built without one.
var ErrNoRootChecker = errors.New("apiserver: no root checker configured")
