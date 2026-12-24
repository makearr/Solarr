package settings_test

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"

	"github.com/makearr/Solarr/internal/db/settings"
)

// throughYAML is what a document reads as after a person saved it to a file.
func throughYAML(t *testing.T, document settings.Document) settings.Document {
	t.Helper()
	encoded, err := yaml.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	var decoded settings.Document
	if err := yaml.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}

// What a library inherits is exported once, with its media type, and is still inherited after the import.
func TestDocument_RoundTrips_WhatALibraryInheritsStaysInherited(t *testing.T) {
	cache, fake := newCache(t)
	mustCategory(t, cache, "music", "Music", 10)
	own := mustCategory(t, cache, "music", "Concerts", 20)
	profile, err := cache.CreateQualityProfile(t.Context(), "Lossless first", `{"require":{},"compare":["lossless"]}`, `{"min_delta":15}`)
	if err != nil {
		t.Fatal(err)
	}
	language, err := cache.CreateLanguageProfile(t.Context(), settings.LanguageProfile{Name: "English", AudioPreferred: []string{"en"}})
	if err != nil {
		t.Fatal(err)
	}
	var target settings.QualityTarget
	for _, one := range cache.Snapshot().QualityTargets() {
		if one.MediaType == "music" {
			target = one
		}
	}
	defaults := settings.TypeDefaults{QualityProfileIDs: []int64{profile.ID}, LanguageProfileID: &language.ID, TargetID: &target.ID, MetadataSources: []string{"musicbrainz", "wikidata"}}
	if err := cache.SetTypeDefaults(t.Context(), fake, "music", defaults); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetCategoryMetadataSources(t.Context(), own.ID, []string{"brainzmash"}); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetCategoryIncludeBootlegOnly(t.Context(), own.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetCategoryMusicVideos(t.Context(), own.ID, true); err != nil {
		t.Fatal(err)
	}

	if err := cache.SetCategoryPreferAdvisory(t.Context(), own.ID, settings.AdvisoryClean); err != nil {
		t.Fatal(err)
	}

	fresh, freshClock := newCache(t)
	if err := fresh.Import(t.Context(), freshClock, netip.Addr{}, throughYAML(t, cache.Export())); err != nil {
		t.Fatal(err)
	}
	for _, got := range fresh.Snapshot().Categories() {
		if !got.QualityProfilesInherited || !got.QualityTargetInherited || !got.LanguageProfileInherited ||
			got.QualityTarget == nil || got.QualityTarget.Name != target.Name || len(got.QualityProfileIDs) != 1 || got.LanguageProfileID == nil {
			t.Errorf("%s no longer follows its type: %+v", got.Name, got)
		}
		if clean := got.PreferAdvisory == settings.AdvisoryClean; clean != (got.Name == "Concerts") {
			t.Errorf("%s: preference %q", got.Name, got.PreferAdvisory)
		}
		if isOwn := got.Name == "Concerts"; got.IncludeBootlegOnly != isOwn || got.MusicVideos != isOwn || slices.Equal(got.MetadataSources, []string{"brainzmash"}) != isOwn {
			t.Errorf("%s: sources %v, bootlegs %v, videos %v", got.Name, got.MetadataSources, got.IncludeBootlegOnly, got.MusicVideos)
		}
	}
	if got := fresh.Snapshot().TypeMetadataSources("music", ""); !slices.Equal(got, defaults.MetadataSources) {
		t.Errorf("the type's sources = %v, want %v", got, defaults.MetadataSources)
	}
}

// The types of one library may share a root folder, so an instance's own export has to import.
func TestDocument_RoundTrips_ARootSharedByTheTypesOfOneLibrary(t *testing.T) {
	cache, _ := newCache(t)
	shows := mustCategory(t, cache, "tv", "Anime", 10)
	movies, err := cache.AddLibraryType(t.Context(), shows.ID, "movie", "")
	if err != nil {
		t.Fatal(err)
	}
	root := mustRoot(t, cache, "/media/anime", "")
	attach(t, cache, shows.ID, root.ID, 0, 1, true)
	attach(t, cache, movies.ID, root.ID, 0, 1, true)
	fresh, freshClock := newCache(t)
	exported := throughYAML(t, cache.Export())
	for range 2 {
		if err := fresh.Import(t.Context(), freshClock, netip.Addr{}, exported); err != nil {
			t.Fatal(err)
		}
	}
	if got := fresh.Snapshot().CategoryRoots(); len(got) != 2 {
		t.Errorf("attachments = %+v, want both types on the folder", got)
	}
}

func TestImport_RefusesWhatTheInstanceHoldsOtherwise(t *testing.T) {
	cache, fake := newCache(t)
	music := mustCategory(t, cache, "music", "Music", 10)
	attach(t, cache, music.ID, mustRoot(t, cache, "/media/music", "").ID, 0, 1, true)
	if _, err := cache.CreateQualityProfile(t.Context(), "Mine", `{"require":{}}`, `{}`); err != nil {
		t.Fatal(err)
	}
	library := func(change func(*settings.CategoryEntry)) settings.Document {
		entry := settings.CategoryEntry{MediaType: "tv", Name: "Shows"}
		change(&entry)
		return settings.Document{Version: 1, Categories: []settings.CategoryEntry{entry}, Roots: []settings.RootEntry{{Path: "/media/music"}}}
	}
	named := library(func(*settings.CategoryEntry) {})
	named.QualityProfiles = []settings.QualityProfileEntry{{Name: "Mine", MediaType: "tv", Rules: `{"require":{}}`, Upgrade: `{}`}}
	mismatched := library(func(entry *settings.CategoryEntry) { entry.QualityProfiles = []string{"Songs"} })
	mismatched.QualityProfiles = []settings.QualityProfileEntry{{Name: "Songs", Rules: `{"require":{}}`, Upgrade: `{}`}}
	for want, document := range map[string]settings.Document{
		"categories[0].roots[0].path": library(func(entry *settings.CategoryEntry) {
			entry.Roots = []settings.AttachedRoot{{Path: "/media/music", Weight: 1, AcceptsNew: true}}
		}),
		"categories[0].library_of":          library(func(entry *settings.CategoryEntry) { entry.LibraryOf = "tv/Nothing" }),
		"categories[0].search_split_gap":    library(func(entry *settings.CategoryEntry) { entry.SearchSplit = &settings.SearchSplitEntry{Gap: -1} }),
		"categories[0].rules[0]":            library(func(entry *settings.CategoryEntry) { entry.Rules = []settings.LibraryRule{{}} }),
		"categories[0].metadata_sources[0]": library(func(entry *settings.CategoryEntry) { entry.MetadataSources = []string{"musicbrainz"} }),
		"categories[0].naming.rename_existing": library(func(entry *settings.CategoryEntry) {
			entry.Naming = &settings.NamingEntry{RenameExisting: "sometimes"}
		}),
		"categories[0].quality_profiles":  mismatched,
		"quality_profiles[0].name":        named,
		"type_defaults.tv.quality_target": {Version: 1, TypeDefaults: map[string]settings.TypeDefaultsEntry{"tv": {QualityTarget: "Nothing"}}},
		"discover.min_rating":             {Version: 1, Discover: &settings.DiscoverEntry{ClassicAgeYears: 20, MinRating: 11}},
	} {
		err := cache.Import(t.Context(), fake, netip.Addr{}, document)
		if err == nil || !strings.Contains(fmt.Sprint(err), want) {
			t.Errorf("%s: import = %v, want it refused there", want, err)
		}
	}
	if got := cache.Snapshot().Categories(); len(got) != 1 {
		t.Errorf("a refused import left %d libraries", len(got))
	}
}

// A category an import creates is granted as one made in the interface is.
func TestImport_GrantsTheNewLibraryPermission(t *testing.T) {
	cache, fake := newCache(t)
	limits := cache.DefaultLimits(settings.RoleReadonly)
	limits.NewLibraryPermission = settings.PermissionRead
	user, err := cache.CreateAccount(t.Context(), fake, settings.NewAccount{Username: "guest", PasswordHash: "x", Role: settings.RoleReadonly, Limits: limits})
	if err != nil {
		t.Fatal(err)
	}
	document := settings.Document{Version: 1, Categories: []settings.CategoryEntry{{MediaType: "music", Name: "Music"}}}
	if err := cache.Import(t.Context(), fake, netip.Addr{}, document); err != nil {
		t.Fatal(err)
	}
	if got := cache.Snapshot().Permission(user.ID, cache.Snapshot().Categories()[0].ID); got != settings.PermissionRead {
		t.Errorf("access = %q, want the read the account gets on new libraries", got)
	}
}
