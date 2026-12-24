package apiserver

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
)

// GetLibrarySettings answers the registered per-library settings that apply to a library, with their values.
func (s *Server) GetLibrarySettings(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	category, err := s.libraryFor(r, id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, s.librarySettingsView(category.ID, category.MediaType))
}

// PatchLibrarySettings changes the named keys of a library; every problem is reported at once.
func (s *Server) PatchLibrarySettings(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	category, err := s.libraryFor(r, id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	var body gen.LibrarySettingsPatch
	if !s.decodeBody(w, r, maxImportBody, &body, "the request body could not be read") {
		return
	}
	changes := make(map[string]json.RawMessage, len(body.Values))
	for key, value := range body.Values {
		changes[key], _ = json.Marshal(value)
	}
	limitsAccess := slices.ContainsFunc(slices.Collect(maps.Keys(changes)), func(key string) bool { return strings.HasPrefix(key, accessSection+".") })
	if limitsAccess && s.auth.Settings.Snapshot().LibraryOf(id) != id {
		s.badRequest(w, "the maximum rating is set on the library, not on one of its further media types")
		return
	}
	if err := s.auth.Settings.SetLibrarySettings(r.Context(), id, changes); err != nil {
		s.writeSettingsProblem(w, err, "The library settings have problems", "the library settings", "Nothing was changed.")
		return
	}
	if limitsAccess {
		if err := s.applyRatingLimit(r.Context(), id); err != nil {
			writeError(w, s.logger, err)
			return
		}
	}
	s.afterLibrarySettings(r, category, id)
	writeJSON(w, s.logger, http.StatusOK, s.librarySettingsView(category.ID, category.MediaType))
}

// accessSection holds the keys every media type of a library shares.
const accessSection = "access"

// applyRatingLimit carries a library's changed limit to its further media types and has its items planned again.
func (s *Server) applyRatingLimit(ctx context.Context, library int64) error {
	if err := s.auth.Settings.SyncLibrary(ctx, library); err != nil {
		return err
	}
	if s.replanning == nil {
		return nil
	}
	for _, category := range s.auth.Settings.Snapshot().LibraryCategories(library) {
		if err := s.replanning.MarkLibraryDirty(ctx, category.ID); err != nil {
			return err
		}
	}
	return nil
}

// afterLibrarySettings starts what a changed key asks for: switching the Jellyfin and Kodi files on writes them now.
func (s *Server) afterLibrarySettings(r *http.Request, before settings.Category, id int64) {
	now, err := s.libraryFor(r, id)
	if err != nil || before.FileManagement.MediaServerFiles || !now.FileManagement.MediaServerFiles || s.scheduler == nil {
		return
	}
	if err := s.scheduler.RunNow(r.Context(), mediaServerFilesTaskKey, false); err != nil {
		s.logger.InfoContext(r.Context(), "jellyfin/kodi files after switching them on not started", "error", err)
	}
}

func (s *Server) librarySettingsView(categoryID int64, mediaType string) gen.LibrarySettings {
	saved := s.auth.Settings.Snapshot().LibrarySettingValues(categoryID)
	view := gen.LibrarySettings{Settings: []gen.LibrarySettingDefinition{}}
	info, _ := s.mediaTypeInfo(mediaType)
	isMember := s.auth.Settings.Snapshot().LibraryOf(categoryID) != categoryID
	for _, def := range settings.LibrarySettingDefs() {
		if !def.AppliesTo(mediaType) || def.Ref != "" || def.Section == accessSection && (!info.Ratings || isMember) {
			continue
		}
		var text *string
		choices := def.Choices
		if scanSetting, scans := strings.CutPrefix(def.Key, "monitoring."); scans && scanSetting != "release_types" {
			if scanSetting != info.ScanMonitor.Setting {
				continue
			}
			text, choices = &info.ScanMonitor.Text, info.ScanMonitor.Options
		}
		if def.Declared != "" {
			declared, offered := fileSetting(info, def.Declared)
			if !offered {
				continue
			}
			text = &declared.Text
		}
		raw, isSaved := saved[def.Key]
		if !isSaved {
			raw = inheritedValue(def, info)
		}
		var value, defaultValue any
		_ = json.Unmarshal([]byte(raw), &value)
		_ = json.Unmarshal([]byte(def.Default), &defaultValue)
		entry := gen.LibrarySettingDefinition{
			Key: def.Key, Text: text, Section: def.Section, Kind: gen.LibrarySettingDefinitionKind(def.Kind),
			Tier: gen.LibrarySettingDefinitionTier(def.Tier), Default: defaultValue, Value: value,
		}
		if page := librarySettingPage(def.Key, def.Section); page != "" {
			entry.Page = &page
		}
		if def.Card != "" {
			entry.Card, entry.Rank = &def.Card, &def.Rank
		}
		if def.ShowWhen != "" {
			entry.ShowWhen = &def.ShowWhen
		}
		if len(choices) > 0 {
			entry.Choices = &choices
		}
		if def.Kind == settings.KindInt {
			entry.Min = &def.Min
			if def.Max > def.Min {
				entry.Max = &def.Max
			}
		}
		view.Settings = append(view.Settings, entry)
	}
	return view
}

func fileSetting(info MediaTypeInfo, key string) (FileSetting, bool) {
	for _, setting := range info.FileSettings {
		if setting.Key == key {
			return setting, true
		}
	}
	return FileSetting{}, false
}

// inheritedValue is what a library without a saved value uses: the key's default, or for a key it leaves unset the media type's.
func inheritedValue(def settings.LibrarySettingDef, info MediaTypeInfo) string {
	var value any
	switch def.Key {
	case settings.ImportExtraFilesKey.Def().Key:
		value = info.ExtraFiles.Import != nil && *info.ExtraFiles.Import
	case settings.ExtraFileExtensionsKey.Def().Key:
		value = append([]string{}, info.ExtraFiles.Extensions...)
	default:
		return def.Default
	}
	encoded, _ := json.Marshal(value)
	return string(encoded)
}
