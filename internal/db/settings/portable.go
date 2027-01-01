package settings

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"

	"github.com/makearr/Solarr/internal/identify/listfile"
	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
)

// Document is configuration a person can read, diff and share (F9). Policy
// only, matched on natural keys. See documentation/setup/configuration-export.md.
type Document struct {
	Version          int                    `yaml:"version"`
	Settings         *ScalarSettingsEntry   `yaml:"settings,omitempty"`
	Categories       []CategoryEntry        `yaml:"categories,omitempty"`
	Roots            []RootEntry            `yaml:"root_folders,omitempty"`
	QualityProfiles  []QualityProfileEntry  `yaml:"quality_profiles,omitempty"`
	QualityTargets   []QualityTargetEntry   `yaml:"quality_targets,omitempty"`
	TargetProfiles   []TargetProfileEntry   `yaml:"target_profiles,omitempty"`
	DefaultLanguages []string               `yaml:"default_languages,omitempty"`
	LanguageProfiles []LanguageProfileEntry `yaml:"language_profiles,omitempty"`
	// InstanceSettings are the stored settings without a key of their own above, by their setting key; secrets never.
	InstanceSettings map[string]string `yaml:"instance_settings,omitempty"`
	// TypeDefaults are what a media type's libraries use until they set their own, by media type.
	TypeDefaults      map[string]TypeDefaultsEntry `yaml:"type_defaults,omitempty"`
	ExclusionPatterns []ExclusionPatternEntry      `yaml:"exclusion_patterns,omitempty"`
	Discover          *DiscoverEntry               `yaml:"discover,omitempty"`
	Transcode         *TranscodeEntry              `yaml:"transcode,omitempty"`
	// NameLists are the alias and block lists, with the entries typed here below; the API layer fills and applies all three.
	NameLists    []NameListEntry  `yaml:"name_lists,omitempty"`
	AliasEntries []listfile.Entry `yaml:"alias_entries,omitempty"`
	BlockEntries []listfile.Block `yaml:"block_entries,omitempty"`
	// Schedules holds each task's stored overrides by task key; a task absent here runs on its defaults.
	Schedules map[string]ScheduleEntry `yaml:"schedules,omitempty"`
	// The three below are filled and applied by the API layer (webhooks and definition files are not in the settings snapshot).
	Webhooks            []WebhookEntry            `yaml:"webhooks,omitempty"`
	IncomingWebhooks    []IncomingWebhookEntry    `yaml:"incoming_webhooks,omitempty"`
	ProviderDefinitions []ProviderDefinitionEntry `yaml:"provider_definitions,omitempty"`
}

// ScalarSettingsEntry flattens every registered scalar setting; nil on import leaves them all alone, while Export always fills it since they are never absent.
type ScalarSettingsEntry struct {
	AuthRequired               bool     `yaml:"auth_required"`
	ImportAutoCommitConfidence float64  `yaml:"import_auto_commit_confidence"`
	ImportTransferLadder       []string `yaml:"import_transfer_ladder,omitempty"`
	ImportRenameOnImport       bool     `yaml:"import_rename_on_import"`
	ImportAddUnknown           bool     `yaml:"import_add_unknown"`
	NetworkPort                int      `yaml:"network_port,omitempty"`
	NetworkProxyEnabled        bool     `yaml:"network_proxy_enabled"`
	NetworkProxyURL            string   `yaml:"network_proxy_url,omitempty"`
	NetworkProxyBypass         []string `yaml:"network_proxy_bypass,omitempty"`
	NetworkAllowCIDRsEnabled   bool     `yaml:"network_allow_cidrs_enabled"`
	NetworkAllowCIDRs          []string `yaml:"network_allow_cidrs,omitempty"`
	// RecycleBinMaxBytes and its share of a root; absent keeps what is stored.
	RecycleBinMaxBytes         *int64 `yaml:"recycle_bin_max_bytes,omitempty"`
	RecycleBinMaxPercentOfRoot *int64 `yaml:"recycle_bin_max_percent_of_root,omitempty"`
	RecycleBinMinFreeBytes     *int64 `yaml:"recycle_bin_min_free_bytes,omitempty"`
	RecycleBinMinFreePercent   *int64 `yaml:"recycle_bin_min_free_percent,omitempty"`
	RecycleBinMaxAgeDays       *int64 `yaml:"recycle_bin_max_age_days,omitempty"`
	CacheMaxBytes              int64  `yaml:"cache_max_bytes,omitempty"`
	CacheMaxAgeDays            int64  `yaml:"cache_max_age_days,omitempty"`
	CacheImagesSharePercent    int64  `yaml:"cache_images_share_percent,omitempty"`
	CacheMetadataSharePercent  int64  `yaml:"cache_metadata_share_percent,omitempty"`
	PriorityUserRequestWeight  int64  `yaml:"priority_user_request_weight,omitempty"`
	PriorityNewReleaseWeight   int64  `yaml:"priority_new_release_weight,omitempty"`
	PriorityGapWeight          int64  `yaml:"priority_gap_weight,omitempty"`
	PriorityUpgradeWeight      int64  `yaml:"priority_upgrade_weight,omitempty"`
	PriorityNewReleaseDays     int64  `yaml:"priority_new_release_days,omitempty"`
	// AutomaticSearchesPerHour is the search budget; absent keeps the stored value.
	AutomaticSearchesPerHour *int64 `yaml:"automatic_searches_per_hour,omitempty"`
	RSSFreshHours            *int64 `yaml:"rss_fresh_hours,omitempty"`
	// RequestShares weigh the outbound request lanes; absent keeps the stored values.
	RequestShares       *RequestSharesEntry `yaml:"request_shares,omitempty"`
	BrainzMashUserAgent string              `yaml:"brainzmash_user_agent,omitempty"`
	MetadataSourceOrder []string            `yaml:"metadata_source_order,omitempty"`
	// Pointers, so "all cover sources off" and "switched off" survive a round trip; absent keeps
	// the stored value.
	MetadataCoverSources *[]string `yaml:"metadata_cover_sources,omitempty"`
	MetadataTVSources    *[]string `yaml:"metadata_tv_sources,omitempty"`
	MetadataMovieSources *[]string `yaml:"metadata_movie_sources,omitempty"`
	MetadataWikidata     *bool     `yaml:"metadata_wikidata,omitempty"`
	MetadataAcoustID     *bool     `yaml:"metadata_acoustid,omitempty"`
	MetadataTheAudioDB   *bool     `yaml:"metadata_theaudiodb,omitempty"`
	// MetadataPeopleBackfillPerRun is how many artists one run backfills; absent keeps the stored value.
	MetadataPeopleBackfillPerRun *int64 `yaml:"metadata_people_backfill_per_run,omitempty"`
	// AvailabilityGraceHours is the wait after a part's time by how sure it is; absent keeps the stored values.
	AvailabilityGraceHours *AvailabilityGraceEntry `yaml:"availability_grace_hours,omitempty"`
	// UsersNewLibraryPermission is what new accounts are granted on later libraries; empty keeps it.
	UsersNewLibraryPermission Permission `yaml:"users_new_library_permission,omitempty"`
	// Backup retention; an empty mode keeps all three as stored.
	BackupRetention BackupRetentionMode `yaml:"backup_retention,omitempty"`
	BackupKeepCount int64               `yaml:"backup_keep_count,omitempty"`
	BackupKeepDays  int64               `yaml:"backup_keep_days,omitempty"`

	// present is the keys a parsed document named (NameSettings); nil means every one, as in an
	// export or a document built in Go.
	present map[string]bool
}

// settingsGroups are keys that only mean something together: naming one asks for the others.
var settingsGroups = [][]string{
	{"network_proxy_enabled", "network_allow_cidrs_enabled"},
	{"cache_max_bytes", "cache_max_age_days", "cache_images_share_percent", "cache_metadata_share_percent"},
	{"priority_user_request_weight", "priority_new_release_weight", "priority_gap_weight",
		"priority_upgrade_weight", "priority_new_release_days"},
}

// networkGroupKeys are every network key; any of them brings in the whole network group.
var networkGroupKeys = []string{"network_port", "network_proxy_enabled", "network_proxy_url",
	"network_proxy_bypass", "network_allow_cidrs_enabled", "network_allow_cidrs"}

// NameSettings records which keys a hand-written settings block names, so a key it leaves out
// keeps the stored value rather than reading as false or zero (found 2026-09-24: an absent
// auth_required would have switched sign-in off).
func (d *Document) NameSettings(keys []string) {
	if d.Settings == nil {
		return
	}
	d.Settings.present = make(map[string]bool, len(keys))
	for _, key := range keys {
		d.Settings.present[key] = true
	}
}

func (e ScalarSettingsEntry) has(key string) bool { return e.present == nil || e.present[key] }

// recycleBinLimits is the document's recycle bin limits, a missing one at its default; nil when neither is named.
func (e ScalarSettingsEntry) recycleBinLimits() *RecycleBinLimits {
	if e.RecycleBinMaxBytes == nil && e.RecycleBinMaxPercentOfRoot == nil && e.RecycleBinMinFreeBytes == nil && e.RecycleBinMinFreePercent == nil && e.RecycleBinMaxAgeDays == nil {
		return nil
	}
	limits := DefaultRecycleBinLimits()
	if e.RecycleBinMaxBytes != nil {
		limits.MaxBytes = *e.RecycleBinMaxBytes
	}
	if e.RecycleBinMaxPercentOfRoot != nil {
		limits.MaxPercentOfRoot = *e.RecycleBinMaxPercentOfRoot
	}
	if e.RecycleBinMinFreeBytes != nil {
		limits.MinFreeBytes = *e.RecycleBinMinFreeBytes
	}
	if e.RecycleBinMinFreePercent != nil {
		limits.MinFreePercent = *e.RecycleBinMinFreePercent
	}
	if e.RecycleBinMaxAgeDays != nil {
		limits.MaxAgeDays = *e.RecycleBinMaxAgeDays
	}
	return &limits
}

// hasAll is whether a group is complete; its values are judged only then, the missing keys first.
func (e ScalarSettingsEntry) hasAll(keys []string) bool {
	for _, key := range keys {
		if !e.has(key) {
			return false
		}
	}
	return true
}

func (e ScalarSettingsEntry) hasAny(keys []string) bool {
	for _, key := range keys {
		if e.has(key) {
			return true
		}
	}
	return false
}

// missingFromGroups names every key a named group lacks.
func (e ScalarSettingsEntry) missingFromGroups() config.Problems {
	var problems config.Problems
	for _, group := range settingsGroups {
		keys := group
		if group[0] == "network_proxy_enabled" {
			keys = networkGroupKeys
		}
		if !e.hasAny(keys) {
			continue
		}
		for _, key := range group {
			if !e.has(key) {
				problems = append(problems, config.Problem{Path: "settings." + key, Value: "(missing)",
					Expectation: "present: it goes with the other " + strings.SplitN(key, "_", 2)[0] +
						" keys; copy them together from an export"})
			}
		}
	}
	return problems
}

// CategoryEntry is one category and the roots attached to it.
type CategoryEntry struct {
	MediaType    string         `yaml:"media_type"`
	Name         string         `yaml:"name"`
	PriorityRank int64          `yaml:"priority_rank"`
	Roots        []AttachedRoot `yaml:"roots,omitempty"`
	// QualityProfile is the single profile of documents written before a library held a list;
	// read on import as a one-profile list, never written.
	QualityProfile string `yaml:"quality_profile,omitempty"`
	// QualityProfiles are the profiles the library accepts, by name, earlier preferred.
	QualityProfiles []string          `yaml:"quality_profiles,omitempty"`
	QualityCutoff   string            `yaml:"quality_cutoff,omitempty"`
	QualityTarget   *QualityTargetRef `yaml:"quality_target,omitempty"`
	// QualityTargetAuto aims for the average of the first quality profile; QualityTarget is then absent.
	QualityTargetAuto bool `yaml:"quality_target_auto,omitempty"`
	// QualityUpgrades is the switch as the last release exported it (only when off); read, never written.
	QualityUpgrades *bool `yaml:"quality_upgrades,omitempty"`
	// The hunting choices are written only when they differ from the defaults, so documents from before them read as the defaults.
	UpgradesBelowTarget *bool `yaml:"upgrades_below_target,omitempty"`
	AutomaticSearch     *bool `yaml:"automatic_search,omitempty"`
	HuntOldMissing      *bool `yaml:"hunt_old_missing,omitempty"`
	// SearchShare is the weight as the last release exported it, read never written; SearchSplit is its own split, present only
	// when it does not follow the general one.
	SearchShare *int64            `yaml:"search_share,omitempty"`
	SearchSplit *SearchSplitEntry `yaml:"search_split,omitempty"`
	// Settings are the library's per-library settings (library_setting) not at their default, by key.
	Settings map[string]any `yaml:"settings,omitempty"`
	// PreferredProtocol and ProtocolDelayMinutes are the delay profile as the last release exported it; read, never written.
	PreferredProtocol    string `yaml:"preferred_protocol,omitempty"`
	ProtocolDelayMinutes int64  `yaml:"protocol_delay_minutes,omitempty"`
	LanguageProfile      string `yaml:"language_profile,omitempty"`
	// MonitorDiscovered (read, never written; now under settings:) is section 19.6's policy: what a scan does with an
	// album it finds that nobody asked for. Empty on import means the
	// column's own default (monitored) applies.
	MonitorDiscovered string `yaml:"monitor_discovered,omitempty"`
	// TVMonitor is what a scan monitors of a series it finds, as the last release exported it; read, never written.
	TVMonitor string `yaml:"tv_monitor,omitempty"`
	// Kind is the library's kind within its media type; absent for none.
	Kind string `yaml:"kind,omitempty"`
	// Naming is absent for a library still on its media type's default.
	Naming *NamingEntry `yaml:"naming,omitempty"`
	// FileManagement is absent for a library still on Sonarr's defaults.
	FileManagement *FileManagementEntry `yaml:"file_management,omitempty"`
	// LibraryOf is the library this is a further media type of, as "media_type/name"; absent for a library's first.
	LibraryOf string `yaml:"library_of,omitempty"`
	// Rules are the library's own rules for suggesting it; absent while it follows its kind's.
	Rules []LibraryRule `yaml:"rules,omitempty"`
	// MetadataSources is the library's own provider order; absent while it follows its media type's.
	MetadataSources []string `yaml:"metadata_sources,omitempty"`
	// MusicVideos is present only when it differs from what the library's kind starts with.
	MusicVideos    *bool    `yaml:"music_videos,omitempty"`
	BootlegOnly    bool     `yaml:"include_bootleg_only,omitempty"`
	PreferAdvisory Advisory `yaml:"prefer_advisory,omitempty"`
}

// TypeDefaultsEntry are one media type's defaults, profiles and target by name.
type TypeDefaultsEntry struct {
	MetadataSources   []string `yaml:"metadata_sources,omitempty"`
	QualityProfiles   []string `yaml:"quality_profiles,omitempty"`
	QualityTarget     string   `yaml:"quality_target,omitempty"`
	QualityTargetAuto bool     `yaml:"quality_target_auto,omitempty"`
	LanguageProfile   string   `yaml:"language_profile,omitempty"`
}

// FileManagementEntry is one library's File Management and Permissions.
type FileManagementEntry struct {
	PropersRepacks           PropersRepacks     `yaml:"propers_repacks"`
	RescanAfterRefresh       RescanAfterRefresh `yaml:"rescan_after_refresh"`
	ChangeFileDate           ChangeFileDate     `yaml:"change_file_date"`
	DeleteEmptyFolders       bool               `yaml:"delete_empty_folders"`
	CreateEmptyArtistFolders bool               `yaml:"create_empty_artist_folders"`
	UnmonitorDeleted         bool               `yaml:"unmonitor_deleted"`
	MergeArtistAliases       bool               `yaml:"merge_artist_aliases,omitempty"`
	SetPermissions           bool               `yaml:"set_permissions"`
	ChmodFolder              string             `yaml:"chmod_folder"`
	ChownGroup               string             `yaml:"chown_group,omitempty"`
	// WriteIDsToTags is optional so an export from before it existed keeps the default, on.
	WriteIDsToTags      *bool `yaml:"write_ids_to_tags,omitempty"`
	ReplaceIDsInTags    bool  `yaml:"replace_ids_in_tags,omitempty"`
	WriteMetadataToTags bool  `yaml:"write_metadata_to_tags,omitempty"`
	EmbedCoverInTags    bool  `yaml:"embed_cover_in_tags,omitempty"`
	NavidromeProfile    bool  `yaml:"navidrome_profile,omitempty"`
	TagCopyLinkedFiles  bool  `yaml:"tag_copy_linked_files,omitempty"`
	// TagFillEmpty is written only when off.
	TagFillEmpty *bool `yaml:"tag_fill_empty,omitempty"`
	// TagVerifyAudio is written only when off.
	TagVerifyAudio *bool `yaml:"tag_verify_audio,omitempty"`
	// TagClassicalMode is absent while it is the default, auto.
	TagClassicalMode string `yaml:"tag_classical_mode,omitempty"`
	// TagNames is absent while it is the default, original.
	TagNames string `yaml:"tag_names,omitempty"`
	// ImportExtraFiles and ExtraFileExtensions are absent while the library takes its media type's own.
	ImportExtraFiles    *bool    `yaml:"import_extra_files,omitempty"`
	ExtraFileExtensions []string `yaml:"extra_file_extensions,omitempty"`
	MediaServerFiles    bool     `yaml:"media_server_files,omitempty"`
	// SharedFileFallback is absent while it is the default, copy.
	SharedFileFallback string `yaml:"shared_file_fallback,omitempty"`
	// IgnoreNewSeasons and EpisodeTitleRequired are read from an older export, never written: the TV module's keys hold them now.
	IgnoreNewSeasons     bool   `yaml:"ignore_new_seasons,omitempty"`
	EpisodeTitleRequired string `yaml:"episode_title_required,omitempty"`
}

func (e FileManagementEntry) fileManagement() FileManagement {
	f := FileManagement{
		PropersRepacks: e.PropersRepacks, RescanAfterRefresh: e.RescanAfterRefresh, ChangeFileDate: e.ChangeFileDate,
		DeleteEmptyFolders:       e.DeleteEmptyFolders,
		CreateEmptyArtistFolders: e.CreateEmptyArtistFolders, UnmonitorDeleted: e.UnmonitorDeleted,
		MergeArtistAliases: e.MergeArtistAliases,
		SetPermissions:     e.SetPermissions, ChmodFolder: e.ChmodFolder, ChownGroup: e.ChownGroup,
		Tagging: Tagging{
			WriteIDs: e.WriteIDsToTags == nil || *e.WriteIDsToTags, ReplaceIDs: e.ReplaceIDsInTags,
			WriteMetadata: e.WriteMetadataToTags, EmbedCover: e.EmbedCoverInTags, Navidrome: e.NavidromeProfile, CopyLinkedFiles: e.TagCopyLinkedFiles,
			FillEmpty: e.TagFillEmpty == nil || *e.TagFillEmpty, VerifyAudio: e.TagVerifyAudio == nil || *e.TagVerifyAudio,
			Classical: cmp.Or(e.TagClassicalMode, ClassicalAuto),
			Names:     cmp.Or(e.TagNames, NamesOriginal),
		},
		ExtraFiles:       ExtraFiles{Import: e.ImportExtraFiles, Extensions: e.ExtraFileExtensions},
		MediaServerFiles: e.MediaServerFiles, SharedFileFallback: SharedFileCopy,
	}
	if e.SharedFileFallback != "" {
		f.SharedFileFallback = SharedFileFallback(e.SharedFileFallback)
	}
	return f
}

func fileManagementEntry(f FileManagement) FileManagementEntry {
	writeIDs := f.Tagging.WriteIDs
	entry := FileManagementEntry{
		PropersRepacks: f.PropersRepacks, RescanAfterRefresh: f.RescanAfterRefresh, ChangeFileDate: f.ChangeFileDate,
		DeleteEmptyFolders:       f.DeleteEmptyFolders,
		CreateEmptyArtistFolders: f.CreateEmptyArtistFolders, UnmonitorDeleted: f.UnmonitorDeleted,
		MergeArtistAliases: f.MergeArtistAliases,
		SetPermissions:     f.SetPermissions, ChmodFolder: f.ChmodFolder, ChownGroup: f.ChownGroup, WriteIDsToTags: &writeIDs,
		ReplaceIDsInTags: f.Tagging.ReplaceIDs, WriteMetadataToTags: f.Tagging.WriteMetadata,
		EmbedCoverInTags: f.Tagging.EmbedCover, NavidromeProfile: f.Tagging.Navidrome, TagCopyLinkedFiles: f.Tagging.CopyLinkedFiles,
		ImportExtraFiles: f.ExtraFiles.Import, ExtraFileExtensions: f.ExtraFiles.Extensions,
		MediaServerFiles: f.MediaServerFiles,
	}
	if !f.Tagging.FillEmpty {
		entry.TagFillEmpty = &f.Tagging.FillEmpty
	}
	if !f.Tagging.VerifyAudio {
		entry.TagVerifyAudio = &f.Tagging.VerifyAudio
	}
	if f.Tagging.Classical != ClassicalAuto {
		entry.TagClassicalMode = f.Tagging.Classical
	}
	if f.Tagging.Names != NamesOriginal {
		entry.TagNames = f.Tagging.Names
	}
	if f.SharedFileFallback != SharedFileCopy {
		entry.SharedFileFallback = string(f.SharedFileFallback)
	}
	return entry
}

// QualityTargetRef is a library's choice of target: the name of one under quality_targets. A document written before
// targets were named holds the target itself there, read on import as a target named after the library.
type QualityTargetRef struct {
	Name   string
	Inline *QualityTargetEntry
}

// MarshalYAML writes the name.
func (r QualityTargetRef) MarshalYAML() (any, error) { return r.Name, nil }

// UnmarshalYAML reads a name, or a legacy inline target.
func (r *QualityTargetRef) UnmarshalYAML(raw []byte) error {
	var name string
	if err := yaml.Unmarshal(raw, &name); err == nil {
		r.Name = name
		return nil
	}
	var inline QualityTargetEntry
	if err := yaml.Unmarshal(raw, &inline); err != nil {
		return fmt.Errorf("expected the name of a quality target: %w", err)
	}
	r.Inline = &inline
	return nil
}

// QualityTargetEntry is one named target a library may aim for.
type QualityTargetEntry struct {
	Name string `yaml:"name,omitempty"`
	// MediaType is omitted for music.
	MediaType    string `yaml:"media_type,omitempty"`
	AudioCodec   string `yaml:"audio_codec"`
	Container    string `yaml:"container"`
	BitrateKbps  *int64 `yaml:"bitrate_kbps,omitempty"`
	TolerancePct int64  `yaml:"tolerance_pct"`
	Resolution   string `yaml:"resolution,omitempty"`
	VideoCodec   string `yaml:"video_codec,omitempty"`
	HDR          string `yaml:"hdr,omitempty"`

	AudioChannels     string   `yaml:"audio_channels,omitempty"`
	AudioLanguages    []string `yaml:"audio_languages,omitempty"`
	SubtitleLanguages []string `yaml:"subtitle_languages,omitempty"`
	AudioBitrateKbps  *int64   `yaml:"audio_bitrate_kbps,omitempty"`
	VideoBitrateKbps  *int64   `yaml:"video_bitrate_kbps,omitempty"`
	FrameRate         float64  `yaml:"frame_rate,omitempty"`
	CRF               float64  `yaml:"crf,omitempty"`
	PreferOver        bool     `yaml:"prefer_over,omitempty"`
	IgnoreBelow       bool     `yaml:"ignore_below,omitempty"`
	Label             string   `yaml:"label,omitempty"`
	Description       string   `yaml:"description,omitempty"`
	SampleRateHz      int64    `yaml:"sample_rate_hz,omitempty"`
	BitDepth          int64    `yaml:"bit_depth,omitempty"`
	EncoderPreset     string   `yaml:"encoder_preset,omitempty"`
	MaxFrameRate      float64  `yaml:"max_frame_rate,omitempty"`
	Chapters          bool     `yaml:"chapters,omitempty"`
	EncoderTune       string   `yaml:"encoder_tune,omitempty"`
	Deinterlace       bool     `yaml:"deinterlace,omitempty"`
	PageLong          int64    `yaml:"page_long,omitempty"`
	PageShort         int64    `yaml:"page_short,omitempty"`
	ImageFormat       string   `yaml:"image_format,omitempty"`
	ImageQuality      int64    `yaml:"image_quality,omitempty"`
	SubtitleForced    string   `yaml:"subtitle_forced,omitempty"`
	SubtitleHearing   string   `yaml:"subtitle_hearing_impaired,omitempty"`
	// Profile is the name of the content profile the target is tuned for.
	Profile string `yaml:"profile,omitempty"`
}

// TargetProfileEntry is one content profile, matched on its name.
type TargetProfileEntry struct {
	Name              string   `yaml:"name"`
	MediaTypes        []string `yaml:"media_types"`
	Description       string   `yaml:"description,omitempty"`
	Resolution        string   `yaml:"resolution,omitempty"`
	VideoCodec        string   `yaml:"video_codec,omitempty"`
	FrameRate         float64  `yaml:"frame_rate,omitempty"`
	MaxFrameRate      float64  `yaml:"max_frame_rate,omitempty"`
	CRF               float64  `yaml:"crf,omitempty"`
	EncoderPreset     string   `yaml:"encoder_preset,omitempty"`
	EncoderTune       string   `yaml:"encoder_tune,omitempty"`
	Deinterlace       bool     `yaml:"deinterlace,omitempty"`
	AudioCodec        string   `yaml:"audio_codec,omitempty"`
	AudioChannels     string   `yaml:"audio_channels,omitempty"`
	AudioBitrateKbps  *int64   `yaml:"audio_bitrate_kbps,omitempty"`
	SampleRateHz      int64    `yaml:"sample_rate_hz,omitempty"`
	BitDepth          int64    `yaml:"bit_depth,omitempty"`
	BitrateKbps       *int64   `yaml:"bitrate_kbps,omitempty"`
	RecommendedTarget string   `yaml:"recommended_target,omitempty"`
}

func (p TargetProfile) entry() TargetProfileEntry {
	return TargetProfileEntry{
		Name: p.Name, MediaTypes: p.MediaTypes, Description: p.Description, Resolution: p.Resolution, VideoCodec: p.VideoCodec,
		FrameRate: p.FrameRate, MaxFrameRate: p.MaxFrameRate, CRF: p.CRF, EncoderPreset: p.EncoderPreset, EncoderTune: p.EncoderTune,
		Deinterlace: p.Deinterlace, AudioCodec: p.AudioCodec, AudioChannels: p.AudioChannels, AudioBitrateKbps: p.AudioBitrateKbps,
		SampleRateHz: p.SampleRateHz, BitDepth: p.BitDepth, BitrateKbps: p.BitrateKbps, RecommendedTarget: p.RecommendedTarget,
	}
}

func (e TargetProfileEntry) profile() TargetProfile {
	return TargetProfile{
		Name: e.Name, MediaTypes: e.MediaTypes, Description: e.Description, Resolution: e.Resolution, VideoCodec: e.VideoCodec,
		FrameRate: e.FrameRate, MaxFrameRate: e.MaxFrameRate, CRF: e.CRF, EncoderPreset: e.EncoderPreset, EncoderTune: e.EncoderTune,
		Deinterlace: e.Deinterlace, AudioCodec: e.AudioCodec, AudioChannels: e.AudioChannels, AudioBitrateKbps: e.AudioBitrateKbps,
		SampleRateHz: e.SampleRateHz, BitDepth: e.BitDepth, BitrateKbps: e.BitrateKbps, RecommendedTarget: e.RecommendedTarget,
	}
}

// qualityProfileNames is the library's list, reading an older document's single profile as one.
func (e CategoryEntry) qualityProfileNames() []string {
	if len(e.QualityProfiles) == 0 && e.QualityProfile != "" {
		return []string{e.QualityProfile}
	}
	return e.QualityProfiles
}

// NamingEntry is a library's naming profile.
type NamingEntry struct {
	RenameFiles              bool              `yaml:"rename_files"`
	ReplaceIllegalCharacters bool              `yaml:"replace_illegal_characters"`
	ColonReplacement         string            `yaml:"colon_replacement"`
	RenameExisting           string            `yaml:"rename_existing,omitempty"`
	Formats                  map[string]string `yaml:"formats"`
}

func (e NamingEntry) profile() NamingProfile {
	return NamingProfile(e)
}

// QualityProfileEntry is one ADR-40 profile. Rules and Upgrade stay opaque JSON
// text rather than nested YAML -- internal/identify/score, not settings, owns that shape,
// and settings must not need updating every time it grows a field.
type QualityProfileEntry struct {
	Name string `yaml:"name"`
	// MediaType is omitted for music, the only type exports before 2026-09-25 knew.
	MediaType string `yaml:"media_type,omitempty"`
	Rules     string `yaml:"rules"`
	Upgrade   string `yaml:"upgrade"`
	// The subtitle rules are omitted when they are the defaults.
	SubtitleForced  string `yaml:"subtitle_forced,omitempty"`
	SubtitleHearing string `yaml:"subtitle_hearing_impaired,omitempty"`
}

// LanguageProfileEntry is one section 19.8 profile. Its fields are simple and
// fixed, so unlike QualityProfileEntry they round-trip as native YAML.
type LanguageProfileEntry struct {
	Name                string   `yaml:"name"`
	AudioPreferred      []string `yaml:"audio_preferred,omitempty"`
	AudioRequired       []string `yaml:"audio_required,omitempty"`
	SubtitlePreferred   []string `yaml:"subtitle_preferred,omitempty"`
	SubtitleRequired    []string `yaml:"subtitle_required,omitempty"`
	PreferOriginalAudio bool     `yaml:"prefer_original_audio,omitempty"`
	RejectDubbed        bool     `yaml:"reject_dubbed,omitempty"`
}

// AttachedRoot names a root by path, so the attachment survives the export.
type AttachedRoot struct {
	Path       string `yaml:"path"`
	Order      int64  `yaml:"order"`
	Weight     int64  `yaml:"weight"`
	AcceptsNew bool   `yaml:"accepts_new"`
}

// RootEntry is one library root. Its online state is left out on purpose: that
// is a fact about this machine at this moment, not configuration to carry.
type RootEntry struct {
	Path  string `yaml:"path"`
	Label string `yaml:"label,omitempty"`
	// The root's placement policy; one left out keeps what is stored.
	ReadOnly       *bool  `yaml:"read_only,omitempty"`
	AllowRename    *bool  `yaml:"allow_rename,omitempty"`
	MinFreeBytes   *int64 `yaml:"min_free_bytes,omitempty"`
	MinFreePercent *int64 `yaml:"min_free_percent,omitempty"`
}

// policy is the root's policy with the entry's stated values over current.
func (e RootEntry) policy(current RootFolder) settingsdb.SetRootFolderPolicyParams {
	readOnly, allowRename, minBytes, minPercent := current.ReadOnly, current.AllowRename, current.MinFreeBytes, current.MinFreePercent
	if e.ReadOnly != nil {
		readOnly = *e.ReadOnly
	}
	if e.AllowRename != nil {
		allowRename = *e.AllowRename
	}
	if e.MinFreeBytes != nil {
		minBytes = *e.MinFreeBytes
	}
	if e.MinFreePercent != nil {
		minPercent = *e.MinFreePercent
	}
	return settingsdb.SetRootFolderPolicyParams{
		ReadOnly: boolToInt(readOnly), AllowRename: boolToInt(allowRename), MinFreeBytes: minBytes, MinFreePercent: minPercent, ID: current.ID,
	}
}

// notDefault is value, empty when it is the default, so an export leaves it out.
func notDefault(value, standard string) string {
	if value == standard {
		return ""
	}
	return value
}

// ExclusionPatternEntry is one ADR-53 pattern keyed by natural category (ids are not portable); builtin patterns are not exported because every install gets them from its migration and an import would only add a non-builtin copy.
type ExclusionPatternEntry struct {
	Pattern   string `yaml:"pattern"`
	Action    string `yaml:"action"`
	MediaType string `yaml:"media_type,omitempty"`
	Category  string `yaml:"category,omitempty"`
	Note      string `yaml:"note,omitempty"`
	Enabled   bool   `yaml:"enabled"`
}

// RequestSharesEntry is the outbound request lanes' weights.
type RequestSharesEntry struct {
	User       int64 `yaml:"user"`
	Fresh      int64 `yaml:"fresh"`
	Background int64 `yaml:"background"`
}

// AvailabilityGraceEntry is the wait after a part's time, in hours.
type AvailabilityGraceEntry struct {
	High   int64 `yaml:"high"`
	Medium int64 `yaml:"medium"`
	Low    int64 `yaml:"low"`
}

// DocumentVersion is the document's shape, not the product's version.
const DocumentVersion = 1

// Export renders the current configuration, ordered by natural key so the file
// is stable in version control.
func (c *Cache) Export() Document {
	snapshot := c.Snapshot()

	network := snapshot.NetworkSettings()
	cacheBudget := snapshot.CacheBudget()
	priority := snapshot.PrioritySettings()
	metadata := snapshot.MetadataSettings()
	recycleBin := snapshot.RecycleBinLimits()
	settingsEntry := ScalarSettingsEntry{
		AuthRequired:                 snapshot.AuthRequired(),
		ImportAutoCommitConfidence:   snapshot.ImportAutoCommitConfidence(),
		ImportTransferLadder:         snapshot.ImportTransferLadder(),
		ImportRenameOnImport:         snapshot.ImportRenameOnImport(),
		ImportAddUnknown:             snapshot.ImportAddUnknown(),
		NetworkPort:                  network.Port,
		NetworkProxyEnabled:          network.ProxyEnabled,
		NetworkProxyURL:              network.ProxyURLPublic,
		NetworkProxyBypass:           network.ProxyBypass,
		NetworkAllowCIDRsEnabled:     network.AllowCIDRsEnabled,
		NetworkAllowCIDRs:            network.AllowCIDRs,
		RecycleBinMaxBytes:           &recycleBin.MaxBytes,
		RecycleBinMaxPercentOfRoot:   &recycleBin.MaxPercentOfRoot,
		RecycleBinMinFreeBytes:       &recycleBin.MinFreeBytes,
		RecycleBinMinFreePercent:     &recycleBin.MinFreePercent,
		RecycleBinMaxAgeDays:         &recycleBin.MaxAgeDays,
		CacheMaxBytes:                cacheBudget.MaxBytes,
		CacheMaxAgeDays:              cacheBudget.MaxAgeDays,
		CacheImagesSharePercent:      cacheBudget.ImagesSharePercent,
		CacheMetadataSharePercent:    cacheBudget.MetadataSharePercent,
		PriorityUserRequestWeight:    priority.UserRequestWeight,
		PriorityNewReleaseWeight:     priority.NewReleaseWeight,
		PriorityGapWeight:            priority.GapWeight,
		PriorityUpgradeWeight:        priority.UpgradeWeight,
		PriorityNewReleaseDays:       priority.NewReleaseDays,
		AutomaticSearchesPerHour:     priority.SearchesPerHour,
		RSSFreshHours:                priority.RSSFreshHours,
		RequestShares:                &RequestSharesEntry{User: priority.RequestShares.User, Fresh: priority.RequestShares.Fresh, Background: priority.RequestShares.Background},
		BrainzMashUserAgent:          snapshot.MetadataSettings().BrainzMashUserAgent,
		MetadataSourceOrder:          snapshot.MetadataSettings().SourceOrder,
		MetadataCoverSources:         &metadata.CoverSources,
		MetadataTVSources:            &metadata.TVSources,
		MetadataMovieSources:         &metadata.MovieSources,
		MetadataWikidata:             metadata.Wikidata,
		UsersNewLibraryPermission:    snapshot.NewLibraryPermission(),
		BackupRetention:              snapshot.BackupRetention().Mode,
		BackupKeepCount:              snapshot.BackupRetention().KeepCount,
		BackupKeepDays:               snapshot.BackupRetention().KeepDays,
		MetadataAcoustID:             metadata.AcoustID,
		MetadataTheAudioDB:           metadata.TheAudioDB,
		MetadataPeopleBackfillPerRun: metadata.PeopleBackfillPerRun,
		AvailabilityGraceHours: &AvailabilityGraceEntry{
			High: metadata.AvailabilityGrace.High, Medium: metadata.AvailabilityGrace.Medium, Low: metadata.AvailabilityGrace.Low,
		},
	}

	roots := snapshot.RootFolders()
	pathOf := make(map[int64]string, len(roots))
	document := Document{Version: DocumentVersion, Settings: &settingsEntry, Schedules: snapshot.scheduleOverrides()}
	for _, root := range roots {
		pathOf[root.ID] = root.Path
		document.Roots = append(document.Roots, RootEntry{
			Path: root.Path, Label: root.Label, ReadOnly: &root.ReadOnly, AllowRename: &root.AllowRename,
			MinFreeBytes: &root.MinFreeBytes, MinFreePercent: &root.MinFreePercent,
		})
	}
	// Redundant while ListRootFolders orders by path; kept so the ordering does
	// not rest on a query written for the interface.
	sort.Slice(document.Roots, func(i, j int) bool {
		return document.Roots[i].Path < document.Roots[j].Path
	})

	qualityNameByID := make(map[int64]string, len(snapshot.QualityProfiles()))
	for _, profile := range snapshot.QualityProfiles() {
		qualityNameByID[profile.ID] = profile.Name
		document.QualityProfiles = append(document.QualityProfiles, QualityProfileEntry{
			Name: profile.Name, Rules: profile.RulesJSON, Upgrade: profile.UpgradeJSON,
			MediaType:      exportedMediaType(profile.MediaType),
			SubtitleForced: notDefault(profile.SubtitleForced, "keep"), SubtitleHearing: notDefault(profile.SubtitleHearing, "fallback"),
		})
	}
	sort.Slice(document.QualityProfiles, func(i, j int) bool {
		return document.QualityProfiles[i].Name < document.QualityProfiles[j].Name
	})

	document.DefaultLanguages = snapshot.DefaultLanguages()
	profileNameByID := map[int64]string{}
	for _, profile := range snapshot.TargetProfiles() {
		profileNameByID[profile.ID] = profile.Name
		document.TargetProfiles = append(document.TargetProfiles, profile.entry())
	}
	for _, target := range snapshot.QualityTargets() {
		entry := target.entry()
		if target.ProfileID != nil {
			entry.Profile = profileNameByID[*target.ProfileID]
		}
		document.QualityTargets = append(document.QualityTargets, entry)
	}

	languageNameByID := make(map[int64]string, len(snapshot.LanguageProfiles()))
	for _, profile := range snapshot.LanguageProfiles() {
		languageNameByID[profile.ID] = profile.Name
		document.LanguageProfiles = append(document.LanguageProfiles, LanguageProfileEntry{
			Name: profile.Name, AudioPreferred: profile.AudioPreferred, AudioRequired: profile.AudioRequired,
			SubtitlePreferred: profile.SubtitlePreferred, SubtitleRequired: profile.SubtitleRequired,
			PreferOriginalAudio: profile.PreferOriginalAudio, RejectDubbed: profile.RejectDubbed,
		})
	}
	sort.Slice(document.LanguageProfiles, func(i, j int) bool {
		return document.LanguageProfiles[i].Name < document.LanguageProfiles[j].Name
	})

	document.TypeDefaults = snapshot.exportedTypeDefaults()
	document.InstanceSettings = snapshot.exportedInstanceSettings()
	attachments := snapshot.CategoryRoots()
	for _, category := range snapshot.Categories() {
		entry := CategoryEntry{
			MediaType:    category.MediaType,
			Name:         category.Name,
			PriorityRank: category.PriorityRank,
		}
		entry.Kind = category.Kind
		entry.Rules = category.Rules
		if head, found := snapshot.Category(category.LibraryID); found && category.LibraryID != 0 {
			entry.LibraryOf = snapshot.portableCategoryKey(head)
		}
		for _, id := range ownQualityProfileIDs(category) {
			entry.QualityProfiles = append(entry.QualityProfiles, qualityNameByID[id])
		}
		if category.QualityCutoffID != nil {
			entry.QualityCutoff = qualityNameByID[*category.QualityCutoffID]
		}
		switch {
		case category.QualityTargetInherited:
		case category.QualityTargetAuto:
			entry.QualityTargetAuto = true
		case category.QualityTarget != nil:
			entry.QualityTarget = &QualityTargetRef{Name: category.QualityTarget.Name}
		}
		entry.MetadataSources, entry.BootlegOnly = category.MetadataSources, category.IncludeBootlegOnly
		entry.PreferAdvisory = category.PreferAdvisory
		if category.MusicVideos != startsWithMusicVideos(category.MediaType, category.Kind) {
			entry.MusicVideos = &category.MusicVideos
		}
		if !category.UpgradesBelowTarget {
			off := false
			entry.UpgradesBelowTarget = &off
		}
		if !category.HuntEnabled {
			off := false
			entry.AutomaticSearch = &off
		}
		entry.HuntOldMissing = category.HuntOldMissing
		if !category.SearchSplitDefault {
			entry.SearchSplit = &SearchSplitEntry{New: category.SearchSplit.New, Gap: category.SearchSplit.Gap, Upgrade: category.SearchSplit.Upgrade}
		}
		entry.Settings = exportedLibrarySettings(snapshot.LibrarySettingValues(category.ID))
		if category.LanguageProfileID != nil && !category.LanguageProfileInherited {
			entry.LanguageProfile = languageNameByID[*category.LanguageProfileID]
		}
		if category.Naming != nil {
			entry.Naming = &NamingEntry{
				RenameFiles: category.Naming.RenameFiles, ReplaceIllegalCharacters: category.Naming.ReplaceIllegalCharacters,
				ColonReplacement: category.Naming.ColonReplacement, RenameExisting: category.Naming.RenameExisting, Formats: category.Naming.Formats,
			}
		}
		if !category.FileManagement.IsDefault() {
			entry.FileManagement = &FileManagementEntry{}
			*entry.FileManagement = fileManagementEntry(category.FileManagement)
		}
		for _, attachment := range attachments {
			if attachment.CategoryID != category.ID {
				continue
			}
			path, known := pathOf[attachment.RootFolderID]
			if !known {
				// Not exportable as a path; a data problem, not the exporter's.
				continue
			}
			entry.Roots = append(entry.Roots, AttachedRoot{
				Path: path, Order: attachment.Order,
				Weight: attachment.Weight, AcceptsNew: attachment.AcceptsNew,
			})
		}
		sort.Slice(entry.Roots, func(i, j int) bool { return entry.Roots[i].Path < entry.Roots[j].Path })
		document.Categories = append(document.Categories, entry)
	}
	sort.Slice(document.Categories, func(i, j int) bool {
		left, right := document.Categories[i], document.Categories[j]
		if left.MediaType != right.MediaType {
			return left.MediaType < right.MediaType
		}
		return left.Name < right.Name
	})

	categoryKeyByID := make(map[int64]string, len(snapshot.Categories()))
	for _, category := range snapshot.Categories() {
		categoryKeyByID[category.ID] = snapshot.portableCategoryKey(category)
	}
	for _, pattern := range snapshot.ExclusionPatterns() {
		if pattern.Builtin {
			continue
		}
		entry := ExclusionPatternEntry{
			Pattern: pattern.Pattern, Action: pattern.Action, MediaType: pattern.MediaType,
			Note: pattern.Note, Enabled: pattern.Enabled,
		}
		if pattern.CategoryID != nil {
			entry.Category = categoryKeyByID[*pattern.CategoryID]
		}
		document.ExclusionPatterns = append(document.ExclusionPatterns, entry)
	}
	sort.Slice(document.ExclusionPatterns, func(i, j int) bool {
		left, right := document.ExclusionPatterns[i], document.ExclusionPatterns[j]
		if left.Pattern != right.Pattern {
			return left.Pattern < right.Pattern
		}
		return left.Category < right.Category
	})

	return document
}

// prefixed namespaces a problem's own path under a document section, the
// same "where + \".\" + problem.Path" rewrite every section below already
// did individually.
func prefixed(section string, problem config.Problem) config.Problem {
	problem.Path = section + "." + problem.Path
	return problem
}

// Validate reports every problem, not the first (section 14.4); callerAddress feeds the Invariant 89 lockout check, and an invalid one refuses a non-empty allow_cidrs conservatively.
func (d Document) Validate(callerAddress netip.Addr) config.Problems {
	var problems config.Problems
	problems = append(problems, validateScheduleEntries(d.Schedules)...)
	problems = append(problems, validateInstanceSettings(d.InstanceSettings)...)

	if d.Settings != nil {
		problems = append(problems, d.Settings.missingFromGroups()...)
		if d.Settings.has("import_auto_commit_confidence") {
			for _, problem := range validateImportAutoCommitConfidence(d.Settings.ImportAutoCommitConfidence) {
				problems = append(problems, prefixed("settings", problem))
			}
		}
		// Absent means "say nothing about it", unlike the API setter where an
		// empty ladder is a user clearing every method and is refused.
		if len(d.Settings.ImportTransferLadder) > 0 {
			for _, problem := range validateImportTransferLadder(d.Settings.ImportTransferLadder) {
				problems = append(problems, prefixed("settings", problem))
			}
		}
		network := NetworkSettings{
			Port: d.Settings.NetworkPort, ProxyEnabled: d.Settings.NetworkProxyEnabled,
			ProxyURL: d.Settings.NetworkProxyURL, ProxyBypass: d.Settings.NetworkProxyBypass,
			AllowCIDRsEnabled: d.Settings.NetworkAllowCIDRsEnabled, AllowCIDRs: d.Settings.NetworkAllowCIDRs,
		}
		if d.Settings.hasAny(networkGroupKeys) && d.Settings.hasAll(settingsGroups[0]) {
			for _, problem := range validateNetworkSettings(network, callerAddress) {
				problems = append(problems, prefixed("settings", problem))
			}
		}
		cacheBudget := CacheBudget{
			MaxBytes: d.Settings.CacheMaxBytes, MaxAgeDays: d.Settings.CacheMaxAgeDays,
			ImagesSharePercent: d.Settings.CacheImagesSharePercent, MetadataSharePercent: d.Settings.CacheMetadataSharePercent,
		}
		if limits := d.Settings.recycleBinLimits(); limits != nil {
			for _, problem := range validateRecycleBinLimits(*limits) {
				problems = append(problems, prefixed("settings", problem))
			}
		}
		if d.Settings.hasAll(settingsGroups[1]) {
			for _, problem := range validateCacheBudget(cacheBudget) {
				problems = append(problems, prefixed("settings", problem))
			}
		}
		for _, problem := range append(validatePrioritySettings(d.Settings.priority()), validateMetadataSettings(d.Settings.metadata())...) {
			problems = append(problems, prefixed("settings", problem))
		}
		if d.Settings.BackupRetention != "" {
			for _, problem := range validateBackupRetention(BackupRetention{Mode: d.Settings.BackupRetention,
				KeepCount: d.Settings.BackupKeepCount, KeepDays: d.Settings.BackupKeepDays}) {
				problems = append(problems, prefixed("settings", problem))
			}
		}
		if permission := d.Settings.UsersNewLibraryPermission; permission != "" && !permission.valid() {
			problems = append(problems, config.Problem{Path: "settings.users_new_library_permission",
				Value: string(permission), Expectation: "none, read, request or manage"})
		}
	}

	if d.Version == 0 {
		problems = append(problems, config.Problem{
			Path: "version", Expectation: fmt.Sprintf("a document version; this build reads %d", DocumentVersion),
		})
	} else if d.Version > DocumentVersion {
		problems = append(problems, config.Problem{
			Path:  "version",
			Value: fmt.Sprint(d.Version),
			Expectation: fmt.Sprintf(
				"a version this build understands (%d or lower); upgrade Solarr to read it",
				DocumentVersion),
		})
	}

	knownPaths := make(map[string]bool, len(d.Roots))
	for index, root := range d.Roots {
		where := fmt.Sprintf("root_folders[%d]", index)
		for _, problem := range validateRootFolder(root.Path) {
			problem.Path = where + "." + problem.Path
			problems = append(problems, problem)
		}

		policy := root.policy(RootFolder{})
		for _, problem := range validateRootFolderPolicy(policy.MinFreeBytes, policy.MinFreePercent) {
			problem.Path = where + "." + problem.Path
			problems = append(problems, problem)
		}

		switch {
		case knownPaths[root.Path]:
			problems = append(problems, config.Problem{
				Path: where + ".path", Value: root.Path, Expectation: "a path listed once",
			})
		default:
			knownPaths[root.Path] = true
		}
	}

	knownQualityProfiles := make(map[string]bool, len(d.QualityProfiles))
	for index, profile := range d.QualityProfiles {
		where := fmt.Sprintf("quality_profiles[%d]", index)
		for _, problem := range append(validateQualityProfile(profile.Name, profile.Rules, profile.Upgrade), subtitleRuleProblems(profile.SubtitleForced, profile.SubtitleHearing)...) {
			problem.Path = where + "." + problem.Path
			problems = append(problems, problem)
		}
		if !slices.Contains(MediaTypes, profile.mediaType()) {
			problems = append(problems, config.Problem{Path: where + ".media_type", Value: profile.MediaType, Expectation: "one of " + strings.Join(MediaTypes, ", ")})
		}
		if knownQualityProfiles[profile.Name] {
			problems = append(problems, config.Problem{
				Path: where, Value: profile.Name, Expectation: "a quality profile listed once",
			})
		}
		knownQualityProfiles[profile.Name] = true
	}

	knownTargetProfiles := map[string]bool{}
	for index, profile := range d.TargetProfiles {
		where := fmt.Sprintf("target_profiles[%d]", index)
		for _, problem := range validateTargetProfile(profile.profile(), nil) {
			problem.Path = where + "." + strings.TrimPrefix(problem.Path, "profile.")
			problems = append(problems, problem)
		}
		if knownTargetProfiles[profile.Name] {
			problems = append(problems, config.Problem{Path: where, Value: profile.Name, Expectation: "a content profile listed once"})
		}
		knownTargetProfiles[profile.Name] = true
	}

	knownQualityTargets := map[string]bool{}
	for index, target := range d.QualityTargets {
		where := fmt.Sprintf("quality_targets[%d]", index)
		entry := target.target()
		if entry.MediaType == "" {
			entry.MediaType = UnstatedProfileMediaType
		}
		entry.MediaType = TargetFamily(entry.MediaType)
		key := entry.MediaType + "\x00" + entry.Name
		for _, problem := range validateQualityTargetNamed(&entry) {
			problem.Path = where + "." + strings.TrimPrefix(problem.Path, "target.")
			problems = append(problems, problem)
		}
		if knownQualityTargets[key] {
			problems = append(problems, config.Problem{Path: where, Value: entry.Name, Expectation: "a quality target listed once"})
		}
		knownQualityTargets[key] = true
	}

	knownLanguageProfiles := make(map[string]bool, len(d.LanguageProfiles))
	for index, profile := range d.LanguageProfiles {
		where := fmt.Sprintf("language_profiles[%d]", index)
		for _, problem := range validateLanguageProfile(profile.Name) {
			problem.Path = where + "." + problem.Path
			problems = append(problems, problem)
		}
		if knownLanguageProfiles[profile.Name] {
			problems = append(problems, config.Problem{
				Path: where, Value: profile.Name, Expectation: "a language profile listed once",
			})
		}
		knownLanguageProfiles[profile.Name] = true
	}

	seenCategories := make(map[string]bool, len(d.Categories))
	rootOwners := make(map[string]string)
	for index, category := range d.Categories {
		where := fmt.Sprintf("categories[%d]", index)
		// The same rule the API path applies, so an import cannot introduce a
		// category that could not be created through the interface.
		for _, problem := range validateCategory(category.MediaType, category.Name, category.PriorityRank) {
			problem.Path = where + "." + problem.Path
			problems = append(problems, problem)
		}

		key := category.key()
		if seenCategories[key] {
			problems = append(problems, config.Problem{
				Path: where, Value: key, Expectation: "a category listed once",
			})
		}
		seenCategories[key] = true
		// The types of one library may share a root folder.
		library := cmp.Or(category.LibraryOf, key)
		for _, problem := range category.ownProblems() {
			problems = append(problems, prefixed(where, problem))
		}

		if _, settingProblems := CheckLibrarySettings(category.MediaType, category.librarySettingChanges()); len(settingProblems) > 0 {
			for _, problem := range settingProblems {
				problem.Path = where + ".settings." + problem.Path
				problems = append(problems, problem)
			}
		}

		if category.FileManagement != nil {
			for _, problem := range validateFileManagement(category.FileManagement.fileManagement()) {
				problem.Path = where + ".file_management." + problem.Path
				problems = append(problems, problem)
			}
		}

		for rootIndex, attached := range category.Roots {
			// Or the category imports with a silently missing disc.
			if !knownPaths[attached.Path] {
				problems = append(problems, config.Problem{
					Path:        fmt.Sprintf("%s.roots[%d].path", where, rootIndex),
					Value:       attached.Path,
					Expectation: "a path also listed under root_folders",
				})
			}
			if owner, taken := rootOwners[attached.Path]; taken && owner != library {
				problems = append(problems, config.Problem{
					Path:        fmt.Sprintf("%s.roots[%d].path", where, rootIndex),
					Value:       attached.Path,
					Expectation: "a root folder in at most one library (also listed under " + owner + ")",
				})
			}
			rootOwners[attached.Path] = library
		}
		names := category.qualityProfileNames()
		problems = append(problems, d.profileProblems(where+".quality_profiles", category.MediaType, names)...)
		if category.QualityCutoff != "" && !slices.Contains(names, category.QualityCutoff) {
			problems = append(problems, config.Problem{
				Path: where + ".quality_cutoff", Value: category.QualityCutoff,
				Expectation: "one of the category's own quality_profiles",
			})
		}
		if target := category.QualityTarget; target != nil {
			if target.Inline != nil {
				entry := target.Inline.target()
				for _, problem := range validateQualityTarget(&entry) {
					problem.Path = where + ".quality_" + strings.TrimPrefix(problem.Path, "target.")
					problems = append(problems, problem)
				}
			} else if !knownQualityTargets[TargetFamily(category.MediaType)+"\x00"+target.Name] {
				problems = append(problems, config.Problem{
					Path: where + ".quality_target", Value: target.Name,
					Expectation: "a name also listed under quality_targets",
				})
			}
		}
		if category.LanguageProfile != "" && !knownLanguageProfiles[category.LanguageProfile] {
			problems = append(problems, config.Problem{
				Path: where + ".language_profile", Value: category.LanguageProfile,
				Expectation: "a name also listed under language_profiles",
			})
		}
		if category.MonitorDiscovered != "" {
			problems = append(problems, validateMonitorDiscovered(category.MonitorDiscovered)...)
		}
		if category.TVMonitor != "" {
			problems = append(problems, validateTVMonitor(category.TVMonitor)...)
		}
		problems = append(problems, validateKind(category.Kind)...)
	}

	for index, pattern := range d.ExclusionPatterns {
		where := fmt.Sprintf("exclusion_patterns[%d]", index)
		// categoryExists is always true: existence is checked against this document by name, and Validate is a pure function that never touches the database.
		for _, problem := range validateExclusionPattern(
			pattern.Pattern, pattern.Action, pattern.MediaType, nil, func(int64) bool { return true },
		) {
			problem.Path = where + "." + problem.Path
			problems = append(problems, problem)
		}
		if pattern.Category != "" && !seenCategories[pattern.Category] {
			problems = append(problems, config.Problem{
				Path: where + ".category", Value: pattern.Category,
				Expectation: "a media_type/name also listed under categories",
			})
		}
	}

	problems = append(problems, d.typeDefaultProblems(knownQualityTargets, knownLanguageProfiles)...)
	problems = append(problems, d.validateDiscover()...)

	return problems
}

// Import applies a document in one transaction or changes nothing, merging on natural keys (documentation/setup/configuration-export.md); callerAddress is the Invariant 89 lockout check, zero for non-HTTP callers.
func (c *Cache) Import(ctx context.Context, cl clock.Clock, callerAddress netip.Addr, document Document) error {
	problems := document.Validate(callerAddress)
	if c.validateNaming != nil {
		for index, category := range document.Categories {
			if category.Naming == nil {
				continue
			}
			if err := c.validateNaming(category.MediaType, category.Naming.profile()); err != nil {
				problems = append(problems, config.Problem{
					Path: fmt.Sprintf("categories[%d].naming", index), Value: category.MediaType + "/" + category.Name,
					Expectation: err.Error(),
				})
			}
		}
	}
	if len(problems) > 0 {
		return problems
	}

	snapshot := c.Snapshot()
	if problems := document.conflictsWith(snapshot); len(problems) > 0 {
		return problems
	}

	rootIDByPath := make(map[string]int64)
	for _, root := range snapshot.RootFolders() {
		rootIDByPath[root.Path] = root.ID
	}
	categoryIDByKey := make(map[string]int64)
	categoryKeyByID := make(map[int64]string, len(snapshot.Categories()))
	for _, category := range snapshot.Categories() {
		key := snapshot.portableCategoryKey(category)
		categoryIDByKey[key] = category.ID
		categoryKeyByID[category.ID] = key
	}
	// The same "create only if this exact combination is not already
	// present" idempotency every other section here has, keyed on every
	// field a pattern actually is rather than a single name (it has none).
	existingPatternKeys := make(map[string]bool, len(snapshot.ExclusionPatterns()))
	for _, pattern := range snapshot.ExclusionPatterns() {
		category := ""
		if pattern.CategoryID != nil {
			category = categoryKeyByID[*pattern.CategoryID]
		}
		existingPatternKeys[exclusionPatternKey(pattern.Pattern, pattern.Action, pattern.MediaType, category)] = true
	}
	qualityIDByName := make(map[string]int64)
	for _, profile := range snapshot.QualityProfiles() {
		qualityIDByName[profile.Name] = profile.ID
	}
	profileIDByName := make(map[string]int64)
	for _, profile := range snapshot.TargetProfiles() {
		profileIDByName[profile.Name] = profile.ID
	}
	targetIDByKey := make(map[string]int64)
	for _, target := range snapshot.QualityTargets() {
		targetIDByKey[target.MediaType+"\x00"+target.Name] = target.ID
	}
	languageIDByName := make(map[string]int64)
	for _, profile := range snapshot.LanguageProfiles() {
		languageIDByName[profile.Name] = profile.ID
	}

	return c.write(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		if err := setInstanceSettings(ctx, queries, cl, portableInstanceSettings(document.InstanceSettings)); err != nil {
			return fmt.Errorf("instance_settings: %w", err)
		}
		if document.Settings != nil {
			if err := c.importScalarSettings(ctx, queries, cl, *document.Settings); err != nil {
				return err
			}
		}
		if err := importSchedules(ctx, queries, cl, document.Schedules); err != nil {
			return err
		}

		for _, profile := range document.QualityProfiles {
			if _, exists := qualityIDByName[profile.Name]; exists {
				continue
			}
			created, err := queries.CreateQualityProfile(ctx, settingsdb.CreateQualityProfileParams{
				Name: profile.Name, RulesJson: profile.Rules, UpgradeJson: profile.Upgrade, MediaType: profile.mediaType(),
			})
			if err != nil {
				return fmt.Errorf("quality profile %q: %w", profile.Name, err)
			}
			if err := queries.SetQualityProfileSubtitles(ctx, settingsdb.SetQualityProfileSubtitlesParams{
				SubtitleForced: cmp.Or(profile.SubtitleForced, "keep"), SubtitleHearingImpaired: cmp.Or(profile.SubtitleHearing, "fallback"), ID: created.ID,
			}); err != nil {
				return fmt.Errorf("quality profile %q: %w", profile.Name, err)
			}
			qualityIDByName[profile.Name] = created.ID
		}

		if len(document.DefaultLanguages) > 0 && len(snapshot.DefaultLanguages()) == 0 {
			for order, code := range document.DefaultLanguages {
				if err := queries.AddDefaultLanguage(ctx, settingsdb.AddDefaultLanguageParams{Code: code, Ord: int64(order)}); err != nil {
					return fmt.Errorf("default language %q: %w", code, err)
				}
			}
		}

		for _, profile := range document.TargetProfiles {
			if _, exists := profileIDByName[profile.Name]; exists {
				continue
			}
			id, err := queries.CreateTargetProfile(ctx, profile.profile().createParams())
			if err != nil {
				return fmt.Errorf("content profile %q: %w", profile.Name, err)
			}
			profileIDByName[profile.Name] = id
		}

		for _, target := range document.QualityTargets {
			entry := target.target()
			if entry.MediaType == "" {
				entry.MediaType = UnstatedProfileMediaType
			}
			entry.MediaType = TargetFamily(entry.MediaType)
			key := entry.MediaType + "\x00" + entry.Name
			if _, exists := targetIDByKey[key]; exists {
				continue
			}
			if id, named := profileIDByName[target.Profile]; named {
				entry.ProfileID = &id
			}
			id, err := queries.CreateQualityTarget(ctx, entry.createParams())
			if err != nil {
				return fmt.Errorf("quality target %q: %w", entry.Name, err)
			}
			targetIDByKey[key] = id
		}

		for _, profile := range document.LanguageProfiles {
			if _, exists := languageIDByName[profile.Name]; exists {
				continue
			}
			created, err := queries.CreateLanguageProfile(ctx, profile.profile().createParams())
			if err != nil {
				return fmt.Errorf("language profile %q: %w", profile.Name, err)
			}
			languageIDByName[profile.Name] = created.ID
		}

		for _, root := range document.Roots {
			if id, exists := rootIDByPath[root.Path]; exists {
				current, _ := snapshot.RootFolder(id)
				if err := queries.SetRootFolderPolicy(ctx, root.policy(current)); err != nil {
					return fmt.Errorf("root folder %q: %w", root.Path, err)
				}
				continue
			}
			created, err := queries.CreateRootFolder(ctx, settingsdb.CreateRootFolderParams{
				Path:         root.Path,
				Label:        sql.NullString{String: root.Label, Valid: root.Label != ""},
				Online:       1,
				MinFreeBytes: DefaultMinFreeBytes,
			})
			if err != nil {
				return fmt.Errorf("root folder %q: %w", root.Path, err)
			}
			rootIDByPath[root.Path] = created.ID
			if err := queries.SetRootFolderPolicy(ctx, root.policy(convertRootFolder(created))); err != nil {
				return fmt.Errorf("root folder %q: %w", root.Path, err)
			}
		}

		for _, category := range document.Categories {
			key := category.key()
			id, exists := categoryIDByKey[key]
			if !exists {
				created, err := queries.CreateCategory(ctx, settingsdb.CreateCategoryParams{
					MediaType: category.MediaType, Name: category.Name,
					PriorityRank: category.PriorityRank, Kind: category.Kind,
				})
				if err != nil {
					return fmt.Errorf("category %q: %w", key, err)
				}
				id = created.ID
				categoryIDByKey[key] = id

				// As a category made in the interface; a library_of that is new too starts with the same grants.
				var library int64
				if head, found := snapshot.categoryByPortableKey(category.LibraryOf); found {
					library = head.ID
				}
				if err := grantCategory(ctx, queries, id, snapshot.grantsForNewCategory(library)); err != nil {
					return fmt.Errorf("category %q access: %w", key, err)
				}
			}

			for _, attached := range category.Roots {
				if err := queries.AttachRootFolderToCategory(ctx,
					settingsdb.AttachRootFolderToCategoryParams{
						CategoryID: id, RootFolderID: rootIDByPath[attached.Path],
						Ord: attached.Order, Weight: attached.Weight,
						AcceptsNew: boolToInt(attached.AcceptsNew),
					}); err != nil {
					return fmt.Errorf("category %q root %q: %w", key, attached.Path, err)
				}
			}

			if names := category.qualityProfileNames(); len(names) > 0 {
				ids := make([]int64, len(names))
				for i, name := range names {
					ids[i] = qualityIDByName[name]
				}
				var cutoff *int64
				if category.QualityCutoff != "" {
					id := qualityIDByName[category.QualityCutoff]
					cutoff = &id
				}
				if err := storeQualityList(ctx, queries, id, ids, cutoff); err != nil {
					return fmt.Errorf("category %q quality profiles: %w", key, err)
				}
			}
			if target := category.QualityTarget; target != nil {
				name := target.Name
				if target.Inline != nil {
					legacy := target.Inline.target()
					legacy.Name, legacy.MediaType = category.Name+" target", TargetFamily(category.MediaType)
					name = legacy.Name
					if _, exists := targetIDByKey[legacy.MediaType+"\x00"+name]; !exists {
						created, err := queries.CreateQualityTarget(ctx, legacy.createParams())
						if err != nil {
							return fmt.Errorf("category %q quality target: %w", key, err)
						}
						targetIDByKey[legacy.MediaType+"\x00"+name] = created
					}
				}
				if err := queries.SetCategoryTarget(ctx, settingsdb.SetCategoryTargetParams{
					CategoryID: id, TargetID: targetIDByKey[TargetFamily(category.MediaType)+"\x00"+name],
				}); err != nil {
					return fmt.Errorf("category %q quality target: %w", key, err)
				}
			}
			if category.QualityTargetAuto {
				if err := queries.SetCategoryTargetAuto(ctx, id); err != nil {
					return fmt.Errorf("category %q automatic quality target: %w", key, err)
				}
			}
			if err := importCategoryExtras(ctx, queries, id, category); err != nil {
				return fmt.Errorf("category %q: %w", key, err)
			}
			if category.UpgradesBelowTarget != nil || category.AutomaticSearch != nil || category.HuntOldMissing != nil {
				hunt := settingsdb.SetCategoryHuntParams{CategoryID: id, Enabled: 1, UpgradesBelowTarget: 1}
				if category.AutomaticSearch != nil && !*category.AutomaticSearch {
					hunt.Enabled = 0
				}
				if category.UpgradesBelowTarget != nil && !*category.UpgradesBelowTarget {
					hunt.UpgradesBelowTarget = 0
				}
				if category.HuntOldMissing != nil {
					hunt.HuntOldMissing = sql.NullInt64{Int64: boolToInt(*category.HuntOldMissing), Valid: true}
				}
				if err := queries.SetCategoryHunt(ctx, hunt); err != nil {
					return fmt.Errorf("category %q hunting choices: %w", key, err)
				}
			}
			if split := category.SearchSplit; split != nil {
				search := settingsdb.SetCategorySearchSplitParams{
					SearchSplitNew: split.New, SearchSplitGap: split.Gap, SearchSplitUpgrade: split.Upgrade, SearchSplitDefault: 0, ID: id,
				}
				if err := queries.SetCategorySearchSplit(ctx, search); err != nil {
					return fmt.Errorf("category %q search share: %w", key, err)
				}
			}
			if checked, _ := CheckLibrarySettings(category.MediaType, category.librarySettingChanges()); len(checked) > 0 {
				if err := StoreLibrarySettings(ctx, queries, id, checked); err != nil {
					return fmt.Errorf("category %q: %w", key, err)
				}
			}
			if category.Kind != "" {
				if err := queries.SetCategoryKind(ctx, settingsdb.SetCategoryKindParams{Kind: category.Kind, ID: id}); err != nil {
					return fmt.Errorf("category %q kind: %w", key, err)
				}
			}
			if category.LanguageProfile != "" {
				languageID := languageIDByName[category.LanguageProfile]
				if err := storeLanguageProfile(ctx, queries, id, &languageID); err != nil {
					return fmt.Errorf("category %q language profile: %w", key, err)
				}
			}
			if category.Naming != nil {
				if err := writeCategoryNaming(ctx, queries, id, category.Naming.profile()); err != nil {
					return fmt.Errorf("category %q naming: %w", key, err)
				}
			}
			if category.FileManagement != nil {
				if err := writeCategoryFileManagement(ctx, queries, id, category.FileManagement.fileManagement()); err != nil {
					return fmt.Errorf("category %q file management: %w", key, err)
				}
			}
		}
		for _, category := range document.Categories {
			if category.Rules != nil {
				encoded, err := json.Marshal(category.Rules)
				if err != nil {
					return fmt.Errorf("category %s/%s rules: %w", category.MediaType, category.Name, err)
				}
				if err := queries.SetCategoryRules(ctx, settingsdb.SetCategoryRulesParams{
					RulesJson: sql.NullString{String: string(encoded), Valid: true}, ID: categoryIDByKey[category.key()],
				}); err != nil {
					return fmt.Errorf("category %s/%s rules: %w", category.MediaType, category.Name, err)
				}
			}
			head, found := categoryIDByKey[category.LibraryOf]
			if category.LibraryOf == "" || !found {
				continue
			}
			if err := queries.SetCategoryLibrary(ctx, settingsdb.SetCategoryLibraryParams{
				LibraryID: sql.NullInt64{Int64: head, Valid: true}, ID: categoryIDByKey[category.key()],
			}); err != nil {
				return fmt.Errorf("category %s/%s library: %w", category.MediaType, category.Name, err)
			}
		}

		if len(document.TypeDefaults) > 0 {
			encoded, err := json.Marshal(document.typeDefaults(snapshot.typeDefaultsAll(), qualityIDByName, targetIDByKey, languageIDByName))
			if err != nil {
				return fmt.Errorf("type_defaults: %w", err)
			}
			if err := setInstanceSettings(ctx, queries, cl, map[string]string{KeyLibraryTypeDefaults: string(encoded)}); err != nil {
				return fmt.Errorf("type_defaults: %w", err)
			}
		}

		for _, pattern := range document.ExclusionPatterns {
			key := exclusionPatternKey(pattern.Pattern, pattern.Action, pattern.MediaType, pattern.Category)
			if existingPatternKeys[key] {
				continue
			}
			var categoryID sql.NullInt64
			if pattern.Category != "" {
				categoryID = sql.NullInt64{Int64: categoryIDByKey[pattern.Category], Valid: true}
			}
			if _, err := queries.CreateExclusionPattern(ctx, settingsdb.CreateExclusionPatternParams{
				Pattern: pattern.Pattern, Action: pattern.Action,
				MediaType:  sql.NullString{String: pattern.MediaType, Valid: pattern.MediaType != ""},
				CategoryID: categoryID, Note: pattern.Note,
				Builtin: 0, Enabled: boolToInt(pattern.Enabled),
			}); err != nil {
				return fmt.Errorf("exclusion pattern %q: %w", pattern.Pattern, err)
			}
			existingPatternKeys[key] = true
		}
		return nil
	})
}

// exclusionPatternKey is a pattern's identity for Import's idempotency check: no single natural field exists, so every distinguishing field goes in.
func exclusionPatternKey(pattern, action, mediaType, category string) string {
	return pattern + "\x00" + action + "\x00" + mediaType + "\x00" + category
}

// importScalarSettings writes through SetInstanceSetting inside Import's transaction, since the typed Cache.Set* wrappers each open their own write and would nest; Validate already ran.
func (c *Cache) importScalarSettings(ctx context.Context, queries *settingsdb.Queries, cl clock.Clock, entry ScalarSettingsEntry) error {
	proxyBypass, err := json.Marshal(entry.NetworkProxyBypass)
	if err != nil {
		return fmt.Errorf("settings.network_proxy_bypass: %w", err)
	}
	allowCIDRs, err := json.Marshal(entry.NetworkAllowCIDRs)
	if err != nil {
		return fmt.Errorf("settings.network_allow_cidrs: %w", err)
	}

	ladder := entry.ImportTransferLadder
	if len(ladder) == 0 {
		ladder = DefaultImportTransferLadder
	}
	transferLadder, err := json.Marshal(ladder)
	if err != nil {
		return fmt.Errorf("settings.import_transfer_ladder: %w", err)
	}

	values := map[string]string{}
	if entry.has("auth_required") {
		values[KeyAuthRequired] = strconv.FormatBool(entry.AuthRequired)
	}
	if entry.present == nil || len(entry.ImportTransferLadder) > 0 {
		values[KeyImportTransferLadder] = string(transferLadder)
	}
	if entry.has("import_auto_commit_confidence") {
		values[KeyImportAutoCommitConfidence] = strconv.FormatFloat(entry.ImportAutoCommitConfidence, 'f', -1, 64)
	}
	if entry.has("import_add_unknown") {
		values[KeyImportAddUnknown] = strconv.FormatBool(entry.ImportAddUnknown)
	}
	if entry.has("import_rename_on_import") {
		values[KeyImportRenameOnImport] = strconv.FormatBool(entry.ImportRenameOnImport)
	}
	if entry.hasAny(networkGroupKeys) {
		values[KeyNetworkPort] = strconv.Itoa(entry.NetworkPort)
		values[KeyNetworkProxyEnabled] = strconv.FormatBool(entry.NetworkProxyEnabled)
		proxyURL, credentials, keep := splitProxyURL(entry.NetworkProxyURL)
		// An export carries the proxy without its password; importing it again keeps the one stored.
		if keep = keep || credentials == "" && proxyURL == c.Snapshot().NetworkSettings().ProxyURLPublic; !keep {
			sealed, err := c.sealProxyCredentials(credentials)
			if err != nil {
				return err
			}
			values[KeyNetworkProxyCredentials] = sealed
		}
		values[KeyNetworkProxyURL] = proxyURL
		values[KeyNetworkProxyBypass] = string(proxyBypass)
		values[KeyNetworkAllowCIDRsEnabled] = strconv.FormatBool(entry.NetworkAllowCIDRsEnabled)
		values[KeyNetworkAllowCIDRs] = string(allowCIDRs)
	}
	if entry.hasAny(settingsGroups[1]) {
		values[KeyCacheMaxBytes] = strconv.FormatInt(entry.CacheMaxBytes, 10)
		values[KeyCacheMaxAgeDays] = strconv.FormatInt(entry.CacheMaxAgeDays, 10)
		values[KeyCacheImagesShare] = strconv.FormatInt(entry.CacheImagesSharePercent, 10)
		values[KeyCacheMetadataShare] = strconv.FormatInt(entry.CacheMetadataSharePercent, 10)
	}
	if entry.hasAny(settingsGroups[2]) {
		values[KeyPriorityUserRequestWeight] = strconv.FormatInt(entry.PriorityUserRequestWeight, 10)
		values[KeyPriorityNewReleaseWeight] = strconv.FormatInt(entry.PriorityNewReleaseWeight, 10)
		values[KeyPriorityGapWeight] = strconv.FormatInt(entry.PriorityGapWeight, 10)
		values[KeyPriorityUpgradeWeight] = strconv.FormatInt(entry.PriorityUpgradeWeight, 10)
		values[KeyPriorityNewReleaseDays] = strconv.FormatInt(entry.PriorityNewReleaseDays, 10)
	}
	if len(entry.MetadataSourceOrder) > 0 {
		encodedOrder, err := json.Marshal(entry.MetadataSourceOrder)
		if err != nil {
			return fmt.Errorf("settings.metadata_source_order: %w", err)
		}
		values[KeyMetadataSourceOrder] = string(encodedOrder)
	}
	if entry.BrainzMashUserAgent != "" {
		values[KeyBrainzMashUserAgent] = entry.BrainzMashUserAgent
	}
	if entry.MetadataCoverSources != nil {
		encoded, err := json.Marshal(*entry.MetadataCoverSources)
		if err != nil {
			return fmt.Errorf("settings.metadata_cover_sources: %w", err)
		}
		values[KeyMetadataCoverSources] = string(encoded)
	}
	if entry.MetadataTVSources != nil {
		encoded, err := json.Marshal(*entry.MetadataTVSources)
		if err != nil {
			return fmt.Errorf("settings.metadata_tv_sources: %w", err)
		}
		values[KeyMetadataTVSources] = string(encoded)
	}
	if entry.MetadataMovieSources != nil {
		encoded, err := json.Marshal(*entry.MetadataMovieSources)
		if err != nil {
			return fmt.Errorf("settings.metadata_movie_sources: %w", err)
		}
		values[KeyMetadataMovieSources] = string(encoded)
	}
	if entry.MetadataWikidata != nil {
		values[KeyMetadataWikidata] = strconv.FormatBool(*entry.MetadataWikidata)
	}
	if entry.MetadataAcoustID != nil {
		values[KeyMetadataAcoustID] = strconv.FormatBool(*entry.MetadataAcoustID)
	}
	if entry.MetadataTheAudioDB != nil {
		values[KeyMetadataTheAudioDB] = strconv.FormatBool(*entry.MetadataTheAudioDB)
	}
	if entry.RSSFreshHours != nil {
		values[KeyRSSFreshHours] = strconv.FormatInt(*entry.RSSFreshHours, 10)
	}
	if shares := entry.RequestShares; shares != nil {
		values[KeyRequestShareUser] = strconv.FormatInt(shares.User, 10)
		values[KeyRequestShareFresh] = strconv.FormatInt(shares.Fresh, 10)
		values[KeyRequestShareBackground] = strconv.FormatInt(shares.Background, 10)
	}
	if entry.AutomaticSearchesPerHour != nil {
		values[KeySearchesPerHour] = strconv.FormatInt(*entry.AutomaticSearchesPerHour, 10)
	}
	if grace := entry.AvailabilityGraceHours; grace != nil {
		values[KeyAvailabilityGraceHigh] = strconv.FormatInt(grace.High, 10)
		values[KeyAvailabilityGraceMedium] = strconv.FormatInt(grace.Medium, 10)
		values[KeyAvailabilityGraceLow] = strconv.FormatInt(grace.Low, 10)
	}
	if entry.MetadataPeopleBackfillPerRun != nil {
		values[KeyMetadataPeopleBackfillPerRun] = strconv.FormatInt(*entry.MetadataPeopleBackfillPerRun, 10)
	}
	if entry.RecycleBinMaxBytes != nil {
		values[KeyRecycleBinMaxBytes] = strconv.FormatInt(*entry.RecycleBinMaxBytes, 10)
	}
	if entry.RecycleBinMaxPercentOfRoot != nil {
		values[KeyRecycleBinMaxPercentOfRoot] = strconv.FormatInt(*entry.RecycleBinMaxPercentOfRoot, 10)
	}
	if entry.RecycleBinMinFreeBytes != nil {
		values[KeyRecycleBinMinFreeBytes] = strconv.FormatInt(*entry.RecycleBinMinFreeBytes, 10)
	}
	if entry.RecycleBinMaxAgeDays != nil {
		values[KeyRecycleBinMaxAgeDays] = strconv.FormatInt(*entry.RecycleBinMaxAgeDays, 10)
	}
	if entry.RecycleBinMinFreePercent != nil {
		values[KeyRecycleBinMinFreePercent] = strconv.FormatInt(*entry.RecycleBinMinFreePercent, 10)
	}
	if entry.BackupRetention != "" {
		values[KeyBackupRetention] = string(entry.BackupRetention)
		values[KeyBackupKeepCount] = strconv.FormatInt(entry.BackupKeepCount, 10)
		values[KeyBackupKeepDays] = strconv.FormatInt(entry.BackupKeepDays, 10)
	}
	if entry.UsersNewLibraryPermission != "" {
		values[KeyUsersNewLibraryPermission] = string(entry.UsersNewLibraryPermission)
	}
	if err := setInstanceSettings(ctx, queries, cl, values); err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	return nil
}

// exportedMediaType leaves the unstated type out, so an export of a music-only instance reads as before.
func exportedMediaType(mediaType string) string {
	if mediaType == UnstatedProfileMediaType {
		return ""
	}
	return mediaType
}

// SearchSplitEntry is a library's own split of its part of the search budget.
type SearchSplitEntry struct {
	New     int64 `yaml:"new"`
	Gap     int64 `yaml:"gap"`
	Upgrade int64 `yaml:"upgrade"`
}

// portableCategoryKey names a category in an exported document: type and name, and the kind too for a section, which
// shares both with its library.
func (s *Snapshot) portableCategoryKey(category Category) string {
	if head, found := s.Category(category.LibraryID); found && category.LibraryID != 0 && head.MediaType == category.MediaType {
		return category.MediaType + "/" + category.Name + "/" + category.Kind
	}
	return category.MediaType + "/" + category.Name
}

// key is the entry's name in the document; a section is the one whose library is of its own type.
func (e CategoryEntry) key() string {
	if e.LibraryOf == e.MediaType+"/"+e.Name {
		return e.MediaType + "/" + e.Name + "/" + e.Kind
	}
	return e.MediaType + "/" + e.Name
}
