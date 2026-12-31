package settings

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
	"github.com/makearr/Solarr/internal/platform/config"
)

// LibraryValue is what a library setting holds: a switch, a whole number or a word.
type LibraryValue interface {
	~bool | ~int64 | ~string | []string | *bool | *int64 | []int64
}

// LibrarySettingDef is one per-library setting registered once in Go (plan/09 section 13): the single source for the
// API, the settings screen, export and validation. The web catalogue holds its words (librarySetting.<Key>.name). Values live in library_setting; a library without a row holds Default.
type LibrarySettingDef struct {
	Key  string
	Kind SettingKind
	Tier Tier
	// Section is the settings page the key is shown on, by name ("quality").
	Section string
	// MediaTypes limits the key to libraries of these types; nil is every type.
	MediaTypes []string
	// Default is the JSON a library holds without a row.
	Default string
	// Choices are the allowed words of a string key, empty for any, or the values a number key offers among those it allows.
	Choices []string
	// Min and Max bound a number key.
	Min, Max int64
	// Pattern is what a string must match.
	Pattern string
	// Nullable lets the value be null, which is its default: "not set, follow the media type".
	Nullable bool
	// Ref names the kind of row the value points at ("quality_profile"); deleting that row is refused while a library holds its id.
	Ref string
	// Card and Rank place the key on its page: the card it is drawn in and its order there.
	Card string
	Rank int
	// ShowWhen is a key that must be set for this one to be drawn: a switch on, a number not negative.
	ShowWhen string
	// Declared names the media type's File Management setting that offers this key; a type that declares none has no such control.
	Declared string
	// Tidy cleans a list of words and says what is wrong with it.
	Tidy func([]string) ([]string, *config.Problem)
	// OwnYAML keeps the key out of the export's settings: block because the export carries it in an entry of its own.
	OwnYAML bool
}

// LibraryKey is a typed library setting, read as GetLibrary(snapshot, library, key): no string lookups in domain code.
type LibraryKey[T LibraryValue] struct{ def LibrarySettingDef }

// NewLibraryKey registers nothing by itself: a key is reachable by the API once it is listed in libraryKeyDefs.
func NewLibraryKey[T LibraryValue](def LibrarySettingDef, defaultValue T) LibraryKey[T] {
	switch any(defaultValue).(type) {
	case bool, *bool:
		def.Kind = KindBool
	case int64, *int64:
		def.Kind = KindInt
	case []int64:
		def.Kind = KindIDList
	case []string:
		def.Kind = KindStringList
	default:
		def.Kind = KindString
	}
	encoded, _ := json.Marshal(defaultValue)
	def.Default = string(encoded)
	return LibraryKey[T]{def: def}
}

// Def is the key's definition.
func (k LibraryKey[T]) Def() LibrarySettingDef { return k.def }

// maxProtocolDelayMinutes is a week: a longer wait is a filter in all but name.
const maxProtocolDelayMinutes = 7 * 24 * 60

// The delay profile (D16): the other protocol's releases wait after they were posted.
var (
	PreferredProtocolKey = NewLibraryKey(LibrarySettingDef{
		Key: "acquisition.preferred_protocol", Tier: TierNormal, Section: "quality", Choices: []string{"", "usenet", "torrent"},
	}, "")
	ProtocolDelayMinutesKey = NewLibraryKey(LibrarySettingDef{
		Key: "acquisition.protocol_delay_minutes", Tier: TierNormal, Section: "quality", Min: 0, Max: maxProtocolDelayMinutes,
	}, int64(0))
)

// QualityUpgradesKey is Lidarr's "Upgrades Allowed": off, an album with every track is complete. Its own switch sits on
// the Quality page, so it is in no registry-drawn section.
var QualityUpgradesKey = NewLibraryKey(LibrarySettingDef{
	Key: "acquisition.quality_upgrades", Tier: TierNormal, Section: "upgrades",
}, true)

// FuzzySearchKey lets a search that found nothing eligible read titles more loosely and ask with other words; the
// media types that have the second reading register it.
var FuzzySearchKey = NewLibraryKey(LibrarySettingDef{
	Key: "search.fuzzy", Tier: TierNormal, Section: "search",
}, true)

// ClearLeadKey lets a match that is clearly ahead be placed below the commit threshold.
var ClearLeadKey = NewLibraryKey(LibrarySettingDef{
	Key: "identification.clear_lead", Tier: TierNormal, Section: "identification",
}, true)

// How a library with several root folders picks one for a new item (section 11.7).
const (
	RootStrategyMostFreeSpace   = "most_free_space"
	RootStrategyMostFreePercent = "most_free_percent"
	RootStrategyFillOrder       = "fill_order"
	RootStrategyRoundRobin      = "round_robin"
	RootStrategyWeighted        = "weighted"
)

// RootStrategyKey is that choice.
var RootStrategyKey = NewLibraryKey(LibrarySettingDef{
	Key: "storage.root_strategy", Tier: TierNormal, Section: "storage",
	Choices: []string{RootStrategyMostFreeSpace, RootStrategyMostFreePercent, RootStrategyFillOrder, RootStrategyRoundRobin, RootStrategyWeighted},
}, RootStrategyMostFreeSpace)

// SeriesDefaultTypeKey is the type a series added to the library takes when the providers say standard; "" follows the
// library's kind.
var SeriesDefaultTypeKey = NewLibraryKey(LibrarySettingDef{
	Key: "series.default_type", Tier: TierNormal, Section: "identification", MediaTypes: []string{"tv"}, Choices: []string{"", "standard", "anime", "daily"},
}, "")

// CardLibrary is the Edit library dialog.
const CardLibrary = "library"

// Group 1 of the category scalars: what a scan monitors, what a library's searches weigh, who may see it.
var (
	MonitorDiscoveredKey = NewLibraryKey(LibrarySettingDef{
		Key: "monitoring.monitor_discovered", Tier: TierNormal, Section: "monitoring", Card: CardLibrary, Rank: 1, Choices: []string{MonitorDiscoveredMonitored, MonitorDiscoveredUnmonitored, MonitorDiscoveredNone},
	}, MonitorDiscoveredMonitored)
	MonitorReleaseTypesKey = NewLibraryKey(LibrarySettingDef{
		Key: "monitoring.release_types", Tier: TierNormal, Section: "monitoring",
	}, []string{"Album", "EP", "Single"})
	TVMonitorKey = NewLibraryKey(LibrarySettingDef{
		Key: "monitoring.tv_monitor", Tier: TierNormal, Section: "monitoring", Card: CardLibrary, Rank: 1, Choices: []string{TVMonitorExisting, TVMonitorAll, TVMonitorNone},
	}, TVMonitorExisting)
	SearchShareKey = NewLibraryKey(LibrarySettingDef{
		Key: "search.share", Tier: TierAdvanced, Section: "search", Min: 0, Max: maxSearchShare,
	}, int64(1))
	MaxAgeKey = NewLibraryKey(LibrarySettingDef{
		Key: "access.max_age", Tier: TierNormal, Section: "access", Card: CardLibrary, Rank: 2, Min: -1, Max: maxRatingAge,
		Choices: []string{"-1", "0", "7", "10", "12", "13", "14", "16", "17", "18"},
	}, int64(-1))
	AllowUnratedKey = NewLibraryKey(LibrarySettingDef{
		Key: "access.allow_unrated", Tier: TierNormal, Section: "access", Card: CardLibrary, Rank: 3, ShowWhen: "access.max_age",
	}, false)
)

// libraryKeyDefs is every per-library setting; a new key is added here and nowhere else.
var libraryKeyDefs = []LibrarySettingDef{
	PreferredProtocolKey.def, ProtocolDelayMinutesKey.def, QualityUpgradesKey.def, ClearLeadKey.def, RootStrategyKey.def, SeriesDefaultTypeKey.def,
	MonitorDiscoveredKey.def, MonitorReleaseTypesKey.def, TVMonitorKey.def, SearchShareKey.def, MaxAgeKey.def, AllowUnratedKey.def,
	PropersRepacksKey.def, RescanAfterRefreshKey.def, ChangeFileDateKey.def, DeleteEmptyFoldersKey.def,
	CreateEmptyArtistFoldersKey.def, UnmonitorDeletedKey.def, SetPermissionsKey.def, ChmodFolderKey.def, ChownGroupKey.def,
	ImportExtraFilesKey.def, ExtraFileExtensionsKey.def, MediaServerFilesKey.def, SharedFileFallbackKey.def,
	QualityProfilesKey.def, CutoffProfileKey.def, LanguageProfileKey.def,
	WriteIDsToTagsKey.def, ReplaceIDsInTagsKey.def, WriteMetadataToTagsKey.def, EmbedCoverInTagsKey.def, MergeArtistAliasesKey.def,
	NavidromeProfileKey.def, TagCopyLinkedFilesKey.def, TagVerifyAudioKey.def, FillEmptyTagsKey.def, TagClassicalKey.def, TagNamesKey.def,
}

// moduleLibraryDefs are the keys media modules registered for their own libraries, guarded for a late registration.
var (
	moduleLibraryDefsMutex sync.RWMutex
	moduleLibraryDefs      []LibrarySettingDef
)

// RegisterLibrarySettings adds the keys a media module declares for its libraries; a key registered again is replaced,
// keeping the media types both named.
func RegisterLibrarySettings(defs ...LibrarySettingDef) {
	moduleLibraryDefsMutex.Lock()
	defer moduleLibraryDefsMutex.Unlock()
	for _, def := range defs {
		for _, old := range moduleLibraryDefs {
			if old.Key == def.Key && len(def.MediaTypes) > 0 {
				def.MediaTypes = slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(old.MediaTypes), def.MediaTypes...))))
			}
		}
		moduleLibraryDefs = slices.DeleteFunc(moduleLibraryDefs, func(old LibrarySettingDef) bool { return old.Key == def.Key })
		moduleLibraryDefs = append(moduleLibraryDefs, def)
	}
}

func allLibraryDefs() []LibrarySettingDef {
	moduleLibraryDefsMutex.RLock()
	defer moduleLibraryDefsMutex.RUnlock()
	return append(slices.Clone(libraryKeyDefs), moduleLibraryDefs...)
}

// LibrarySettingDefs lists the definitions, ordered by section then key.
func LibrarySettingDefs() []LibrarySettingDef {
	defs := allLibraryDefs()
	slices.SortFunc(defs, func(a, b LibrarySettingDef) int {
		if a.Section != b.Section {
			return strings.Compare(a.Section, b.Section)
		}
		return strings.Compare(a.Key, b.Key)
	})
	return defs
}

func libraryDef(key string) (LibrarySettingDef, bool) {
	for _, def := range allLibraryDefs() {
		if def.Key == key {
			return def, true
		}
	}
	return LibrarySettingDef{}, false
}

// AppliesTo says whether a library of the media type has the key.
func (d LibrarySettingDef) AppliesTo(mediaType string) bool {
	return len(d.MediaTypes) == 0 || slices.Contains(d.MediaTypes, mediaType)
}

// LibrarySettingApplies says whether libraries of the media type have the key.
func LibrarySettingApplies(key, mediaType string) bool {
	def, found := libraryDef(key)
	return found && def.AppliesTo(mediaType)
}

// canonical checks raw against the definition and answers it as the JSON stored; a problem says what is wrong.
func (d LibrarySettingDef) canonical(raw []byte) (string, *config.Problem) {
	problem := func(expectation string) *config.Problem {
		return &config.Problem{Path: d.Key, Value: string(bytes.TrimSpace(raw)), Expectation: expectation}
	}
	if d.Nullable && string(bytes.TrimSpace(raw)) == "null" {
		return "null", nil
	}
	switch d.Kind {
	case KindBool:
		var value bool
		if err := json.Unmarshal(raw, &value); err != nil {
			return "", problem("true or false")
		}
		return strconv.FormatBool(value), nil
	case KindIDList:
		var value []int64
		if err := json.Unmarshal(raw, &value); err != nil {
			return "", problem("a list of ids")
		}
		for _, id := range value {
			if id < 1 {
				return "", problem("ids of one or more")
			}
		}
		if value == nil {
			value = []int64{}
		}
		encoded, _ := json.Marshal(value)
		return string(encoded), nil
	case KindInt:
		var value int64
		if err := json.Unmarshal(raw, &value); err != nil {
			return "", problem("a whole number")
		}
		if value < d.Min || (d.Max > d.Min && value > d.Max) {
			return "", problem(fmt.Sprintf("%d to %d", d.Min, d.Max))
		}
		return strconv.FormatInt(value, 10), nil
	case KindStringList:
		var value []string
		if err := json.Unmarshal(raw, &value); err != nil || (len(value) == 0 && !d.Nullable) {
			return "", problem("a list of one or more words")
		}
		if d.Tidy != nil && value != nil {
			tidied, found := d.Tidy(value)
			if found != nil {
				return "", found
			}
			value = tidied
		}
		encoded, _ := json.Marshal(value)
		return string(encoded), nil
	default:
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return "", problem("text")
		}
		if len(d.Choices) > 0 && !slices.Contains(d.Choices, value) {
			return "", problem("one of: " + fmt.Sprintf("%q", d.Choices))
		}
		if d.Pattern != "" && !regexp.MustCompile(d.Pattern).MatchString(value) {
			return "", problem("text matching " + d.Pattern)
		}
		encoded, _ := json.Marshal(value)
		return string(encoded), nil
	}
}

// GetLibrary reads a library's value of a key: what was saved, else the key's default.
func GetLibrary[T LibraryValue](s *Snapshot, categoryID int64, key LibraryKey[T]) T {
	return decodeLibraryValue(s.librarySettings[categoryID], key)
}

// GetCategory reads a key from a category already in hand, for code that is handed the category and no snapshot.
func GetCategory[T LibraryValue](category Category, key LibraryKey[T]) T {
	return decodeLibraryValue(category.saved, key)
}

// SavedLibraryValue is the JSON a category saved under a key, and whether it saved one; no row means the default.
func (c Category) SavedLibraryValue(key string) (string, bool) {
	raw, saved := c.saved[key]
	return raw, saved
}

func decodeLibraryValue[T LibraryValue](saved map[string]string, key LibraryKey[T]) T {
	var value T
	if raw, found := saved[key.def.Key]; found && json.Unmarshal([]byte(raw), &value) == nil {
		return value
	}
	_ = json.Unmarshal([]byte(key.def.Default), &value)
	return value
}

// LibrarySettingValues are a library's saved values (the keys not at their default) as JSON, by key.
func (s *Snapshot) LibrarySettingValues(categoryID int64) map[string]string {
	return s.librarySettings[categoryID]
}

// withLibrarySettings fills the Category fields the library settings own.
func withLibrarySettings(categories []Category, saved map[int64]map[string]string) []Category {
	snapshot := &Snapshot{librarySettings: saved}
	for i := range categories {
		categories[i].saved = saved[categories[i].ID]
		categories[i].PreferredProtocol = GetLibrary(snapshot, categories[i].ID, PreferredProtocolKey)
		categories[i].ProtocolDelayMinutes = GetLibrary(snapshot, categories[i].ID, ProtocolDelayMinutesKey)
		categories[i].QualityUpgrades = GetLibrary(snapshot, categories[i].ID, QualityUpgradesKey)
		categories[i].MonitorDiscovered = GetLibrary(snapshot, categories[i].ID, MonitorDiscoveredKey)
		categories[i].MonitorReleaseTypes = GetLibrary(snapshot, categories[i].ID, MonitorReleaseTypesKey)
		categories[i].TVMonitor = GetLibrary(snapshot, categories[i].ID, TVMonitorKey)
		categories[i].SearchShare = GetLibrary(snapshot, categories[i].ID, SearchShareKey)
		categories[i].AllowUnrated = GetLibrary(snapshot, categories[i].ID, AllowUnratedKey)
		categories[i].MaxAge = nil
		if age := GetLibrary(snapshot, categories[i].ID, MaxAgeKey); age >= 0 {
			categories[i].MaxAge = &age
		}
	}
	return categories
}

func groupLibrarySettings(rows []settingsdb.LibrarySetting) map[int64]map[string]string {
	saved := make(map[int64]map[string]string)
	for _, row := range rows {
		if saved[row.CategoryID] == nil {
			saved[row.CategoryID] = make(map[string]string)
		}
		saved[row.CategoryID][row.Key] = row.ValueJson
	}
	return saved
}

// CheckLibrarySettings validates a change of one library's settings against the registry, answering each value as stored.
func CheckLibrarySettings(mediaType string, changes map[string]json.RawMessage) (map[string]string, config.Problems) {
	var problems config.Problems
	checked := make(map[string]string, len(changes))
	for key, raw := range changes {
		def, found := libraryDef(key)
		if !found {
			problems = append(problems, config.Problem{Path: key, Value: string(raw), Expectation: "a registered library setting"})
			continue
		}
		if def.Ref != "" {
			problems = append(problems, config.Problem{Path: key, Value: string(raw), Expectation: "set through the library's profiles, not as a setting"})
			continue
		}
		if !def.AppliesTo(mediaType) {
			problems = append(problems, config.Problem{Path: key, Value: string(raw), Expectation: "a setting of " + fmt.Sprintf("%v", def.MediaTypes) + " libraries"})
			continue
		}
		canonical, problem := def.canonical(raw)
		if problem != nil {
			problems = append(problems, *problem)
			continue
		}
		checked[key] = canonical
	}
	slices.SortFunc(problems, func(a, b config.Problem) int { return strings.Compare(a.Path, b.Path) })
	return checked, problems
}

// StoreLibrarySettings writes checked values of one library: a value at its default deletes the row.
func StoreLibrarySettings(ctx context.Context, queries *settingsdb.Queries, categoryID int64, checked map[string]string) error {
	for key, value := range checked {
		def, _ := libraryDef(key)
		if value == def.Default {
			if err := queries.DeleteLibrarySetting(ctx, settingsdb.DeleteLibrarySettingParams{CategoryID: categoryID, Key: key}); err != nil {
				return fmt.Errorf("settings: reset library setting %s: %w", key, err)
			}
			continue
		}
		if err := queries.UpsertLibrarySetting(ctx, settingsdb.UpsertLibrarySettingParams{CategoryID: categoryID, Key: key, ValueJson: value}); err != nil {
			return fmt.Errorf("settings: save library setting %s: %w", key, err)
		}
	}
	return nil
}

// SetLibrarySettings saves values of registered keys for one library; every problem is reported at once and nothing is written then.
func (c *Cache) SetLibrarySettings(ctx context.Context, categoryID int64, changes map[string]json.RawMessage) error {
	category, found := c.Snapshot().Category(categoryID)
	if !found {
		return fmt.Errorf("%w: category %d", ErrNotFound, categoryID)
	}
	checked, problems := CheckLibrarySettings(category.MediaType, changes)
	if len(problems) > 0 {
		return problems
	}
	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return StoreLibrarySettings(ctx, queries, categoryID, checked)
	})
}

// exportedLibrarySettings turns a library's saved values into what the YAML export holds.
func exportedLibrarySettings(saved map[string]string) map[string]any {
	values := make(map[string]any, len(saved))
	for key, raw := range saved {
		if def, found := libraryDef(key); found && def.OwnYAML {
			continue
		}
		var value any
		if json.Unmarshal([]byte(raw), &value) == nil {
			values[key] = value
		}
	}
	if len(values) == 0 {
		return nil
	}
	return values
}

// The ids of the TV module's two file keys, which an export of an earlier build wrote as fields of file_management.
const (
	MonitorNewSeasonsKeyID    = "tv.monitor_new_seasons"
	EpisodeTitleRequiredKeyID = "tv.episode_title_required"
)

// librarySettingChanges are the entry's library settings as JSON, the delay profile of an older export folded in.
func (e CategoryEntry) librarySettingChanges() map[string]json.RawMessage {
	changes := make(map[string]json.RawMessage, len(e.Settings)+2)
	if e.PreferredProtocol != "" {
		changes[PreferredProtocolKey.def.Key], _ = json.Marshal(e.PreferredProtocol)
	}
	if e.ProtocolDelayMinutes != 0 {
		changes[ProtocolDelayMinutesKey.def.Key] = json.RawMessage(strconv.FormatInt(e.ProtocolDelayMinutes, 10))
	}
	if e.MonitorDiscovered != "" {
		changes[MonitorDiscoveredKey.def.Key], _ = json.Marshal(e.MonitorDiscovered)
	}
	if e.TVMonitor != "" {
		changes[TVMonitorKey.def.Key], _ = json.Marshal(e.TVMonitor)
	}
	if e.SearchShare != nil {
		changes[SearchShareKey.def.Key] = json.RawMessage(strconv.FormatInt(*e.SearchShare, 10))
	}
	if e.QualityUpgrades != nil && !*e.QualityUpgrades {
		changes[QualityUpgradesKey.def.Key] = json.RawMessage("false")
	}
	if old := e.FileManagement; old != nil && old.IgnoreNewSeasons {
		changes[MonitorNewSeasonsKeyID] = json.RawMessage("false")
	}
	if old := e.FileManagement; old != nil && old.EpisodeTitleRequired != "" {
		changes[EpisodeTitleRequiredKeyID], _ = json.Marshal(old.EpisodeTitleRequired)
	}
	for key, value := range e.Settings {
		changes[key], _ = json.Marshal(value)
	}
	return changes
}

// putLibrarySetting stores one registered key inside a write; the value is checked against the definition.
func putLibrarySetting(ctx context.Context, queries *settingsdb.Queries, categoryID int64, key string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	def, found := libraryDef(key)
	if !found {
		return fmt.Errorf("%w: %s", ErrSettingNotRegistered, key)
	}
	canonical, problem := def.canonical(raw)
	if problem != nil {
		return config.Problems{*problem}
	}
	return StoreLibrarySettings(ctx, queries, categoryID, map[string]string{key: canonical})
}
