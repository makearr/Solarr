package settings

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
	"github.com/makearr/Solarr/internal/platform/config"
)

// priority is the priority settings a document names, for one check; what it leaves out holds a value that passes.
func (e ScalarSettingsEntry) priority() PrioritySettings {
	priority := PrioritySettings{NewReleaseDays: 1, RSSFreshHours: e.RSSFreshHours, SearchesPerHour: e.AutomaticSearchesPerHour}
	if e.hasAll(settingsGroups[2]) {
		priority.UserRequestWeight, priority.NewReleaseWeight = e.PriorityUserRequestWeight, e.PriorityNewReleaseWeight
		priority.GapWeight, priority.UpgradeWeight = e.PriorityGapWeight, e.PriorityUpgradeWeight
		priority.NewReleaseDays = e.PriorityNewReleaseDays
	}
	if shares := e.RequestShares; shares != nil {
		priority.RequestShares = &RequestShares{User: shares.User, Fresh: shares.Fresh, Background: shares.Background}
	}
	return priority
}

// metadata is the metadata settings a document names, for one check; an absent user agent keeps the stored one.
func (e ScalarSettingsEntry) metadata() MetadataSettings {
	metadata := MetadataSettings{
		BrainzMashUserAgent: cmp.Or(e.BrainzMashUserAgent, DefaultBrainzMashUserAgent), SourceOrder: e.MetadataSourceOrder,
		PeopleBackfillPerRun: e.MetadataPeopleBackfillPerRun,
	}
	for _, list := range []struct {
		from *[]string
		to   *[]string
	}{{e.MetadataCoverSources, &metadata.CoverSources}, {e.MetadataTVSources, &metadata.TVSources}, {e.MetadataMovieSources, &metadata.MovieSources}} {
		if list.from != nil {
			*list.to = *list.from
		}
	}
	if grace := e.AvailabilityGraceHours; grace != nil {
		metadata.AvailabilityGrace = &AvailabilityGraceHours{High: grace.High, Medium: grace.Medium, Low: grace.Low}
	}
	return metadata
}

// mediaType is the type the profile judges; the unstated one is left out of an export.
func (e QualityProfileEntry) mediaType() string { return cmp.Or(e.MediaType, UnstatedProfileMediaType) }

func (e LanguageProfileEntry) profile() LanguageProfile {
	return LanguageProfile{
		Name: e.Name, AudioPreferred: e.AudioPreferred, AudioRequired: e.AudioRequired, SubtitlePreferred: e.SubtitlePreferred,
		SubtitleRequired: e.SubtitleRequired, PreferOriginalAudio: e.PreferOriginalAudio, RejectDubbed: e.RejectDubbed,
	}
}

// ownProblems checks what the entry says by itself, as the setters of the same values do.
func (e CategoryEntry) ownProblems() config.Problems {
	problems := validateRules(e.Rules)
	if split := e.SearchSplit; split != nil {
		problems = append(problems, validateSplitWeights(SearchSplit{New: split.New, Gap: split.Gap, Upgrade: split.Upgrade})...)
	}
	if e.Naming != nil {
		if err := validateRenameMode(e.Naming.profile()); err != nil {
			problems = append(problems, config.Problem{Path: "naming.rename_existing", Value: e.Naming.RenameExisting, Expectation: "never, on_request or automatic"})
		}
	}
	return append(problems, sourceProblems("metadata_sources", e.MediaType, e.MetadataSources)...)
}

// sourceProblems checks a provider order in a document. A local provider is accepted: whether the library is mapped to its
// server is decided when the order is read.
func sourceProblems(path, mediaType string, sources []string) config.Problems {
	var problems config.Problems
	for index, source := range sources {
		if !validSourceFor(mediaType, source) || slices.Index(sources, source) != index {
			problems = append(problems, config.Problem{Path: fmt.Sprintf("%s[%d]", path, index), Value: source, Expectation: "a provider of " + mediaType + " libraries, once"})
		}
	}
	return problems
}

// profileProblems checks that every name is a quality profile of the document that judges the media type.
func (d Document) profileProblems(path, mediaType string, names []string) config.Problems {
	var problems config.Problems
	for _, name := range names {
		index := slices.IndexFunc(d.QualityProfiles, func(profile QualityProfileEntry) bool { return profile.Name == name })
		switch {
		case index < 0:
			problems = append(problems, config.Problem{Path: path, Value: name, Expectation: "a name also listed under quality_profiles"})
		case d.QualityProfiles[index].mediaType() != mediaType:
			problems = append(problems, config.Problem{Path: path, Value: name, Expectation: "a quality profile for " + mediaType})
		}
	}
	return problems
}

func (d Document) typeDefaultProblems(targets, languages map[string]bool) config.Problems {
	var problems config.Problems
	for _, mediaType := range slices.Sorted(maps.Keys(d.TypeDefaults)) {
		entry, where := d.TypeDefaults[mediaType], "type_defaults."+mediaType
		if !slices.Contains(MediaTypes, mediaType) {
			problems = append(problems, config.Problem{Path: where, Value: mediaType, Expectation: "a media type"})
			continue
		}
		problems = append(problems, sourceProblems(where+".metadata_sources", mediaType, entry.MetadataSources)...)
		problems = append(problems, d.profileProblems(where+".quality_profiles", mediaType, entry.QualityProfiles)...)
		if entry.QualityTarget != "" && !targets[TargetFamily(mediaType)+"\x00"+entry.QualityTarget] {
			problems = append(problems, config.Problem{Path: where + ".quality_target", Value: entry.QualityTarget, Expectation: "a name also listed under quality_targets"})
		}
		if entry.LanguageProfile != "" && !languages[entry.LanguageProfile] {
			problems = append(problems, config.Problem{Path: where + ".language_profile", Value: entry.LanguageProfile, Expectation: "a name also listed under language_profiles"})
		}
	}
	return problems
}

// conflictsWith is what only the instance can tell: a name that means something else here, a root folder another library
// holds, a library_of that exists nowhere.
func (d Document) conflictsWith(snapshot *Snapshot) config.Problems {
	var problems config.Problems
	for index, profile := range d.QualityProfiles {
		for _, held := range snapshot.QualityProfiles() {
			if held.Name == profile.Name && held.MediaType != profile.mediaType() {
				problems = append(problems, config.Problem{Path: fmt.Sprintf("quality_profiles[%d].name", index), Value: profile.Name, Expectation: "a name not used here by a profile for " + held.MediaType})
			}
		}
	}
	for index, category := range d.Categories {
		where := fmt.Sprintf("categories[%d]", index)
		library := cmp.Or(category.LibraryOf, category.key())
		if of := category.LibraryOf; of != "" {
			listed := slices.ContainsFunc(d.Categories, func(other CategoryEntry) bool { return other.LibraryOf == "" && other.key() == of })
			if head, found := snapshot.categoryByPortableKey(of); !listed && (!found || head.LibraryID != 0) {
				problems = append(problems, config.Problem{Path: where + ".library_of", Value: of, Expectation: "the media_type/name of a library listed here or in the instance"})
			}
		}
		for rootIndex, attached := range category.Roots {
			if owner, held := snapshot.rootOwner(attached.Path); held && owner != library {
				problems = append(problems, config.Problem{Path: fmt.Sprintf("%s.roots[%d].path", where, rootIndex), Value: attached.Path, Expectation: "a root folder no other library holds (it belongs to " + owner + ")"})
			}
		}
	}
	return problems
}

// categoryByPortableKey finds a category by its name in an exported document.
func (s *Snapshot) categoryByPortableKey(key string) (Category, bool) {
	index := slices.IndexFunc(s.categories, func(category Category) bool { return s.portableCategoryKey(category) == key })
	if index < 0 {
		return Category{}, false
	}
	return s.categories[index], true
}

// rootOwner is the library a root folder belongs to, by its name in an exported document.
func (s *Snapshot) rootOwner(path string) (string, bool) {
	for _, attachment := range s.categoryRoot {
		if s.rootFolderByID[attachment.RootFolderID].Path != path {
			continue
		}
		if library, found := s.Category(s.LibraryOf(attachment.CategoryID)); found {
			return s.portableCategoryKey(library), true
		}
	}
	return "", false
}

// exportedTypeDefaults names what each media type's defaults hold; a row that is gone is left out.
func (s *Snapshot) exportedTypeDefaults() map[string]TypeDefaultsEntry {
	out := map[string]TypeDefaultsEntry{}
	for mediaType, defaults := range s.typeDefaultsAll() {
		entry := TypeDefaultsEntry{MetadataSources: defaults.MetadataSources, QualityTargetAuto: defaults.TargetAuto}
		for _, id := range defaults.QualityProfileIDs {
			if profile, found := s.QualityProfile(id); found {
				entry.QualityProfiles = append(entry.QualityProfiles, profile.Name)
			}
		}
		if target, found := s.QualityTarget(derefInt64(defaults.TargetID)); found {
			entry.QualityTarget = target.Name
		}
		if profile, found := s.LanguageProfile(derefInt64(defaults.LanguageProfileID)); found {
			entry.LanguageProfile = profile.Name
		}
		out[mediaType] = entry
	}
	return out
}

// typeDefaults is held with the media types the document names replaced.
func (d Document) typeDefaults(held map[string]TypeDefaults, profiles, targets, languages map[string]int64) map[string]TypeDefaults {
	for mediaType, entry := range d.TypeDefaults {
		defaults := TypeDefaults{MetadataSources: entry.MetadataSources, TargetAuto: entry.QualityTargetAuto && entry.QualityTarget == ""}
		for _, name := range entry.QualityProfiles {
			defaults.QualityProfileIDs = append(defaults.QualityProfileIDs, profiles[name])
		}
		if id, named := targets[TargetFamily(mediaType)+"\x00"+entry.QualityTarget]; named {
			defaults.TargetID = &id
		}
		if id, named := languages[entry.LanguageProfile]; named {
			defaults.LanguageProfileID = &id
		}
		held[mediaType] = defaults
	}
	return held
}

// importCategoryExtras writes a category's own provider order and its music switches, each only when the document names it.
func importCategoryExtras(ctx context.Context, queries *settingsdb.Queries, id int64, category CategoryEntry) error {
	if len(category.MetadataSources) > 0 {
		if err := storeMetadataSources(ctx, queries, id, category.MetadataSources); err != nil {
			return fmt.Errorf("metadata sources: %w", err)
		}
	}
	if category.PreferAdvisory != "" {
		if err := queries.SetCategoryAdvisory(ctx, settingsdb.SetCategoryAdvisoryParams{CategoryID: id, Prefer: string(category.PreferAdvisory)}); err != nil {
			return fmt.Errorf("advisory preference: %w", err)
		}
	}
	if category.BootlegOnly {
		if err := queries.SetCategoryBootlegOnly(ctx, id); err != nil {
			return fmt.Errorf("bootleg-only releases: %w", err)
		}
	}
	if category.MusicVideos != nil {
		if err := queries.SetCategoryMusicVideos(ctx, settingsdb.SetCategoryMusicVideosParams{CategoryID: id, Enabled: boolToInt(*category.MusicVideos)}); err != nil {
			return fmt.Errorf("music videos: %w", err)
		}
	}
	return nil
}
