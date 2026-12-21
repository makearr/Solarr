package apiserver

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/config"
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
	if err := s.auth.Settings.SetLibrarySettings(r.Context(), id, changes); err != nil {
		var problems config.Problems
		if errors.As(err, &problems) {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest,
				"The library settings have problems", problems.Report("the library settings", "Nothing was changed."))
			return
		}
		writeError(w, s.logger, err)
		return
	}
	s.afterLibrarySettings(r, category, id)
	writeJSON(w, s.logger, http.StatusOK, s.librarySettingsView(category.ID, category.MediaType))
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
	for _, def := range settings.LibrarySettingDefs() {
		if !def.AppliesTo(mediaType) || def.Ref != "" {
			continue
		}
		name, help, labels := def.Name, def.Help, def.ChoiceLabels
		if def.Declared != "" {
			worded, offered := fileSetting(info, def.Declared)
			if !offered {
				continue
			}
			name, help = worded.Label, worded.Help
			if len(worded.Options) > 0 {
				labels = map[string]string{}
				for _, option := range worded.Options {
					labels[option.Key] = option.Label
				}
			}
		}
		raw, isSaved := saved[def.Key]
		if !isSaved {
			raw = inheritedValue(def, info)
		}
		var value, defaultValue any
		_ = json.Unmarshal([]byte(raw), &value)
		_ = json.Unmarshal([]byte(def.Default), &defaultValue)
		entry := gen.LibrarySettingDefinition{
			Key: def.Key, Name: name, Help: help, Section: def.Section, Kind: gen.LibrarySettingDefinitionKind(def.Kind),
			Tier: gen.LibrarySettingDefinitionTier(def.Tier), Default: defaultValue, Value: value,
		}
		if def.Card != "" {
			entry.Card, entry.Rank = &def.Card, &def.Rank
		}
		if def.ShowWhen != "" {
			entry.ShowWhen = &def.ShowWhen
		}
		if len(labels) > 0 {
			entry.ChoiceLabels = &labels
		}
		if len(def.Choices) > 0 {
			entry.Choices = &def.Choices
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
