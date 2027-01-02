package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
	"github.com/makearr/Solarr/internal/platform/config"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// ArrApp names one *Arr application client (todo 4.13, ADR-52). Only Lidarr
// is fully wired at stage 4 (music exists) -- the other four connect,
// preview and park their own intent verbatim until their own stage ships.
type ArrApp string

// Every app a connection can name.
const (
	ArrAppLidarr  ArrApp = "lidarr"
	ArrAppSonarr  ArrApp = "sonarr"
	ArrAppRadarr  ArrApp = "radarr"
	ArrAppReadarr ArrApp = "readarr"
	// ArrAppChaptarr is Readarr's fork that keeps ebooks and audiobooks of one book apart.
	ArrAppChaptarr ArrApp = "chaptarr"
	ArrAppWhisparr ArrApp = "whisparr"
	// ArrAppMylar and ArrAppKapowarr are comic managers: their series become comic works, nothing else is read.
	ArrAppMylar    ArrApp = "mylar3"
	ArrAppKapowarr ArrApp = "kapowarr"
	// ArrAppComicarr is the comic manager whose monitoring can be written back.
	ArrAppComicarr ArrApp = "comicarr"
	// ArrAppProwlarr has no library: its active indexers and download clients are used from here.
	ArrAppProwlarr ArrApp = "prowlarr"
)

// ComicManager says the app is one of the comic managers, which share one reading of what they hold and nothing of an *Arr's setup.
func (a ArrApp) ComicManager() bool {
	return a == ArrAppMylar || a == ArrAppKapowarr || a == ArrAppComicarr
}

// ReadOnly says nothing is ever written to the app.
func (a ArrApp) ReadOnly() bool { return a == ArrAppMylar || a == ArrAppKapowarr }

// ErrSecretsUnavailable means Cache.EnableSecrets was never called -- an
// *Arr instance's own API key can be neither sealed nor opened, refused
// rather than ever stored in plaintext (Invariant 61).
var ErrSecretsUnavailable = errors.New("settings: no cipher configured, cannot seal or open a secret")

// ArrInstance is one *Arr connection; the raw key never lives here, only between Cipher.Open and the outbound request (DecryptedAPIKey).
type ArrInstance struct {
	ID            int64
	App           ArrApp
	Name          string
	BaseURL       string
	CategoryID    *int64
	Enabled       bool
	CreatedAt     int64
	UpdatedAt     int64
	LastSyncedAt  *int64
	LastSyncError string
	// PushMonitoring sends the monitored flag of what was imported back to the *Arr, when it changes here.
	PushMonitoring bool
	LastPushedAt   *int64
	// LastPush is what the last send did; nil until one has run.
	LastPush *ArrPush
	// SyncPeople keeps performers, studios and person lists in step with follows.
	SyncPeople bool
	// PeopleSyncedAt is when that first ran, 0 before it did: follows older than it are never sent.
	PeopleSyncedAt int64
	// SyncJSON holds a Prowlarr connection's ProwlarrSync, or another app's ArrPull, empty until set.
	SyncJSON string
}

// ArrPush is what one send of monitoring back did; Error is why it stopped short, empty when it did not.
type ArrPush struct {
	Checked int64  `json:"checked"`
	Changed int64  `json:"changed"`
	Unknown int64  `json:"unknown"`
	Error   string `json:"error,omitempty"`
}

// ProwlarrSync is what a Prowlarr connection keeps in step with Solarr.
type ProwlarrSync struct {
	// ActiveIndexers and PausedIndexers choose which of Prowlarr's indexers are followed by their enabled flag.
	ActiveIndexers bool `json:"active_indexers"`
	PausedIndexers bool `json:"paused_indexers"`
	// SupportedOnly follows only indexers with a category of a media type Solarr serves.
	SupportedOnly   bool `json:"supported_only"`
	DownloadClients bool `json:"download_clients"`
	Proxies         bool `json:"proxies"`
	// Automatic runs the sync on the schedule; otherwise only when asked.
	Automatic bool `json:"automatic"`
	// ProwlarrAsIndexer searches through Prowlarr's per-indexer address; off, each indexer is the site behind it.
	ProwlarrAsIndexer bool `json:"prowlarr_as_indexer"`
	// FlareSolverrURL is added to the proxy list, to be chosen per indexer; empty adds none.
	FlareSolverrURL string `json:"flaresolverr_url,omitempty"`
}

// DefaultProwlarrSync is a new connection's sync: active, supported indexers, kept up to date.
func DefaultProwlarrSync() ProwlarrSync {
	return ProwlarrSync{ActiveIndexers: true, SupportedOnly: true, DownloadClients: true, Proxies: true, Automatic: true}
}

// Sync is the connection's sync options, the defaults until set.
func (i ArrInstance) Sync() ProwlarrSync {
	options := DefaultProwlarrSync()
	if i.SyncJSON != "" {
		_ = json.Unmarshal([]byte(i.SyncJSON), &options)
	}
	return options
}

// ArrPull is what a content *Arr connection brings into Solarr, on request and, when Automatic, on the schedule.
type ArrPull struct {
	// Present brings the items the *Arr holds files for, monitored or not; Monitored and Unmonitored choose by the flag.
	Present     bool `json:"present"`
	Monitored   bool `json:"monitored"`
	Unmonitored bool `json:"unmonitored"`
	// Indexers, DownloadClients, RootFolders and ImportLists are separate steps, each added once and found by its address.
	Indexers        bool `json:"indexers"`
	DownloadClients bool `json:"download_clients"`
	RootFolders     bool `json:"root_folders"`
	ImportLists     bool `json:"import_lists"`
	Automatic       bool `json:"automatic"`
	// LibraryID takes the root folders and import lists; zero uses the connection's library.
	LibraryID int64 `json:"library_id,omitempty"`
	// Albums is "all", "missing" or "complete" (Lidarr only).
	Albums       string        `json:"albums,omitempty"`
	PathRewrites []ArrPathRead `json:"path_rewrites,omitempty"`
	// RootLibraries send what lies under an *Arr root folder to a library other than the connection's own.
	RootLibraries []ArrRootLibrary `json:"root_libraries,omitempty"`
}

// ArrRootLibrary sends what lies under one *Arr root folder (as the *Arr names it) to a library.
type ArrRootLibrary struct {
	Root      string `json:"root"`
	LibraryID int64  `json:"library_id"`
}

// LibraryOfRoot is the library an *Arr path is sent to by the longest root it lies under; false when no root claims it.
func (p ArrPull) LibraryOfRoot(arrPath string) (int64, bool) {
	best, bestLength, found := int64(0), -1, false
	for _, one := range p.RootLibraries {
		root := strings.TrimRight(one.Root, "/")
		if root == "" || (arrPath != root && !strings.HasPrefix(arrPath, root+"/")) || len(root) <= bestLength {
			continue
		}
		best, bestLength, found = one.LibraryID, len(root), true
	}
	return best, found
}

// RootOfLibrary is the *Arr root folder a library's works are added under; false when none is chosen for it.
func (p ArrPull) RootOfLibrary(libraryID int64) (string, bool) {
	for _, one := range p.RootLibraries {
		if one.LibraryID == libraryID && strings.TrimSpace(one.Root) != "" {
			return one.Root, true
		}
	}
	return "", false
}

// TakesLibrary says the connection serves the library: as its own, or through one of its root folders.
func (i ArrInstance) TakesLibrary(libraryID int64) bool {
	if i.CategoryID != nil && *i.CategoryID == libraryID {
		return true
	}
	_, mapped := i.Pull().RootOfLibrary(libraryID)
	return mapped
}

// ArrPathRead reads an *Arr path prefix as another here.
type ArrPathRead struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// DefaultArrPull is a new connection's pull: monitored items, nothing else, only when asked.
func DefaultArrPull() ArrPull { return ArrPull{Monitored: true, Albums: "all"} }

// Pull is the connection's pull options, the defaults until set.
func (i ArrInstance) Pull() ArrPull {
	options := DefaultArrPull()
	if i.SyncJSON != "" {
		_ = json.Unmarshal([]byte(i.SyncJSON), &options)
	}
	return options
}

// PullIn is the pull in a mode: a connection with none stored follows the *Arrs on the schedule in arr_companion mode,
// monitored and unmonitored, present and missing; a stored pull is kept whatever the mode.
func (i ArrInstance) PullIn(mode SolarrMode) ArrPull {
	if i.SyncJSON == "" && mode == ModeArrCompanion {
		return ArrPull{Present: true, Monitored: true, Unmonitored: true, Automatic: true, Albums: "all"}
	}
	return i.Pull()
}

// SetArrInstancePull stores a content connection's pull options.
func (c *Cache) SetArrInstancePull(ctx context.Context, id int64, options ArrPull, at int64) error {
	encoded, err := json.Marshal(options)
	if err != nil {
		return fmt.Errorf("settings: encode pull options: %w", err)
	}
	err = c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetArrInstanceSyncOptions(ctx, settingsdb.SetArrInstanceSyncOptionsParams{
			SyncJson: sql.NullString{String: string(encoded), Valid: true}, UpdatedAt: at, ID: id,
		})
	})
	if err != nil {
		return fmt.Errorf("settings: arr instance %d pull options: %w", id, err)
	}
	return nil
}

// SetArrInstanceSyncOptions stores a Prowlarr connection's sync options.
func (c *Cache) SetArrInstanceSyncOptions(ctx context.Context, id int64, options ProwlarrSync, at int64) error {
	encoded, err := json.Marshal(options)
	if err != nil {
		return fmt.Errorf("settings: encode sync options: %w", err)
	}
	err = c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetArrInstanceSyncOptions(ctx, settingsdb.SetArrInstanceSyncOptionsParams{
			SyncJson: sql.NullString{String: string(encoded), Valid: true}, UpdatedAt: at, ID: id,
		})
	})
	if err != nil {
		return fmt.Errorf("settings: arr instance %d sync options: %w", id, err)
	}
	return nil
}

// ArrInstanceRequest is what CreateArrInstance/UpdateArrInstance accept for
// a connection's own facts -- never the API key, which each has its own
// dedicated path (Create's own apiKey argument, SetArrInstanceAPIKey).
type ArrInstanceRequest struct {
	App        ArrApp
	Name       string
	BaseURL    string
	CategoryID *int64
	Enabled    bool
	// PushMonitoring sends monitoring changes back to the *Arr; off unless the owner turns it on.
	PushMonitoring bool
}

func validateArrInstance(request ArrInstanceRequest) config.Problems {
	var problems config.Problems
	switch request.App {
	case ArrAppLidarr, ArrAppSonarr, ArrAppRadarr, ArrAppReadarr, ArrAppChaptarr, ArrAppWhisparr, ArrAppProwlarr, ArrAppMylar, ArrAppKapowarr, ArrAppComicarr:
	default:
		problems = append(problems, config.Problem{
			Path: "app", Value: string(request.App),
			Expectation: "one of lidarr, sonarr, radarr, readarr, chaptarr, whisparr, mylar3, kapowarr, comicarr",
		})
	}
	if strings.TrimSpace(request.Name) == "" {
		problems = append(problems, config.Problem{Path: "name", Expectation: "not empty"})
	}
	if strings.TrimSpace(request.BaseURL) == "" {
		problems = append(problems, config.Problem{Path: "base_url", Expectation: "not empty"})
	}
	return problems
}

// ArrInstances reads every configured connection. Bypasses the snapshot,
// the same as DownloadFolders -- nothing else in this process reads one yet.
func (c *Cache) ArrInstances(ctx context.Context) ([]ArrInstance, error) {
	rows, err := c.queries.ListArrInstances(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: list arr instances: %w", err)
	}
	instances := make([]ArrInstance, len(rows))
	for index, row := range rows {
		instances[index] = convertArrInstance(row)
	}
	return instances, nil
}

// GetArrInstance answers one connection by id. A missing id surfaces
// sql.ErrNoRows, wrapped.
func (c *Cache) GetArrInstance(ctx context.Context, id int64) (ArrInstance, error) {
	row, err := c.queries.GetArrInstance(ctx, id)
	if err != nil {
		return ArrInstance{}, fmt.Errorf("settings: get arr instance %d: %w", id, err)
	}
	return convertArrInstance(row), nil
}

// CreateArrInstance adds one connection, sealing apiKey at rest.
func (c *Cache) CreateArrInstance(
	ctx context.Context, request ArrInstanceRequest, apiKey secrets.Secret, at int64,
) (ArrInstance, error) {
	if c.cipher == nil {
		return ArrInstance{}, ErrSecretsUnavailable
	}
	if request.CategoryID != nil {
		if _, found := c.Snapshot().Category(*request.CategoryID); !found {
			return ArrInstance{}, fmt.Errorf("%w: category %d", ErrNotFound, *request.CategoryID)
		}
	}
	problems := validateArrInstance(request)
	if apiKey.IsZero() {
		problems = append(problems, config.Problem{Path: "api_key", Expectation: "not empty"})
	}
	if len(problems) > 0 {
		return ArrInstance{}, problems
	}
	sealed, err := c.cipher.Seal(apiKey)
	if err != nil {
		return ArrInstance{}, fmt.Errorf("settings: seal arr instance api key: %w", err)
	}

	var created settingsdb.ArrInstance
	err = c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		var err error
		created, err = queries.CreateArrInstance(ctx, settingsdb.CreateArrInstanceParams{
			App: string(request.App), Name: request.Name, BaseUrl: request.BaseURL, ApiKey: sealed,
			CategoryID: nullInt64(request.CategoryID), Enabled: boolToInt(request.Enabled),
			CreatedAt: at, UpdatedAt: at, PushMonitoring: boolToInt(request.PushMonitoring),
		})
		return err
	})
	if err != nil {
		return ArrInstance{}, fmt.Errorf("settings: create arr instance: %w", err)
	}
	return convertArrInstance(created), nil
}

// UpdateArrInstance changes a connection's own facts -- never its api_key,
// SetArrInstanceAPIKey's own job.
func (c *Cache) UpdateArrInstance(ctx context.Context, id int64, request ArrInstanceRequest, at int64) (ArrInstance, error) {
	if _, err := c.GetArrInstance(ctx, id); err != nil {
		return ArrInstance{}, err
	}
	if request.CategoryID != nil {
		if _, found := c.Snapshot().Category(*request.CategoryID); !found {
			return ArrInstance{}, fmt.Errorf("%w: category %d", ErrNotFound, *request.CategoryID)
		}
	}
	if problems := validateArrInstance(request); len(problems) > 0 {
		return ArrInstance{}, problems
	}

	err := c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.UpdateArrInstance(ctx, settingsdb.UpdateArrInstanceParams{
			Name: request.Name, BaseUrl: request.BaseURL, CategoryID: nullInt64(request.CategoryID),
			Enabled: boolToInt(request.Enabled), UpdatedAt: at, ID: id, PushMonitoring: boolToInt(request.PushMonitoring),
		})
	})
	if err != nil {
		return ArrInstance{}, fmt.Errorf("settings: update arr instance %d: %w", id, err)
	}
	return c.GetArrInstance(ctx, id)
}

// SetArrInstanceSyncPeople switches the people sync of one connection.
func (c *Cache) SetArrInstanceSyncPeople(ctx context.Context, id int64, on bool, at int64) error {
	err := c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetArrInstanceSyncPeople(ctx, settingsdb.SetArrInstanceSyncPeopleParams{SyncPeople: boolToInt(on), UpdatedAt: at, ID: id})
	})
	if err != nil {
		return fmt.Errorf("settings: arr instance %d people sync: %w", id, err)
	}
	return nil
}

// SetArrInstancePeopleSynced records the first people sync of a connection; a later one leaves it.
func (c *Cache) SetArrInstancePeopleSynced(ctx context.Context, id, at int64) error {
	err := c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetArrInstancePeopleSynced(ctx, settingsdb.SetArrInstancePeopleSyncedParams{PeopleSyncedAt: at, ID: id})
	})
	if err != nil {
		return fmt.Errorf("settings: arr instance %d people sync: %w", id, err)
	}
	return nil
}

// SetArrInstanceAPIKey is separate from UpdateArrInstance because Seal makes a fresh nonce each call, so resealing on every edit would be churn.
func (c *Cache) SetArrInstanceAPIKey(ctx context.Context, id int64, apiKey secrets.Secret, at int64) error {
	if c.cipher == nil {
		return ErrSecretsUnavailable
	}
	if apiKey.IsZero() {
		return config.Problems{{Path: "api_key", Expectation: "not empty"}}
	}
	sealed, err := c.cipher.Seal(apiKey)
	if err != nil {
		return fmt.Errorf("settings: seal arr instance api key: %w", err)
	}
	err = c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.SetArrInstanceAPIKey(ctx, settingsdb.SetArrInstanceAPIKeyParams{
			ApiKey: sealed, UpdatedAt: at, ID: id,
		})
	})
	if err != nil {
		return fmt.Errorf("settings: set arr instance %d api key: %w", id, err)
	}
	return nil
}

// DecryptedAPIKey opens id's own sealed key -- the one place the raw
// credential exists, for the one call site (the sync job's own REST client)
// that must actually send it. Every other reader sees only Mask().
func (c *Cache) DecryptedAPIKey(ctx context.Context, id int64) (secrets.Secret, error) {
	if c.cipher == nil {
		return "", ErrSecretsUnavailable
	}
	row, err := c.queries.GetArrInstance(ctx, id)
	if err != nil {
		return "", fmt.Errorf("settings: get arr instance %d: %w", id, err)
	}
	opened, err := c.cipher.Open(row.ApiKey)
	if err != nil {
		return "", fmt.Errorf("settings: open arr instance %d api key: %w", id, err)
	}
	return opened, nil
}

// SetArrInstanceSyncResult records a sync run's own outcome, informational
// only -- errMsg empty means the last run succeeded.
func (c *Cache) SetArrInstanceSyncResult(ctx context.Context, id int64, at int64, errMsg string) error {
	err := c.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return c.queries.WithTx(tx).SetArrInstanceSyncResult(ctx, settingsdb.SetArrInstanceSyncResultParams{
			LastSyncedAt:  sql.NullInt64{Int64: at, Valid: true},
			LastSyncError: sql.NullString{String: errMsg, Valid: errMsg != ""},
			ID:            id,
		})
	})
	if err != nil {
		return fmt.Errorf("settings: set arr instance %d sync result: %w", id, err)
	}
	return nil
}

// DeleteArrInstance removes one connection. Deleting one that does not
// exist is not an error -- DELETE already answers "gone" either way.
func (c *Cache) DeleteArrInstance(ctx context.Context, id int64) error {
	err := c.writeRows(ctx, func(ctx context.Context, queries *settingsdb.Queries) error {
		return queries.DeleteArrInstance(ctx, id)
	})
	if err != nil {
		return fmt.Errorf("settings: delete arr instance %d: %w", id, err)
	}
	return nil
}

func convertArrInstance(row settingsdb.ArrInstance) ArrInstance {
	return ArrInstance{
		ID: row.ID, App: ArrApp(row.App), Name: row.Name, BaseURL: row.BaseUrl,
		CategoryID: nullInt64Ptr(row.CategoryID), Enabled: row.Enabled != 0,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		LastSyncedAt: nullInt64Ptr(row.LastSyncedAt), LastSyncError: row.LastSyncError.String,
		PushMonitoring: row.PushMonitoring != 0, LastPushedAt: nullInt64Ptr(row.LastPushedAt), SyncJSON: row.SyncJson.String,
		LastPush: lastPush(row.LastPushJson), SyncPeople: row.SyncPeople != 0, PeopleSyncedAt: row.PeopleSyncedAt,
	}
}

// lastPush reads the stored result; an unreadable one is as none.
func lastPush(stored string) *ArrPush {
	var push ArrPush
	if stored == "" || json.Unmarshal([]byte(stored), &push) != nil {
		return nil
	}
	return &push
}

// SetArrInstancePushed records when monitoring changes were last sent back to the connection's *Arr.
func (c *Cache) SetArrInstancePushed(ctx context.Context, id, at int64, result ArrPush) error {
	stored, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("settings: arr instance %d pushed: %w", id, err)
	}
	err = c.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return c.queries.WithTx(tx).SetArrInstancePushed(ctx, settingsdb.SetArrInstancePushedParams{LastPushedAt: sql.NullInt64{Int64: at, Valid: true}, LastPushJson: string(stored), ID: id})
	})
	if err != nil {
		return fmt.Errorf("settings: arr instance %d pushed: %w", id, err)
	}
	return nil
}
