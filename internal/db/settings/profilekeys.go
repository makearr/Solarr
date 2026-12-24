package settings

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
)

// The profiles a library points at, held as library settings so that deleting a profile can ask which libraries use it.
// They are set through the library's quality and language pages and the YAML export's own names, never by the settings API.
var (
	QualityProfilesKey = NewLibraryKey(LibrarySettingDef{
		Key: "quality.profiles", Tier: TierNormal, Section: "profiles", OwnYAML: true, Ref: RefQualityProfile,
	}, []int64{})
	CutoffProfileKey = NewLibraryKey(LibrarySettingDef{
		Key: "quality.cutoff_profile", Tier: TierNormal, Section: "profiles", OwnYAML: true, Ref: RefQualityProfile, Nullable: true, Min: 1,
	}, (*int64)(nil))
	LanguageProfileKey = NewLibraryKey(LibrarySettingDef{
		Key: "quality.language_profile", Tier: TierNormal, Section: "profiles", OwnYAML: true, Ref: RefLanguageProfile, Nullable: true, Min: 1,
	}, (*int64)(nil))
)

// The kinds of row a library setting can point at.
const (
	RefQualityProfile  = "quality_profile"
	RefLanguageProfile = "language_profile"
)

// withProfileRefs fills the profile fields of each category from what its library saved.
func withProfileRefs(categories []Category, saved map[int64]map[string]string) []Category {
	snapshot := &Snapshot{librarySettings: saved}
	for i := range categories {
		id := categories[i].ID
		categories[i].QualityProfileIDs = nil
		if ids := GetLibrary(snapshot, id, QualityProfilesKey); len(ids) > 0 {
			categories[i].QualityProfileIDs = slices.Clone(ids)
		}
		categories[i].QualityProfileID = nil
		if len(categories[i].QualityProfileIDs) > 0 {
			first := categories[i].QualityProfileIDs[0]
			categories[i].QualityProfileID = &first
		}
		categories[i].QualityCutoffID = GetLibrary(snapshot, id, CutoffProfileKey)
		categories[i].LanguageProfileID = GetLibrary(snapshot, id, LanguageProfileKey)
	}
	return categories
}

// LibrariesUsing counts the libraries that hold the id under any key pointing at the kind of row.
func (s *Snapshot) LibrariesUsing(ref string, id int64) int64 {
	var keys []string
	for _, def := range allLibraryDefs() {
		if def.Ref == ref {
			keys = append(keys, def.Key)
		}
	}
	var count int64
	for _, saved := range s.librarySettings {
		for _, key := range keys {
			if holdsID(saved[key], id) {
				count++
				break
			}
		}
	}
	return count
}

// choosing counts the libraries, and the media types whose defaults, name the profile.
func (s *Snapshot) choosing(ref string, id int64) []Reference {
	var types int64
	for _, defaults := range s.typeDefaultsAll() {
		if ref == RefQualityProfile && slices.Contains(defaults.QualityProfileIDs, id) || ref == RefLanguageProfile && derefInt64(defaults.LanguageProfileID) == id {
			types++
		}
	}
	return countedReferences(Reference{"categories", s.LibrariesUsing(ref, id)}, Reference{"defaults of a media type", types})
}

// holdsID reports whether a saved value, one id or a list of them, contains the id.
func holdsID(raw string, id int64) bool {
	var list []int64
	if json.Unmarshal([]byte(raw), &list) == nil {
		return slices.Contains(list, id)
	}
	var single *int64
	return json.Unmarshal([]byte(raw), &single) == nil && single != nil && *single == id
}

// storeQualityList saves a library's ordered profiles, dropping a cutoff that is no longer among them.
func storeQualityList(ctx context.Context, queries *settingsdb.Queries, categoryID int64, profileIDs []int64, cutoffID *int64) error {
	if err := putLibrarySetting(ctx, queries, categoryID, QualityProfilesKey.def.Key, profileIDs); err != nil {
		return err
	}
	if cutoffID != nil && !slices.Contains(profileIDs, *cutoffID) {
		cutoffID = nil
	}
	return putLibrarySetting(ctx, queries, categoryID, CutoffProfileKey.def.Key, cutoffID)
}

// storeLanguageProfile saves or clears (nil) a library's own language profile.
func storeLanguageProfile(ctx context.Context, queries *settingsdb.Queries, categoryID int64, profileID *int64) error {
	return putLibrarySetting(ctx, queries, categoryID, LanguageProfileKey.def.Key, profileID)
}
