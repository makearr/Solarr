package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
	"github.com/makearr/Solarr/internal/identify/blockrules"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// ErrInUse reports a configuration entity that something still references (Invariant 41).
var ErrInUse = errors.New("settings: entity is still referenced")

// ErrMovedUnconfirmed reports a client's address changed while downloads run through it, without the user saying it is the same client.
var ErrMovedUnconfirmed = errors.New("settings: client address changed under running downloads")

// ErrInvalidNaming wraps a naming profile's media type refusing it.
var ErrInvalidNaming = errors.New("settings: invalid naming")

// ErrNotFound reports an id that is not in settings.db.
var ErrNotFound = errors.New("settings: not found")

// ErrNotRevealable reports an API key stored as a hash alone, made before keys were sealed.
var ErrNotRevealable = errors.New("settings: api key was stored as a hash only and cannot be shown")

// ErrNotDeactivated refuses to reactivate a key that was never deactivated.
var ErrNotDeactivated = errors.New("settings: api key is not deactivated")

// Cache is the in-memory authority for reads.
type Cache struct {
	store   *store.Store
	queries *settingsdb.Queries
	// current is swapped atomically. A reader takes the pointer once and holds
	// it for the whole request, so no lock is held while work is done.
	current atomic.Pointer[Snapshot]
	// rebuilding serialises build-and-publish.
	rebuilding sync.Mutex
	// administrators serialises check-and-write of anything that removes an administrator, or two could each leave the other.
	administrators sync.Mutex
	// backupOnChange is optional (EnableBackupOnChange): without it, a write never
	// backs up settings.db.
	backupOnChange *backupOnChange
	// cipher is optional (EnableSecrets): without it, an *Arr instance's
	// own API key can be neither sealed nor opened (ErrSecretsUnavailable),
	// rather than ever stored in plaintext.
	cipher *secrets.Cipher
	// validateNaming is optional (EnableNamingValidation): the media type owns the token
	// vocabulary, which this package cannot import.
	validateNaming NamingValidator
	// downloadUsage is optional (EnableDownloadUsage): without it a client or indexer is deleted without asking who uses it.
	downloadUsage DownloadUsage
	// libraryUsage is optional (EnableLibraryUsage): without it a root folder, profile or target is deleted without asking the library.
	libraryUsage LibraryUsage
	logger       *slog.Logger
	// touched is when each API key's last use was last written; touching holds the writes still running.
	touchMu  sync.Mutex
	touched  map[int64]time.Time
	touching sync.WaitGroup
}

// DownloadUsage tells settings which unfinished downloads and held releases depend on a connection; library.db owns the rows.
type DownloadUsage interface {
	OpenOnDownloader(ctx context.Context, downloaderID int64) (int64, error)
	OpenFromIndexer(ctx context.Context, indexerID int64) (open, held int64, err error)
}

// LibraryUsage tells settings what in library.db still names a root folder, quality profile or quality target.
type LibraryUsage interface {
	RootFolderRows(ctx context.Context, rootFolderID int64) (files, recycled, queued int64, err error)
	CategoryFilesOnRoot(ctx context.Context, categoryID, rootFolderID int64) (int64, error)
	ItemsPinnedToProfile(ctx context.Context, profileID int64) (int64, error)
	ItemsPinnedToTarget(ctx context.Context, targetID int64) (int64, error)
	RepointProfile(ctx context.Context, from, to int64) error
	RepointTarget(ctx context.Context, from, to int64) error
	ForgetIndexer(ctx context.Context, indexerID int64) error
	TagsOnProfile(ctx context.Context, profileID int64) (int64, error)
}

// EnableLibraryUsage makes the deletes of a root folder, profile and target, and detaching a root, refuse while library rows name them.
func (c *Cache) EnableLibraryUsage(usage LibraryUsage) { c.libraryUsage = usage }

// EnableDownloadUsage makes deleting or re-pointing a connection that downloads still run through refuse.
func (c *Cache) EnableDownloadUsage(usage DownloadUsage) {
	c.downloadUsage = usage
}

// NamingValidator refuses a naming profile its media type cannot render, naming every problem.
type NamingValidator func(mediaType string, profile NamingProfile) error

// EnableNamingValidation makes SetCategoryNaming refuse what validate refuses.
func (c *Cache) EnableNamingValidation(validate NamingValidator) {
	c.validateNaming = validate
}

// backupOnChange is config.Backup's settings_on_change policy: one backup at startup, then at most one per
// backupInterval and only when a settings write followed the last (ADR-25: settings.db is tiny and precious).
type backupOnChange struct {
	dir    string
	keep   int
	clock  clock.Clock
	mu     sync.Mutex
	lastAt time.Time
}

const backupInterval = 24 * time.Hour

// EnableBackupOnChange takes the startup backup of settings.db and from then on at most one a day, after a change; best-effort: a failed backup is logged, never returned; plain NewCache never backs up.
func (c *Cache) EnableBackupOnChange(ctx context.Context, cl clock.Clock, dir string, keep int, logger *slog.Logger) {
	c.backupOnChange = &backupOnChange{dir: dir, keep: keep, clock: cl}
	if logger != nil {
		c.logger = logger
	}
	c.backupOnChange.mu.Lock()
	defer c.backupOnChange.mu.Unlock()
	c.backupNow(ctx)
}

// EnableSecrets lets the cache seal and open *Arr keys; without it those paths refuse with ErrSecretsUnavailable rather than write a plaintext key.
func (c *Cache) EnableSecrets(cipher *secrets.Cipher) {
	c.cipher = cipher
}

// NewCache builds a cache and loads it.
func NewCache(ctx context.Context, settingsStore *store.Store) (*Cache, error) {
	cache := &Cache{
		store:   settingsStore,
		queries: settingsdb.New(settingsStore.Read()),
		logger:  slog.Default(),
	}
	if err := cache.Reload(ctx); err != nil {
		return nil, err
	}
	return cache, nil
}

// Snapshot returns the current view. It never blocks and never returns nil.
func (c *Cache) Snapshot() *Snapshot { return c.current.Load() }

// Reload rebuilds the snapshot from the database and publishes it atomically.
func (c *Cache) Reload(ctx context.Context) error {
	c.rebuilding.Lock()
	defer c.rebuilding.Unlock()

	built, err := c.build(ctx)
	if err != nil {
		return err
	}
	c.current.Store(built)
	return nil
}

func (c *Cache) build(ctx context.Context) (*Snapshot, error) {
	users, err := c.queries.ListUsers(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list users: %w", err)
	}
	categories, err := c.queries.ListCategories(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list categories: %w", err)
	}
	rootFolders, err := c.queries.ListRootFolders(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list root folders: %w", err)
	}
	attachments, err := c.queries.ListCategoryRootFolders(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list category roots: %w", err)
	}
	grants, err := c.queries.ListAllCategoryAccess(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list category access: %w", err)
	}
	blockedRows, err := c.queries.ListAllUserBlockedTags(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list blocked tags of users: %w", err)
	}
	blockedByUser := make(map[int64][]UserBlockedTag)
	for _, row := range blockedRows {
		blockedByUser[row.UserID] = append(blockedByUser[row.UserID], UserBlockedTag{TagID: row.TagID, Name: row.TagName})
	}
	qualityProfiles, err := c.queries.ListQualityProfiles(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list quality profiles: %w", err)
	}
	languageProfiles, err := c.queries.ListLanguageProfiles(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list language profiles: %w", err)
	}
	exclusionPatterns, err := c.queries.ListExclusionPatterns(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list exclusion patterns: %w", err)
	}

	blocked, err := c.BlockEntries(ctx)
	if err != nil {
		return nil, err
	}
	qualityTargets, err := c.queries.ListQualityTargets(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list quality targets: %w", err)
	}
	targetProfiles, err := c.queries.ListTargetProfiles(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list target profiles: %w", err)
	}
	automaticTargets, err := c.queries.ListCategoryTargetAuto(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list automatic category targets: %w", err)
	}
	defaultLanguages, err := c.queries.ListDefaultLanguages(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list default languages: %w", err)
	}
	categoryTargets, err := c.queries.ListCategoryTargets(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list category quality targets: %w", err)
	}
	namingProfiles, err := c.queries.ListNamingProfiles(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list naming profiles: %w", err)
	}
	namingFormats, err := c.queries.ListNamingFormats(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list naming formats: %w", err)
	}

	fileManagement, err := c.queries.ListCategoryFileManagement(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list category file management: %w", err)
	}

	metadataSources, err := c.queries.ListCategoryMetadataSources(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list category metadata sources: %w", err)
	}

	bootlegOnly, err := c.queries.ListCategoryBootlegOnly(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list bootleg-only libraries: %w", err)
	}

	advisories, err := c.queries.ListCategoryAdvisory(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list advisory preferences: %w", err)
	}

	musicVideos, err := c.queries.ListCategoryMusicVideos(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list music video choices: %w", err)
	}

	huntChoices, err := c.queries.ListCategoryHunt(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list hunting choices: %w", err)
	}

	librarySettings, err := c.queries.ListLibrarySettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list library settings: %w", err)
	}
	savedLibrarySettings := groupLibrarySettings(librarySettings)

	stored, err := c.queries.ListInstanceSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list instance settings: %w", err)
	}
	policy := make(map[string]string, len(stored))
	for _, row := range stored {
		policy[row.Key] = row.ValueJson
	}

	access := make(map[int64]map[int64]Permission, len(grants))
	for _, grant := range grants {
		if access[grant.UserID] == nil {
			access[grant.UserID] = make(map[int64]Permission)
		}
		access[grant.UserID][grant.CategoryID] = Permission(grant.Permission)
	}

	convertedLanguageProfiles, err := convertLanguageProfiles(languageProfiles)
	if err != nil {
		return nil, err
	}
	localRows, err := c.queries.ListLocalMetadataKinds(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list local metadata providers: %w", err)
	}
	localSources := make(map[int64][]string)
	for _, row := range localRows {
		localSources[row.CategoryID] = append(localSources[row.CategoryID], LocalSource(row.Kind))
	}

	snapshot := newSnapshot(
		convertUsers(users),
		withTypeDefaults(
			withAdvisory(withMetadataSources(withLibrarySettings(withHunt(withMusicVideos(withBootlegOnly(withFileManagement(withQuality(withProfileRefs(convertCategories(categories, convertNamingProfiles(namingProfiles, namingFormats)), savedLibrarySettings),
				convertQualityTargets(qualityTargets), categoryTargets, automaticTargets, convertQualityProfiles(qualityProfiles)), fileManagement, savedLibrarySettings), bootlegOnly), musicVideos), huntChoices), savedLibrarySettings), metadataSources), advisories),
			policy, convertQualityTargets(qualityTargets), convertQualityProfiles(qualityProfiles), convertedLanguageProfiles),
		convertRootFolders(rootFolders),
		convertAttachments(attachments),
		access,
		convertQualityProfiles(qualityProfiles),
		convertQualityTargets(qualityTargets),
		convertedLanguageProfiles,
		convertExclusionPatterns(exclusionPatterns),
		policy,
	)
	snapshot.blockEntries = make([]blockrules.Entry, len(blocked))
	for index, entry := range blocked {
		snapshot.blockEntries[index] = blockrules.Entry{Block: entry.Block, List: entry.ListName}
	}
	snapshot.proxyCredentials = c.openProxyCredentials(policy)
	snapshot.targetProfiles = convertTargetProfiles(targetProfiles)
	snapshot.defaultLanguages = defaultLanguages
	snapshot.blockedTagsByUser = blockedByUser
	nodeRows, err := c.queries.ListNodes(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list nodes: %w", err)
	}
	if snapshot.nodes, err = convertNodes(nodeRows); err != nil {
		return nil, err
	}
	pathRows, err := c.queries.ListNodePaths(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list node paths: %w", err)
	}
	snapshot.nodePaths = convertNodePaths(pathRows)
	if err := c.loadPeers(ctx, snapshot); err != nil {
		return nil, err
	}
	snapshot.localSources = localSources
	snapshot.librarySettings = savedLibrarySettings
	return snapshot, nil
}

func convertUsers(rows []settingsdb.AppUser) []User {
	users := make([]User, 0, len(rows))
	for _, row := range rows {
		// The hash is deliberately not carried into the snapshot: login reads it from the database.
		users = append(users, userFromRow(row.ID, row.Username, row.PasswordHash, row.Role, row.CreatedAt,
			row.UiTier, row.UiTierDefault, row.UiTierMax, row.NewLibraryPermission, row.AutoApprove, row.MaxAge))
	}
	return users
}

func convertQualityTargets(rows []settingsdb.QualityTarget) []QualityTarget {
	targets := make([]QualityTarget, len(rows))
	for i, row := range rows {
		targets[i] = targetFromRow(row)
	}
	return targets
}

// withQuality attaches each library's ordered profile list and the target it picked.
func withQuality(
	categories []Category, targets []QualityTarget, picks []settingsdb.CategoryTarget,
	automatic []int64, profiles []QualityProfile,
) []Category {
	index := make(map[int64]int, len(categories))
	for i, category := range categories {
		index[category.ID] = i
	}
	byID := make(map[int64]QualityTarget, len(targets))
	for _, target := range targets {
		byID[target.ID] = target
	}
	for _, pick := range picks {
		target, found := byID[pick.TargetID]
		if i, ok := index[pick.CategoryID]; ok && found {
			categories[i].QualityTarget = &target
		}
	}
	profileByID := make(map[int64]QualityProfile, len(profiles))
	for _, profile := range profiles {
		profileByID[profile.ID] = profile
	}
	for _, id := range automatic {
		i, ok := index[id]
		if !ok || len(categories[i].QualityProfileIDs) == 0 {
			continue
		}
		categories[i].QualityTargetAuto = true
		if target, derived := AutoTarget(profileByID[categories[i].QualityProfileIDs[0]], categories[i].MediaType); derived {
			categories[i].QualityTarget = &target
		}
	}
	return categories
}

func convertNamingProfiles(
	rows []settingsdb.NamingProfile, formats []settingsdb.NamingFormat,
) map[int64]*NamingProfile {
	profiles := make(map[int64]*NamingProfile, len(rows))
	for _, row := range rows {
		profiles[row.ID] = &NamingProfile{
			RenameFiles:              row.RenameFiles != 0,
			ReplaceIllegalCharacters: row.ReplaceIllegalCharacters != 0,
			ColonReplacement:         row.ColonReplacement,
			RenameExisting:           row.RenameExisting,
			Formats:                  map[string]string{},
		}
	}
	for _, format := range formats {
		if profile, ok := profiles[format.NamingProfileID]; ok {
			profile.Formats[format.Slot] = format.Template
		}
	}
	return profiles
}

func convertCategories(rows []settingsdb.Category, naming map[int64]*NamingProfile) []Category {
	categories := make([]Category, 0, len(rows))
	for _, row := range rows {
		var profile *NamingProfile
		if row.NamingProfileID.Valid {
			profile = naming[row.NamingProfileID.Int64]
		}
		categories = append(categories, Category{
			ID:                 row.ID,
			MediaType:          row.MediaType,
			Name:               row.Name,
			PriorityRank:       row.PriorityRank,
			Kind:               row.Kind,
			SearchSplit:        SearchSplit{New: row.SearchSplitNew, Gap: row.SearchSplitGap, Upgrade: row.SearchSplitUpgrade},
			SearchSplitDefault: row.SearchSplitDefault != 0,
			LibraryID:          row.LibraryID.Int64,
			Rules:              decodeRules(row.RulesJson),
			Naming:             profile,
		})
	}
	return categories
}

// nullBool turns a nullable 0/1 column into a pointer: nil is "not set".
func nullBool(v sql.NullInt64) *bool {
	if !v.Valid {
		return nil
	}
	on := v.Int64 != 0
	return &on
}

// nullInt64Ptr turns a nullable database column into the pointer form the
// snapshot's typed accessors use, since "not set" and "set to zero" must stay
// distinguishable.
func nullInt64Ptr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	id := v.Int64
	return &id
}

func convertQualityProfiles(rows []settingsdb.QualityProfile) []QualityProfile {
	profiles := make([]QualityProfile, 0, len(rows))
	for _, row := range rows {
		profiles = append(profiles, QualityProfile{
			ID:          row.ID,
			Name:        row.Name,
			RulesJSON:   row.RulesJson,
			UpgradeJSON: row.UpgradeJson,
			MediaType:   row.MediaType,

			SubtitleForced: row.SubtitleForced, SubtitleHearing: row.SubtitleHearingImpaired,
		})
	}
	return profiles
}

func convertExclusionPatterns(rows []settingsdb.ExclusionPattern) []ExclusionPattern {
	patterns := make([]ExclusionPattern, 0, len(rows))
	for _, row := range rows {
		patterns = append(patterns, ExclusionPattern{
			ID: row.ID, Pattern: row.Pattern, Action: row.Action,
			MediaType: row.MediaType.String, CategoryID: nullInt64Ptr(row.CategoryID),
			Note: row.Note, Builtin: row.Builtin != 0, Enabled: row.Enabled != 0,
		})
	}
	return patterns
}

func convertLanguageProfiles(rows []settingsdb.LanguageProfile) ([]LanguageProfile, error) {
	profiles := make([]LanguageProfile, 0, len(rows))
	for _, row := range rows {
		audioPreferred, err := decodeStringArray(row.AudioPreferredJson)
		if err != nil {
			return nil, fmt.Errorf("settings: language profile %q audio_preferred: %w", row.Name, err)
		}
		audioRequired, err := decodeStringArray(row.AudioRequiredJson.String)
		if err != nil {
			return nil, fmt.Errorf("settings: language profile %q audio_required: %w", row.Name, err)
		}
		subtitlePreferred, err := decodeStringArray(row.SubtitlePreferredJson.String)
		if err != nil {
			return nil, fmt.Errorf("settings: language profile %q subtitle_preferred: %w", row.Name, err)
		}
		subtitleRequired, err := decodeStringArray(row.SubtitleRequiredJson.String)
		if err != nil {
			return nil, fmt.Errorf("settings: language profile %q subtitle_required: %w", row.Name, err)
		}
		profiles = append(profiles, LanguageProfile{
			ID:                  row.ID,
			Name:                row.Name,
			AudioPreferred:      audioPreferred,
			AudioRequired:       audioRequired,
			SubtitlePreferred:   subtitlePreferred,
			SubtitleRequired:    subtitleRequired,
			PreferOriginalAudio: row.PreferOriginalAudio != 0,
			RejectDubbed:        row.RejectDubbed != 0,
		})
	}
	return profiles, nil
}

// decodeStringArray reads a nullable JSON array column. An empty string (the
// column's SQL NULL) means "no list", not "empty JSON" -- json.Unmarshal is
// never asked to parse an empty string.
func decodeStringArray(raw string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	var values []string
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil, err
	}
	return values, nil
}

func convertRootFolders(rows []settingsdb.RootFolder) []RootFolder {
	folders := make([]RootFolder, 0, len(rows))
	for _, row := range rows {
		folders = append(folders, convertRootFolder(row))
	}
	return folders
}

func convertRootFolder(row settingsdb.RootFolder) RootFolder {
	return RootFolder{
		ID: row.ID, Path: row.Path, Label: row.Label.String, Online: row.Online != 0,
		Writable: row.Writable != 0, WritableReason: row.WritableReason.String,
		ReadOnly: row.ReadOnly != 0, AllowRename: row.AllowRename != 0,
		TotalBytes: nullInt64Ptr(row.TotalBytes), FreeBytes: nullInt64Ptr(row.FreeBytes),
		MinFreeBytes: row.MinFreeBytes, MinFreePercent: row.MinFreePercent, LibraryBytes: row.LibraryBytes, CapacityCheckedAt: nullInt64Ptr(row.CapacityCheckedAt),
		FSID: row.FsID.String, VolumeID: row.VolumeID.String, CapabilitiesJSON: row.CapabilitiesJson.String,
		DrainState: row.DrainState, DrainJobID: nullInt64Ptr(row.DrainJobID),
		OfflineAuto: row.OfflineAuto != 0, OfflineReason: row.OfflineReason.String, SeenEntries: row.SeenEntries,
	}
}

func convertAttachments(rows []settingsdb.CategoryRootFolder) []CategoryRoot {
	attachments := make([]CategoryRoot, 0, len(rows))
	for _, row := range rows {
		attachments = append(attachments, CategoryRoot{
			CategoryID:   row.CategoryID,
			RootFolderID: row.RootFolderID,
			Order:        row.Ord,
			Weight:       row.Weight,
			AcceptsNew:   row.AcceptsNew != 0,
		})
	}
	return attachments
}

// write runs a mutation through the store's priority queue and then reloads, so
// the snapshot is never stale after a call returns.
func (c *Cache) write(ctx context.Context, mutate func(context.Context, *settingsdb.Queries) error) error {
	if err := c.writeFact(ctx, mutate); err != nil {
		return err
	}
	c.backupIfEnabled(context.WithoutCancel(ctx))
	return nil
}

// writeFact is write without the rotation backup, for what a sweep measured rather than what a user chose:
// those writes would otherwise push every real settings change out of the rotation.
func (c *Cache) writeFact(ctx context.Context, mutate func(context.Context, *settingsdb.Queries) error) error {
	err := c.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return mutate(ctx, c.queries.WithTx(tx))
	})
	if err != nil {
		return err
	}
	// Committed: a caller that went away since must not leave the snapshot behind the database.
	return c.Reload(context.WithoutCancel(ctx))
}

// writeRows is write for the tables the snapshot does not hold (connections, webhooks, keys): backed up, nothing to reload.
func (c *Cache) writeRows(ctx context.Context, mutate func(context.Context, *settingsdb.Queries) error) error {
	err := c.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return mutate(ctx, c.queries.WithTx(tx))
	})
	if err != nil {
		return err
	}
	c.backupIfEnabled(context.WithoutCancel(ctx))
	return nil
}

// backupIfEnabled backs up when a day has passed since the last backup: the backup holds every change made since,
// so a burst of settings changes costs one copy.
func (c *Cache) backupIfEnabled(ctx context.Context) {
	policy := c.backupOnChange
	if policy == nil {
		return
	}
	policy.mu.Lock()
	defer policy.mu.Unlock()
	if policy.clock.Now().Sub(policy.lastAt) < backupInterval {
		return
	}
	c.backupNow(ctx)
}

// backupNow copies and prunes; the caller holds the policy lock. Best-effort: the settings change already
// committed and reloaded, so a failure is logged and does not unwind it.
func (c *Cache) backupNow(ctx context.Context) {
	policy := c.backupOnChange
	policy.lastAt = policy.clock.Now()
	if _, err := c.store.Backup(ctx, policy.dir, store.BackupRotation); err != nil {
		c.logger.Error("settings backup on change failed", slog.Any("error", err))
		return
	}
	if _, err := c.store.PruneBackups(ctx, policy.dir, policy.keep); err != nil {
		c.logger.Error("settings backup rotation failed", slog.Any("error", err))
	}
}

// withAdvisory hands each library its stored preference.
func withAdvisory(categories []Category, choices []settingsdb.CategoryAdvisory) []Category {
	for _, choice := range choices {
		if i := slices.IndexFunc(categories, func(category Category) bool { return category.ID == choice.CategoryID }); i >= 0 {
			categories[i].PreferAdvisory = Advisory(choice.Prefer)
		}
	}
	return categories
}

// withBootlegOnly marks the libraries that list bootleg-only release groups.
func withBootlegOnly(categories []Category, ids []int64) []Category {
	for _, id := range ids {
		if i := slices.IndexFunc(categories, func(category Category) bool { return category.ID == id }); i >= 0 {
			categories[i].IncludeBootlegOnly = true
		}
	}
	return categories
}

// withHunt settles each library's hunting choices: stored, else the defaults.
func withHunt(categories []Category, choices []settingsdb.CategoryHunt) []Category {
	for i := range categories {
		categories[i].HuntEnabled, categories[i].UpgradesBelowTarget = true, true
		for _, choice := range choices {
			if choice.CategoryID == categories[i].ID {
				categories[i].HuntEnabled, categories[i].UpgradesBelowTarget = choice.Enabled != 0, choice.UpgradesBelowTarget != 0
				categories[i].HuntOldMissing = nullBool(choice.HuntOldMissing)
			}
		}
	}
	return categories
}

// startsWithMusicVideos says a library of the kind is made of video works.
func startsWithMusicVideos(mediaType, kind string) bool {
	return slices.Contains(videoKindsOf(mediaType), kind)
}

// withMusicVideos settles each library's switch: its stored choice, else on for the kinds made of video works.
func withMusicVideos(categories []Category, choices []settingsdb.CategoryMusicVideo) []Category {
	for i := range categories {
		categories[i].MusicVideos = startsWithMusicVideos(categories[i].MediaType, categories[i].Kind)
		for _, choice := range choices {
			if choice.CategoryID == categories[i].ID {
				categories[i].MusicVideos = choice.Enabled != 0
			}
		}
	}
	return categories
}

// withMetadataSources attaches each library's own provider order.
func withMetadataSources(categories []Category, rows []settingsdb.CategoryMetadataSource) []Category {
	index := make(map[int64]int, len(categories))
	for i, category := range categories {
		index[category.ID] = i
	}
	for _, row := range rows {
		if i, ok := index[row.CategoryID]; ok {
			categories[i].MetadataSources = append(categories[i].MetadataSources, row.Source)
		}
	}
	// An order that is still the shipped one, as every library was seeded with, follows its type's default.
	for i := range categories {
		if slices.Equal(categories[i].MetadataSources, DefaultMetadataSources(categories[i].MediaType, categories[i].Kind)) {
			categories[i].MetadataSources = nil
		}
	}
	return categories
}

// decodeRules reads a library's stored rules; nil, a library following its kind, when none are stored or they cannot
// be read.
func decodeRules(stored sql.NullString) []LibraryRule {
	if !stored.Valid {
		return nil
	}
	rules := []LibraryRule{}
	if err := json.Unmarshal([]byte(stored.String), &rules); err != nil {
		return nil
	}
	return rules
}

func videoKindsOf(mediaType string) []string { return factsOf(mediaType).VideoKinds }
