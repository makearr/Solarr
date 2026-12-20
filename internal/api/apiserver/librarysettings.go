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
	writeJSON(w, s.logger, http.StatusOK, s.librarySettingsView(category.ID, category.MediaType))
}

func (s *Server) librarySettingsView(categoryID int64, mediaType string) gen.LibrarySettings {
	saved := s.auth.Settings.Snapshot().LibrarySettingValues(categoryID)
	view := gen.LibrarySettings{Settings: []gen.LibrarySettingDefinition{}}
	for _, def := range settings.LibrarySettingDefs() {
		if !def.AppliesTo(mediaType) || def.Ref != "" {
			continue
		}
		raw, isSaved := saved[def.Key]
		if !isSaved {
			raw = def.Default
		}
		var value, defaultValue any
		_ = json.Unmarshal([]byte(raw), &value)
		_ = json.Unmarshal([]byte(def.Default), &defaultValue)
		entry := gen.LibrarySettingDefinition{
			Key: def.Key, Name: def.Name, Help: def.Help, Section: def.Section, Kind: gen.LibrarySettingDefinitionKind(def.Kind),
			Tier: gen.LibrarySettingDefinitionTier(def.Tier), Default: defaultValue, Value: value,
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
