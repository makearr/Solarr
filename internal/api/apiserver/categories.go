package apiserver

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
)

// ListCategories returns every category the caller may read (ADR-27), for
// navigation rather than access management -- GetMe's categories carry a
// permission field for that purpose, this is deliberately narrower.
func (s *Server) ListCategories(w http.ResponseWriter, r *http.Request) {
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}

	visible := access.Categories(settings.PermissionRead)
	views := make([]gen.LibraryCategory, len(visible))
	for index, category := range visible {
		works, files := s.categoryCounts(r.Context(), category.ID)
		views[index] = gen.LibraryCategory{
			Id: category.ID, MediaType: category.MediaType, Name: category.Name, Kind: strPtr(category.Kind),
			Works: &works, Files: &files,
		}
		if category.LibraryID != 0 {
			views[index].LibraryId = &category.LibraryID
		}
	}
	writeJSON(w, s.logger, http.StatusOK, views)
}

// CreateCategory adds a category (administrator only) -- the manual half of
// what POST /settings/import's category entries already do, so standing up a
// category no longer needs a hand-written YAML document.
func (s *Server) CreateCategory(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}

	var body gen.CreateCategoryJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") {
		return
	}

	if s.refuseUnknownMediaType(w, body.MediaType) {
		return
	}

	priorityRank := body.PriorityRank
	if priorityRank == nil {
		access, err := authz.FromContext(r.Context())
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
		next := nextCategoryPriorityRank(access)
		priorityRank = &next
	}

	info, _ := s.mediaTypeInfo(body.MediaType)
	kind, known := info.kindOf(derefOr(body.Kind, ""))
	if !known {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Unknown kind",
			fmt.Sprintf("a %s library has no kind %q", body.MediaType, derefOr(body.Kind, "")))
		return
	}

	created, err := s.auth.Settings.CreateCategory(r.Context(), body.MediaType, body.Name, *priorityRank)
	if err != nil {
		s.writeSettingsProblem(w, err, "The category has problems", "the category", "Nothing was created.")
		return
	}

	if err := s.applyNewLibraryFileDefaults(r.Context(), created.ID, info.FileSettings); err != nil {
		writeError(w, s.logger, err)
		return
	}

	if kind.Key != "" {
		if created, err = s.applyKind(r.Context(), created, kind); err != nil {
			writeError(w, s.logger, err)
			return
		}
	}
	if kind.Key == "" {
		// No kind to bring a language: the library still has one, from the defaults.
		if created, err = s.applyKindLanguage(r.Context(), created, LibraryKind{}); err != nil {
			writeError(w, s.logger, err)
			return
		}
	}

	works, files := s.categoryCounts(r.Context(), created.ID)
	writeJSON(w, s.logger, http.StatusCreated, gen.LibraryCategory{
		Id: created.ID, MediaType: created.MediaType, Name: created.Name, Kind: strPtr(created.Kind),
		Works: &works, Files: &files,
	})
}

// applyNewLibraryFileDefaults starts a new library on the values its media type names for the File Management settings;
// existing libraries keep what they have.
func (s *Server) applyNewLibraryFileDefaults(ctx context.Context, categoryID int64, fileSettings []FileSetting) error {
	management := settings.DefaultFileManagement
	changed := false
	for _, setting := range fileSettings {
		switch setting.Key {
		case "delete_empty_folders":
			if setting.NewLibraryDefault == "on" {
				management.DeleteEmptyFolders, changed = true, true
			}
		case "change_file_date":
			if setting.NewLibraryDefault == string(settings.FileDateReleaseDate) {
				management.ChangeFileDate, changed = settings.FileDateReleaseDate, true
			}
		}
	}
	if !changed {
		return nil
	}
	return s.auth.Settings.SetCategoryFileManagement(ctx, categoryID, management)
}

// nextCategoryPriorityRank puts an omitted rank after all categories; reads through access because archtest forbids the raw snapshot in handlers.
func nextCategoryPriorityRank(access authz.Access) int64 {
	var highest int64
	for _, category := range access.Categories(settings.PermissionRead) {
		if category.PriorityRank > highest {
			highest = category.PriorityRank
		}
	}
	return highest + 1
}

// GetCategory answers one category's full settings-side detail, admin only, through Access (the raw snapshot is forbidden in handlers).
func (s *Server) GetCategory(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	access, err := authz.FromContext(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	category, err := access.Category(id, settings.PermissionManage)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, categorySettingsView(category))
}

// UpdateCategory writes in one settings.Cache call, not three writes plus an Access read, because Access is frozen per request (ADR-27) and would show the old row; media_type is identity and never changes.
func (s *Server) UpdateCategory(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}

	var body gen.UpdateCategoryJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") {
		return
	}

	// A further media type of a library keeps the library's name and priority; those are changed on the library.
	snapshot := s.auth.Settings.Snapshot()
	library := snapshot.LibraryOf(id)
	if categories := snapshot.LibraryCategories(id); len(categories) > 0 && library != id {
		body.Name, body.PriorityRank = categories[0].Name, categories[0].PriorityRank
	}
	category, found := snapshot.Category(id)
	if !found {
		writeError(w, s.logger, fmt.Errorf("%w: category %d", settings.ErrNotFound, id))
		return
	}
	monitorDiscovered := category.MonitorDiscovered
	if body.MonitorDiscovered != nil {
		monitorDiscovered = string(*body.MonitorDiscovered)
	}
	// Every refusal before the first write, or a 400 would follow a name and profiles already committed.
	if body.Kind != nil {
		info, _ := s.mediaTypeInfo(category.MediaType)
		if _, known := info.kindOf(*body.Kind); !known || *body.Kind == "" && len(info.Kinds) > 0 {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Unknown kind",
				fmt.Sprintf("a %s library has no kind %q", category.MediaType, *body.Kind))
			return
		}
	}
	if body.RatingLimit != nil {
		info, _ := s.mediaTypeInfo(category.MediaType)
		if !info.Ratings {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "No ratings",
				fmt.Sprintf("a %s library has no ratings to limit", category.MediaType))
			return
		}
		if age := body.RatingLimit.MaxAge; age != nil && (*age < 0 || *age > 21) {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Invalid rating limit",
				"rating_limit.max_age must be between 0 and 21, or null")
			return
		}
	}
	if body.TvMonitor != nil {
		switch *body.TvMonitor {
		case settings.TVMonitorExisting, settings.TVMonitorAll, settings.TVMonitorNone:
		default:
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Invalid TV monitor policy",
				fmt.Sprintf("unknown TV monitor policy %q", *body.TvMonitor))
			return
		}
	}
	updated, err := s.auth.Settings.UpdateCategory(r.Context(), id, body.Name, body.PriorityRank,
		body.QualityProfileId, body.LanguageProfileId, monitorDiscovered)
	if err == nil && body.TvMonitor != nil {
		updated, err = s.auth.Settings.SetCategoryTVMonitor(r.Context(), id, string(*body.TvMonitor))
	}
	if err == nil && body.RatingLimit != nil {
		_, err = s.auth.Settings.SetCategoryRatingLimit(r.Context(), library, body.RatingLimit.MaxAge, body.RatingLimit.AllowUnrated)
		if err == nil {
			err = s.applyRatingLimit(r.Context(), library)
		}
		updated = categoryOf(s.auth.Settings.Snapshot().LibraryCategories(id), id, updated)
	}
	if err == nil && body.Kind != nil {
		updated, err = s.auth.Settings.SetCategoryKind(r.Context(), id, *body.Kind)
	}
	if err == nil {
		err = s.auth.Settings.SyncLibrary(r.Context(), library)
		updated = categoryOf(s.auth.Settings.Snapshot().LibraryCategories(id), id, updated)
	}
	if err != nil {
		s.writeSettingsProblem(w, err, "The category has problems", "the category", "Nothing was changed.")
		return
	}
	writeJSON(w, s.logger, http.StatusOK, categorySettingsView(updated))
}

// AddLibraryType lets a library hold a further media type; administrator only.
func (s *Server) AddLibraryType(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var body gen.AddLibraryTypeJSONRequestBody
	if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") {
		return
	}
	if _, known := s.mediaTypeInfo(body.MediaType); !known {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Unknown media type", fmt.Sprintf("no media type %q", body.MediaType))
		return
	}
	info, _ := s.mediaTypeInfo(body.MediaType)
	if body.Kind != nil && *body.Kind != "" {
		if _, known := info.kindOf(*body.Kind); !known {
			s.badRequest(w, fmt.Sprintf("a %s library has no kind %q", body.MediaType, *body.Kind))
			return
		}
	}
	// Unless one is asked for, the further type takes the library's kind when its type has one: Anime's movies are anime films.
	wanted := ""
	if categories := s.auth.Settings.Snapshot().LibraryCategories(id); len(categories) > 0 {
		wanted = derefOr(body.Kind, categories[0].Kind)
	}
	if _, known := info.kindOf(wanted); !known {
		wanted = ""
	}
	member, err := s.auth.Settings.AddLibraryType(r.Context(), id, body.MediaType, wanted)
	if err == nil {
		err = s.applyNewLibraryFileDefaults(r.Context(), member.ID, info.FileSettings)
	}
	kindApplied := false
	if kind, known := info.kindOf(wanted); err == nil && known && wanted != "" {
		member, err = s.applyKind(r.Context(), member, kind)
		kindApplied = true
	}
	if err == nil && !kindApplied {
		member, err = s.applyKindLanguage(r.Context(), member, LibraryKind{})
	}
	if err != nil {
		s.writeSettingsProblem(w, err, "The library cannot hold that", "the media type", "Nothing was changed.")
		return
	}
	writeJSON(w, s.logger, http.StatusOK, categorySettingsView(member))
}

func tvMonitorView(policy string) *gen.CategorySettingsTvMonitor {
	if policy == "" {
		return nil
	}
	typed := gen.CategorySettingsTvMonitor(policy)
	return &typed
}

func categorySettingsView(c settings.Category) gen.CategorySettings {
	return gen.CategorySettings{
		Id: c.ID, MediaType: c.MediaType, Name: c.Name, PriorityRank: c.PriorityRank,
		QualityProfileId: c.QualityProfileID, LanguageProfileId: c.LanguageProfileID,
		QualityProfileInherited: boolPtrIf(c.QualityProfilesInherited), LanguageProfileInherited: boolPtrIf(c.LanguageProfileInherited),
		MonitorDiscovered: gen.CategorySettingsMonitorDiscovered(c.MonitorDiscovered),
		TvMonitor:         tvMonitorView(c.TVMonitor),
		Kind:              strPtr(c.Kind),
		RatingLimit:       gen.RatingLimit{MaxAge: c.MaxAge, AllowUnrated: c.AllowUnrated},
	}
}

// applyKind gives a library just added its kind and the kind's defaults: its quality profiles, best first, and its
// language profile, created under the kind's name when no profile has it.
func (s *Server) applyKind(ctx context.Context, category settings.Category, kind LibraryKind) (settings.Category, error) {
	updated, err := s.auth.Settings.SetCategoryKind(ctx, category.ID, kind.Key)
	if err != nil {
		return category, err
	}
	snapshot := s.auth.Settings.Snapshot()
	// What the media type's defaults set, the library inherits rather than being given its own copy.
	inherited := snapshot.TypeDefaultsFor(category.MediaType)
	if inherited.TargetID != nil || inherited.TargetAuto || len(inherited.QualityProfileIDs) > 0 {
		return s.applyKindLanguage(ctx, updated, kind)
	}
	// The goal of a new library is its media type's preferred target, and that is enough: no profile. A type with no
	// shipped target (comics, ROMs) still starts with the kind's profiles.
	for _, target := range snapshot.QualityTargets() {
		if target.MediaType == settings.TargetFamily(category.MediaType) && target.Label == settings.PreferredTargetLabelFor(category.MediaType, kind.Key) {
			if err := s.auth.Settings.SetCategoryQuality(ctx, category.ID, nil, nil, &target.ID); err != nil {
				return updated, err
			}
			return s.applyKindLanguage(ctx, updated, kind)
		}
	}
	var profileIDs []int64
	for _, name := range kind.QualityProfiles {
		for _, profile := range snapshot.QualityProfiles() {
			if profile.Name == name && profile.MediaType == category.MediaType {
				profileIDs = append(profileIDs, profile.ID)
			}
		}
	}
	if len(profileIDs) > 0 {
		if err := s.auth.Settings.SetCategoryQuality(ctx, category.ID, profileIDs, nil, nil); err != nil {
			return updated, err
		}
	}
	return s.applyKindLanguage(ctx, updated, kind)
}

// applyKindLanguage gives a library the kind's language profile, found by name or created.
func (s *Server) applyKindLanguage(ctx context.Context, updated settings.Category, kind LibraryKind) (settings.Category, error) {
	category := updated
	// Music and adult follow no language unless the person sets one.
	if settings.NoStartingLanguages(category.MediaType) {
		return updated, nil
	}
	snapshot2 := s.auth.Settings.Snapshot()
	if snapshot2.TypeDefaultsFor(category.MediaType).LanguageProfileID != nil {
		return updated, nil
	}
	// The wizard's languages decide a library's, so one answer covers every library; a kind with a language of its own
	// (anime: Japanese) keeps that as its first, and with no answer yet the kind's own profile stands.
	defaults := snapshot2.DefaultLanguages()
	var wanted settings.LanguageProfile
	switch {
	case len(defaults) > 0 || kind.Language == nil:
		wanted = settings.LanguageProfileFor(defaults, kind.Language != nil && slices.Contains(kind.Language.AudioPreferred, "ja"))
	default:
		wanted = *kind.Language
	}
	languageID := int64(0)
	for _, profile := range snapshot2.LanguageProfiles() {
		if profile.Name == wanted.Name {
			languageID = profile.ID
		}
	}
	if languageID == 0 {
		created, err := s.auth.Settings.CreateLanguageProfile(ctx, wanted)
		if err != nil {
			return updated, err
		}
		languageID = created.ID
	}
	if err := s.auth.Settings.SetCategoryLanguageProfile(ctx, category.ID, &languageID); err != nil {
		return updated, err
	}
	return updated, nil
}

// CategoryRemover ends what the library file holds for a library about to be deleted: its records, never its files on disk.
type CategoryRemover interface {
	Remove(ctx context.Context, categoryID int64, rootFolderIDs []int64) error
}

// DeleteCategory removes a library (administrator only): its records in the library file end, its access grants are revoked and
// its root folders detach. What settings still names (download folders, linked *Arrs, import lists) refuses it.
func (s *Server) DeleteCategory(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	settingsStore := s.auth.Settings
	if s.categoryRemover == nil {
		if err := settingsStore.DeleteCategory(r.Context(), id); err != nil {
			writeError(w, s.logger, err)
			return
		}
		if s.discoverRefresher != nil {
			if err := s.discoverRefresher.ForgetDiscover(r.Context(), id); err != nil {
				s.logger.Warn("discover recommendations of a deleted library not dropped", "category", id, "error", err)
			}
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := settingsStore.CheckRemoveCategory(r.Context(), id); err != nil {
		writeError(w, s.logger, err)
		return
	}
	// Both halves finish once begun: the first ends records that cannot be brought back but by a rescan.
	ctx := context.WithoutCancel(r.Context())
	if err := s.categoryRemover.Remove(ctx, id, settingsStore.Snapshot().ExclusiveRootFolderIDs(id)); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if err := settingsStore.RemoveCategory(ctx, id); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// AttachRootFolderToCategory puts a root folder into a category (section
// 11.7's "a category spans many roots"). Administrator only. AcceptsNew
// defaults true -- an attach is never a drain (ADR-51's own separate action).
func (s *Server) AttachRootFolderToCategory(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}

	var body gen.AttachRootFolderToCategoryJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object with root_folder_id") {
		return
	}

	acceptsNew := true
	if body.AcceptsNew != nil {
		acceptsNew = *body.AcceptsNew
	}

	attachment := attachmentFor(s.auth.Settings.Snapshot().CategoryRoots(), id, body.RootFolderId)
	attachment.AcceptsNew = acceptsNew
	err := s.auth.Settings.AttachRootFolder(r.Context(), attachment)
	if err != nil {
		if errors.Is(err, settings.ErrNotFound) {
			s.notFound(w, "the category or the root folder does not exist")
			return
		}
		writeError(w, s.logger, err)
		return
	}

	folder, found := s.auth.Settings.Snapshot().RootFolder(body.RootFolderId)
	if !found {
		s.notFound(w, "no such root folder")
		return
	}
	s.scanAttachedRoot(r.Context(), body.RootFolderId)
	s.syncAttached(id)
	writeJSON(w, s.logger, http.StatusOK, s.rootFolderView(folder))
}

// syncAttached starts a sync where a library that copies a paired one may only now have somewhere to put the files.
func (s *Server) syncAttached(categoryID int64) {
	if s.federation == nil {
		return
	}
	for _, link := range s.auth.Settings.Snapshot().PeerLibraries() {
		if link.CategoryID == categoryID && link.Files == settings.PeerFilesAll {
			s.federation.Notified(link.PeerID)
			return
		}
	}
}

// attachmentFor is a root folder's place in a category: the one it has, else the last with an even share.
func attachmentFor(attachments []settings.CategoryRoot, categoryID, rootFolderID int64) settings.CategoryRoot {
	attachment := settings.CategoryRoot{CategoryID: categoryID, RootFolderID: rootFolderID, Weight: 1}
	for _, existing := range attachments {
		if existing.CategoryID != categoryID {
			continue
		}
		if existing.RootFolderID == rootFolderID {
			return existing
		}
		attachment.Order = max(attachment.Order, existing.Order+1)
	}
	return attachment
}

// OrderCategoryRootFolders sets the order and shares of a category's root folders. Administrator only.
func (s *Server) OrderCategoryRootFolders(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var body gen.OrderCategoryRootFoldersJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object with folders") {
		return
	}
	shares := make([]settings.RootShare, len(body.Folders))
	for index, folder := range body.Folders {
		shares[index] = settings.RootShare{RootFolderID: folder.RootFolderId, Weight: folder.Weight}
	}
	if err := s.auth.Settings.OrderRootFolders(r.Context(), id, shares); err != nil {
		s.writeSettingsProblem(w, err, "The order has problems", "the root folders", "Nothing was changed.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// scanTaskKey is the library scan's key in the scheduler (cmd/solarr/app/scheduler.go).
const scanTaskKey = "scan"

// scanAttachedRoot starts the library scan now: a new folder otherwise showed nothing until the
// six-hourly scan (found 2026-09-28). Best-effort; a scan already queued is logged, not an error.
func (s *Server) scanAttachedRoot(ctx context.Context, rootFolderID int64) {
	if s.scheduler == nil {
		return
	}
	if err := s.scheduler.RunNow(ctx, scanTaskKey, false); err != nil {
		s.logger.WarnContext(ctx, "scan after attaching a root folder not started",
			"root_folder_id", rootFolderID, "error", err)
	}
}

// DetachRootFolderFromCategory takes a root folder out of a category.
// Administrator only.
func (s *Server) DetachRootFolderFromCategory(w http.ResponseWriter, r *http.Request, id int64, rootFolderID int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if err := s.auth.Settings.DetachRootFolder(r.Context(), id, rootFolderID); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// categoryCounts reads reconciled counters, never a live COUNT; unavailable answers 0 so the list renders without the tile.
func (s *Server) categoryCounts(ctx context.Context, categoryID int64) (works, files int) {
	if s.librarySize == nil {
		return 0, 0
	}
	values, err := s.librarySize.Counters(ctx, fmt.Sprintf("category:%d", categoryID))
	if err != nil {
		s.logger.WarnContext(ctx, "category counters unavailable",
			"category_id", categoryID, "error", err)
		return 0, 0
	}
	return int(values["works"]), int(values["files"])
}

// Replanning has every item of a library planned again. Satisfied by library.Desired.
type Replanning interface {
	MarkLibraryDirty(ctx context.Context, categoryID int64) error
}

// categoryOf is the category id among a library's, or fallback when it is not there.
func categoryOf(categories []settings.Category, id int64, fallback settings.Category) settings.Category {
	for _, category := range categories {
		if category.ID == id {
			return category
		}
	}
	return fallback
}

// CategoryMerger moves what the library holds for one category to another and answers how many wanted items moved.
type CategoryMerger interface {
	Merge(ctx context.Context, from, into int64) (int64, error)
}

// MergeCategory merges library id into another of its media type: its works, requests and follows become the target's, its
// folders are attached to the target, and it is removed. Administrator only.
func (s *Server) MergeCategory(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var body struct {
		Into int64 `json:"into_category_id"`
	}
	if !s.decodeBody(w, r, 1<<10, &body, "into_category_id names the library to merge into") {
		return
	}
	if body.Into == 0 {
		s.badRequest(w, "into_category_id names the library to merge into")
		return
	}
	into := body.Into
	if s.categoryMerger == nil {
		s.unavailable(w, "merging libraries is not available")
		return
	}
	if err := s.auth.Settings.CheckMergeCategory(r.Context(), id, into); err != nil {
		writeError(w, s.logger, err)
		return
	}
	// Both halves finish once begun: the first moves content that cannot be moved back.
	ctx := context.WithoutCancel(r.Context())
	moved, err := s.categoryMerger.Merge(ctx, id, into)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if err := s.auth.Settings.MergeCategory(ctx, id, into); err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, map[string]int64{"moved": moved})
}

// OrderCategories puts the libraries in the order given. Administrator only.
func (s *Server) OrderCategories(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var body gen.OrderCategoriesJSONRequestBody
	if !s.decodeBody(w, r, 1<<14, &body, "expected ids") {
		return
	}
	if err := s.auth.Settings.OrderLibraries(r.Context(), body.Ids); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
