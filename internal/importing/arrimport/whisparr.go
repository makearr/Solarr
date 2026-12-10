package arrimport

import (
	"context"
)

// WhisparrItem is GET /api/v3/movie of Whisparr v3 trimmed to what an import maps: a scene or a film, named by the
// StashDB id Whisparr keeps as its foreign id.
type WhisparrItem struct {
	ID               int64  `json:"id"`
	Title            string `json:"title"`
	ItemType         string `json:"itemType"`
	StashID          string `json:"stashId"`
	ForeignID        string `json:"foreignId"`
	TPDBID           string `json:"tpdbId"`
	StudioTitle      string `json:"studioTitle"`
	StudioForeignID  string `json:"studioForeignId"`
	ReleaseDate      string `json:"releaseDate"`
	Year             int    `json:"year"`
	Code             string `json:"code"`
	Monitored        bool   `json:"monitored"`
	HasFile          bool   `json:"hasFile"`
	RootFolderPath   string `json:"rootFolderPath"`
	QualityProfileID int64  `json:"qualityProfileId"`
}

// Identifier is the id the scene is matched by: StashDB's, which a v3 Whisparr's foreign id is, or ThePornDB's, which
// a v5 Whisparr keys everything by.
func (i WhisparrItem) Identifier() string {
	_, id := i.Identity()
	return id
}

// Identity is the server ("stashdb" or "theporndb") and the id the scene is matched by.
func (i WhisparrItem) Identity() (server, id string) {
	switch {
	case i.StashID != "":
		return ServerStashDB, i.StashID
	case i.TPDBID != "" && keyedByTPDB(i.ForeignID, i.TPDBID):
		return ServerThePornDB, i.TPDBID
	}
	return ServerStashDB, i.ForeignID
}

// The servers a Whisparr's ids belong to.
const (
	ServerStashDB   = "stashdb"
	ServerThePornDB = "theporndb"
)

// keyedByTPDB says the foreign id is ThePornDB's: v5 writes the bare uuid, or "tpdbid:" before it for a film.
func keyedByTPDB(foreignID, tpdbID string) bool {
	return foreignID == "" || foreignID == tpdbID || foreignID == "tpdbid:"+tpdbID
}

// Identity is the server and id the performer is matched by; a v5 Whisparr's foreign id is ThePornDB's.
func (p WhisparrPerformer) Identity() (server, id string) {
	if p.TPDBID != "" && keyedByTPDB(p.ForeignID, p.TPDBID) {
		return ServerThePornDB, p.TPDBID
	}
	return ServerStashDB, p.ForeignID
}

// Identity is the server and id the studio is matched by.
func (s WhisparrStudio) Identity() (server, id string) {
	if s.TPDBID != "" && keyedByTPDB(s.ForeignID, s.TPDBID) {
		return ServerThePornDB, s.TPDBID
	}
	return ServerStashDB, s.ForeignID
}

// WhisparrPerformer is GET /api/v3/performer trimmed to what an import maps.
type WhisparrPerformer struct {
	ID               int64  `json:"id"`
	FullName         string `json:"fullName"`
	ForeignID        string `json:"foreignId"`
	TPDBID           string `json:"tpdbId"`
	Monitored        bool   `json:"monitored"`
	RootFolderPath   string `json:"rootFolderPath"`
	QualityProfileID int64  `json:"qualityProfileId"`
	SceneCount       int    `json:"sceneCount"`
	// TotalSceneCount, TotalMovieCount and TotalJavCount are what the instance's server lists for the performer (v5).
	TotalSceneCount int `json:"totalSceneCount"`
	TotalMovieCount int `json:"totalMovieCount"`
	TotalJavCount   int `json:"totalJavCount"`
}

// WhisparrStudio is GET /api/v3/studio trimmed to what an import maps.
type WhisparrStudio struct {
	ID               int64  `json:"id"`
	Title            string `json:"title"`
	ForeignID        string `json:"foreignId"`
	TPDBID           string `json:"tpdbId"`
	Network          string `json:"network"`
	Monitored        bool   `json:"monitored"`
	RootFolderPath   string `json:"rootFolderPath"`
	QualityProfileID int64  `json:"qualityProfileId"`
}

// Whisparr paths of its resources, for the monitored flag a push writes.
const (
	WhisparrScenePath     = "/api/v3/movie"
	WhisparrPerformerPath = "/api/v3/performer"
	WhisparrStudioPath    = "/api/v3/studio"
)

// WhisparrClient is the REST client for one Whisparr v3 instance.
type WhisparrClient struct{ inner LidarrClient }

// Whisparr reads the same instance as a Whisparr: the transport and key are shared, only the API version differs.
func (c LidarrClient) Whisparr() WhisparrClient { return WhisparrClient{inner: c} }

// SystemStatus is the connection test.
func (c WhisparrClient) SystemStatus(ctx context.Context) (LidarrStatus, error) {
	var status LidarrStatus
	if err := c.inner.get(ctx, "/api/v3/system/status", &status); err != nil {
		return LidarrStatus{}, err
	}
	return status, nil
}

// RootFolders answers the instance's root folders.
func (c WhisparrClient) RootFolders(ctx context.Context) ([]LidarrRootFolder, error) {
	var folders []LidarrRootFolder
	if err := c.inner.get(ctx, "/api/v3/rootfolder", &folders); err != nil {
		return nil, err
	}
	return folders, nil
}

// Items answers every scene and film of the instance. Whisparr answers a large library as one response of over a hundred
// megabytes, minutes in coming, so it is decoded as it arrives.
func (c WhisparrClient) Items(ctx context.Context) ([]WhisparrItem, error) {
	var items []WhisparrItem
	if err := c.inner.getStream(ctx, WhisparrScenePath, &items); err != nil {
		return nil, err
	}
	return items, nil
}

// Performers answers every performer the instance knows, monitored or not.
func (c WhisparrClient) Performers(ctx context.Context) ([]WhisparrPerformer, error) {
	var performers []WhisparrPerformer
	if err := c.inner.getStream(ctx, WhisparrPerformerPath, &performers); err != nil {
		return nil, err
	}
	return performers, nil
}

// Studios answers every studio the instance knows, monitored or not.
func (c WhisparrClient) Studios(ctx context.Context) ([]WhisparrStudio, error) {
	var studios []WhisparrStudio
	if err := c.inner.getStream(ctx, WhisparrStudioPath, &studios); err != nil {
		return nil, err
	}
	return studios, nil
}

// QualityProfiles answers the instance's quality profiles.
func (c WhisparrClient) QualityProfiles(ctx context.Context) ([]SonarrQualityProfile, error) {
	var profiles []SonarrQualityProfile
	if err := c.inner.get(ctx, "/api/v3/qualityprofile", &profiles); err != nil {
		return nil, err
	}
	return profiles, nil
}

// DownloadClients answers the instance's download clients.
func (c WhisparrClient) DownloadClients(ctx context.Context) ([]DownloadClient, error) {
	return c.inner.downloadClients(ctx, "/api/v3/downloadclient")
}

// RemotePathMappings answers the instance's Remote Path Mappings.
func (c WhisparrClient) RemotePathMappings(ctx context.Context) ([]RemotePathMapping, error) {
	return c.inner.remotePathMappings(ctx, "/api/v3/remotepathmapping")
}

// MediaManagement answers the instance's Media Management settings.
func (c WhisparrClient) MediaManagement(ctx context.Context) (MediaManagement, error) {
	var settings MediaManagement
	if err := c.inner.get(ctx, "/api/v3/config/mediamanagement", &settings); err != nil {
		return MediaManagement{}, err
	}
	return settings, nil
}

// ImportLists answers the instance's import lists.
func (c WhisparrClient) ImportLists(ctx context.Context) ([]ImportList, error) {
	return c.inner.importLists(ctx, "/api/v3/importlist")
}

// Indexers answers the instance's indexers.
func (c WhisparrClient) Indexers(ctx context.Context) ([]Indexer, error) {
	return c.inner.indexers(ctx, "/api/v3/indexer")
}

// SetMonitored writes the monitored flag of one scene, performer or studio, by its resource path and id.
func (c WhisparrClient) SetMonitored(ctx context.Context, path string, id int64, monitored bool) error {
	return c.inner.SetMonitored(ctx, path, id, monitored)
}
