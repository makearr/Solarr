package apiserver

import (
	"cmp"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/config"
)

// GetLibraryFileManagement answers a library's File Management and Permissions.
func (s *Server) GetLibraryFileManagement(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	category, err := s.libraryFor(r, id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, s.fileManagementView(category))
}

// SetLibraryFileManagement saves them; every problem is reported at once and nothing is saved.
func (s *Server) SetLibraryFileManagement(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	category, err := s.libraryFor(r, id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	var body gen.FileManagement
	if !s.decodeBody(w, r, maxUserBody, &body, "expected the file management settings") {
		return
	}
	wanted := settings.FileManagement{
		PropersRepacks: settings.PropersRepacks(body.PropersRepacks), RescanAfterRefresh: settings.RescanAfterRefresh(body.RescanAfterRefresh),
		ChangeFileDate:     settings.ChangeFileDate(body.ChangeFileDate),
		DeleteEmptyFolders: body.DeleteEmptyFolders, CreateEmptyArtistFolders: body.CreateEmptyArtistFolders,
		UnmonitorDeleted: body.UnmonitorDeleted, MergeArtistAliases: body.MergeArtistAliases, SetPermissions: body.SetPermissions,
		ChmodFolder: body.ChmodFolder, ChownGroup: body.ChownGroup, Tagging: category.FileManagement.Tagging,
		ExtraFiles: category.FileManagement.ExtraFiles,
	}
	if body.ImportExtraFiles != nil {
		wanted.ExtraFiles.Import = body.ImportExtraFiles
	}
	if body.ExtraFileExtensions != nil {
		wanted.ExtraFiles.Extensions = *body.ExtraFileExtensions
	}
	wanted.MediaServerFiles = category.FileManagement.MediaServerFiles
	if body.MediaServerFiles != nil {
		wanted.MediaServerFiles = *body.MediaServerFiles
	}
	moduleKeys := map[string]json.RawMessage{}
	if body.MonitorNewSeasons != nil && *body.MonitorNewSeasons != monitorsNewSeasons(category) {
		moduleKeys[settings.MonitorNewSeasonsKeyID] = json.RawMessage(strconv.FormatBool(*body.MonitorNewSeasons))
	}
	wanted.SharedFileFallback = category.FileManagement.SharedFileFallback
	if body.SharedFileFallback != nil {
		wanted.SharedFileFallback = settings.SharedFileFallback(*body.SharedFileFallback)
	}
	if body.EpisodeTitleRequired != nil && string(*body.EpisodeTitleRequired) != titleRequiredOf(category) {
		moduleKeys[settings.EpisodeTitleRequiredKeyID], _ = json.Marshal(string(*body.EpisodeTitleRequired))
	}
	if _, problems := settings.CheckLibrarySettings(category.MediaType, moduleKeys); len(problems) > 0 {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest,
			"The file management has problems", problems.Report("file management", "Nothing was changed."))
		return
	}
	wanted.ModuleOptions = category.FileManagement.ModuleOptions
	if body.ModuleOptions != nil {
		options, problems := s.moduleOptions(category.MediaType, *body.ModuleOptions)
		if len(problems) > 0 {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest,
				"The file management has problems", problems.Report("file management", "Nothing was changed."))
			return
		}
		wanted.ModuleOptions = options
	}
	if err := s.auth.Settings.SetCategoryFileManagement(r.Context(), id, wanted); err != nil {
		s.writeSettingsProblem(w, err, "The file management has problems", "file management", "Nothing was changed.")
		return
	}
	if len(moduleKeys) > 0 {
		if err := s.auth.Settings.SetLibrarySettings(r.Context(), id, moduleKeys); err != nil {
			writeError(w, s.logger, err)
			return
		}
	}
	readerFiles := func(f settings.FileManagement) string { return f.ModuleOption("reader_files", "off") }
	if (wanted.MediaServerFiles && !category.FileManagement.MediaServerFiles || readerFiles(wanted) != "off" && readerFiles(wanted) != readerFiles(category.FileManagement)) && s.scheduler != nil {
		if err := s.scheduler.RunNow(r.Context(), mediaServerFilesTaskKey, false); err != nil {
			s.logger.InfoContext(r.Context(), "jellyfin/kodi files after switching them on not started", "error", err)
		}
	}
	category, err = s.libraryFor(r, id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, s.fileManagementView(category))
}

// mediaServerFilesTaskKey is the registered pass writing Jellyfin and Kodi files.
const mediaServerFilesTaskKey = "media_server_files"

func (s *Server) fileManagementView(category settings.Category) gen.FileManagement {
	f := category.FileManagement
	var defaults settings.ExtraFiles
	if info, found := s.mediaTypeInfo(category.MediaType); found {
		defaults = info.ExtraFiles
	}
	extrasOn, extensions := f.ExtraFiles.Resolve(defaults.Import != nil && *defaults.Import, defaults.Extensions)
	if extensions == nil {
		extensions = []string{}
	}
	fallback := gen.FileManagementSharedFileFallback(f.SharedFileFallback)
	titleRequired := gen.FileManagementEpisodeTitleRequired(titleRequiredOf(category))
	monitorNew := monitorsNewSeasons(category)
	moduleOptions := map[string]string{}
	for key, value := range f.ModuleOptions {
		moduleOptions[key] = value
	}
	return gen.FileManagement{
		ModuleOptions:    &moduleOptions,
		ImportExtraFiles: &extrasOn, ExtraFileExtensions: &extensions, MediaServerFiles: &f.MediaServerFiles,
		SharedFileFallback: &fallback, MonitorNewSeasons: &monitorNew, EpisodeTitleRequired: &titleRequired,
		PropersRepacks:     gen.FileManagementPropersRepacks(f.PropersRepacks),
		RescanAfterRefresh: gen.FileManagementRescanAfterRefresh(f.RescanAfterRefresh),
		ChangeFileDate:     gen.FileManagementChangeFileDate(f.ChangeFileDate),
		DeleteEmptyFolders: f.DeleteEmptyFolders, CreateEmptyArtistFolders: f.CreateEmptyArtistFolders,
		UnmonitorDeleted: f.UnmonitorDeleted, MergeArtistAliases: f.MergeArtistAliases, SetPermissions: f.SetPermissions,
		ChmodFolder: f.ChmodFolder, ChownGroup: f.ChownGroup,
	}
}

// GetLibraryTagging answers what the tag writer puts into a library's files.
func (s *Server) GetLibraryTagging(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	category, err := s.libraryFor(r, id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, taggingView(category.FileManagement.Tagging))
}

// tagWritebackTaskKey is the tag writer's key in the scheduler (cmd/solarr/app/scheduler.go).
const tagWritebackTaskKey = "tag_writeback"

// cutoffTaskKey is the scheduler's quality cutoff check (cmd/solarr/app/scheduler.go).
const cutoffTaskKey = "cutoff"

// SetLibraryTagging saves it, keeping the rest of File management, and starts the tag writer.
func (s *Server) SetLibraryTagging(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	category, err := s.libraryFor(r, id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	var body gen.Tagging
	if !s.decodeBody(w, r, maxUserBody, &body, "expected the tagging settings") {
		return
	}
	wanted := category.FileManagement
	wanted.Tagging = settings.Tagging{
		WriteIDs: body.WriteIds, ReplaceIDs: body.ReplaceIds, WriteMetadata: body.WriteMetadata, EmbedCover: body.EmbedCover, Navidrome: body.Navidrome, CopyLinkedFiles: body.CopyLinkedFiles,
		// Absent keeps what the library has: a client that does not know the switch must not turn it off.
		FillEmpty: category.FileManagement.Tagging.FillEmpty, VerifyAudio: category.FileManagement.Tagging.VerifyAudio,
		Classical: category.FileManagement.Tagging.Classical, Names: category.FileManagement.Tagging.Names,
	}
	if body.FillEmpty != nil {
		wanted.Tagging.FillEmpty = *body.FillEmpty
	}
	if body.VerifyAudio != nil {
		wanted.Tagging.VerifyAudio = *body.VerifyAudio
	}
	if body.ClassicalMode != nil {
		if !body.ClassicalMode.Valid() {
			s.badRequest(w, "classical_mode must be auto, on or off")
			return
		}
		wanted.Tagging.Classical = string(*body.ClassicalMode)
	}
	if body.Names != nil {
		if !body.Names.Valid() {
			s.badRequest(w, "names must be original, english or romanised")
			return
		}
		wanted.Tagging.Names = string(*body.Names)
	}
	if err := s.auth.Settings.SetCategoryFileManagement(r.Context(), id, wanted); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.scheduler != nil {
		if err := s.scheduler.RunNow(r.Context(), tagWritebackTaskKey, false); err != nil {
			s.logger.InfoContext(r.Context(), "tag writer after a tagging change not started", "error", err)
		}
	}
	writeJSON(w, s.logger, http.StatusOK, taggingView(wanted.Tagging))
}

func taggingView(t settings.Tagging) gen.Tagging {
	mode := gen.TaggingClassicalMode(cmp.Or(t.Classical, settings.ClassicalAuto))
	names := gen.TaggingNames(cmp.Or(t.Names, settings.NamesOriginal))
	return gen.Tagging{Names: &names, ClassicalMode: &mode, WriteIds: t.WriteIDs, ReplaceIds: t.ReplaceIDs, WriteMetadata: t.WriteMetadata, EmbedCover: t.EmbedCover, Navidrome: t.Navidrome, CopyLinkedFiles: t.CopyLinkedFiles, FillEmpty: &t.FillEmpty, VerifyAudio: &t.VerifyAudio}
}

// moduleOptions keeps the values the media type declares a choice for, one of its own options each; any other is a problem.
func (s *Server) moduleOptions(mediaType string, given map[string]string) (map[string]string, config.Problems) {
	info, _ := s.mediaTypeInfo(mediaType)
	var problems config.Problems
	kept := map[string]string{}
	for key, value := range given {
		allowed := false
		declared := false
		for _, setting := range info.FileSettings {
			if setting.Key != key || len(setting.Options) == 0 {
				continue
			}
			declared = true
			for _, option := range setting.Options {
				allowed = allowed || option == value
			}
		}
		switch {
		case !declared:
			problems = append(problems, config.Problem{Path: "module_options." + key, Value: value, Expectation: "a setting this media type declares"})
		case !allowed:
			problems = append(problems, config.Problem{Path: "module_options." + key, Value: value, Expectation: "one of the setting's options"})
		default:
			kept[key] = value
		}
	}
	return kept, problems
}

// monitorsNewSeasons and titleRequiredOf read the TV module's two keys from the library's saved values by their ids.
func monitorsNewSeasons(category settings.Category) bool {
	raw, saved := category.SavedLibraryValue(settings.MonitorNewSeasonsKeyID)
	return !saved || raw != "false"
}

func titleRequiredOf(category settings.Category) string {
	var value string
	if raw, saved := category.SavedLibraryValue(settings.EpisodeTitleRequiredKeyID); saved && json.Unmarshal([]byte(raw), &value) == nil {
		return value
	}
	return string(settings.TitleRequiredAlways)
}
