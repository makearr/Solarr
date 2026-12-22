package arrimport

import (
	"context"
	"strconv"
)

// SonarrSeason is one season's monitored flag as Sonarr holds it.
type SonarrSeason struct {
	SeasonNumber int  `json:"seasonNumber"`
	Monitored    bool `json:"monitored"`
}

// SonarrSeries is GET /api/v3/series trimmed to what an import maps: the TVDB id is the identity.
type SonarrSeries struct {
	ID                int64          `json:"id"`
	Title             string         `json:"title"`
	TVDBID            int64          `json:"tvdbId"`
	TVMazeID          int64          `json:"tvMazeId"`
	TMDBID            int64          `json:"tmdbId"`
	IMDbID            string         `json:"imdbId"`
	Monitored         bool           `json:"monitored"`
	SeriesType        string         `json:"seriesType"`
	RootFolderPath    string         `json:"rootFolderPath"`
	QualityProfileID  int64          `json:"qualityProfileId"`
	LanguageProfileID int64          `json:"languageProfileId"`
	Seasons           []SonarrSeason `json:"seasons"`
	Tags              []int64        `json:"tags"`
	Statistics        struct {
		EpisodeFileCount int64 `json:"episodeFileCount"`
	} `json:"statistics"`
}

// HasFiles says Sonarr holds at least one episode file of the series.
func (s SonarrSeries) HasFiles() bool { return s.Statistics.EpisodeFileCount > 0 }

// Sonarr reads the same instance as a Sonarr: the transport and key are shared, only the API version differs.
func (c LidarrClient) Sonarr() SonarrClient { return SonarrClient{inner: c} }

// SonarrClient is the REST client for one Sonarr v3/v4 instance: GET only, API key only (ADR-52).
type SonarrClient struct{ inner LidarrClient }

// SystemStatus is the connection test.
func (c SonarrClient) SystemStatus(ctx context.Context) (LidarrStatus, error) {
	var status LidarrStatus
	if err := c.inner.get(ctx, "/api/v3/system/status", &status); err != nil {
		return LidarrStatus{}, err
	}
	return status, nil
}

// RootFolders answers the instance's root folders.
func (c SonarrClient) RootFolders(ctx context.Context) ([]LidarrRootFolder, error) {
	var folders []LidarrRootFolder
	if err := c.inner.get(ctx, "/api/v3/rootfolder", &folders); err != nil {
		return nil, err
	}
	return folders, nil
}

// Series answers every series in the instance.
func (c SonarrClient) Series(ctx context.Context) ([]SonarrSeries, error) {
	var series []SonarrSeries
	if err := c.inner.get(ctx, "/api/v3/series", &series); err != nil {
		return nil, err
	}
	return series, nil
}

// SonarrEpisode is one episode's monitored flag and whether Sonarr has a file for it.
type SonarrEpisode struct {
	ID            int64 `json:"id"`
	SeasonNumber  int   `json:"seasonNumber"`
	EpisodeNumber int   `json:"episodeNumber"`
	Monitored     bool  `json:"monitored"`
	HasFile       bool  `json:"hasFile"`
}

// Episodes answers every episode of one series, with the monitoring Sonarr holds for each.
func (c SonarrClient) Episodes(ctx context.Context, seriesID int64) ([]SonarrEpisode, error) {
	var episodes []SonarrEpisode
	if err := c.inner.get(ctx, "/api/v3/episode?seriesId="+strconv.FormatInt(seriesID, 10), &episodes); err != nil {
		return nil, err
	}
	return episodes, nil
}

// ReleaseProfile is one release profile: words a release must or must not carry and words that raise its score, for
// the series or artists with one of Tags (all of them when it has none).
type ReleaseProfile struct {
	ID        int64    `json:"id"`
	Name      string   `json:"name"`
	Enabled   bool     `json:"enabled"`
	Required  []string `json:"required"`
	Ignored   []string `json:"ignored"`
	Preferred []struct {
		Key   string `json:"key"`
		Value int64  `json:"value"`
	} `json:"preferred"`
	Tags []int64 `json:"tags"`
	// IndexerID limits the profile to one indexer; 0 is every indexer.
	IndexerID int64 `json:"indexerId"`
}

// ReleaseProfiles answers the instance's release profiles.
func (c SonarrClient) ReleaseProfiles(ctx context.Context) ([]ReleaseProfile, error) {
	var profiles []ReleaseProfile
	if err := c.inner.get(ctx, "/api/v3/releaseprofile", &profiles); err != nil {
		return nil, err
	}
	return profiles, nil
}

// SonarrTag is one of the instance's tags: series carry tag ids, the label is what a person reads.
type SonarrTag struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
}

// Tags answers the instance's tags, so a series' tag ids can be read as labels.
func (c SonarrClient) Tags(ctx context.Context) ([]SonarrTag, error) {
	var tags []SonarrTag
	if err := c.inner.get(ctx, "/api/v3/tag", &tags); err != nil {
		return nil, err
	}
	return tags, nil
}

// ScoredProfile is a quality profile's id, name and custom format scores.
type ScoredProfile struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// FormatItems are the score each custom format adds in the profile (Sonarr v4; absent before).
	FormatItems []struct {
		Format int64 `json:"format"`
		Score  int64 `json:"score"`
	} `json:"formatItems"`
	// MinFormatScore is the total below which the profile refuses a release.
	MinFormatScore int64 `json:"minFormatScore"`
}

// CustomFormat is a custom format: a release matches when its specifications do.
type CustomFormat struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Specifications []struct {
		Implementation string `json:"implementation"`
		Negate         bool   `json:"negate"`
		Required       bool   `json:"required"`
		Fields         []struct {
			Name  string `json:"name"`
			Value any    `json:"value"`
		} `json:"fields"`
	} `json:"specifications"`
}

// CustomFormats answers the instance's custom formats (Sonarr v4); an instance without them answers an error.
func (c SonarrClient) CustomFormats(ctx context.Context) ([]CustomFormat, error) {
	var formats []CustomFormat
	if err := c.inner.get(ctx, "/api/v3/customformat", &formats); err != nil {
		return nil, err
	}
	return formats, nil
}

// QualityProfiles answers the instance's quality profiles, so a series' profile id can be read as a name.
func (c SonarrClient) QualityProfiles(ctx context.Context) ([]ScoredProfile, error) {
	var profiles []ScoredProfile
	if err := c.inner.get(ctx, "/api/v3/qualityprofile", &profiles); err != nil {
		return nil, err
	}
	return profiles, nil
}

// DownloadClients answers the instance's download clients, their address and category.
func (c SonarrClient) DownloadClients(ctx context.Context) ([]DownloadClient, error) {
	return c.inner.downloadClients(ctx, "/api/v3/downloadclient")
}

// RemotePathMappings answers the instance's Remote Path Mappings.
func (c SonarrClient) RemotePathMappings(ctx context.Context) ([]RemotePathMapping, error) {
	return c.inner.remotePathMappings(ctx, "/api/v3/remotepathmapping")
}

// MediaManagement answers the instance's Media Management settings.
func (c SonarrClient) MediaManagement(ctx context.Context) (MediaManagement, error) {
	var settings MediaManagement
	if err := c.inner.get(ctx, "/api/v3/config/mediamanagement", &settings); err != nil {
		return MediaManagement{}, err
	}
	return settings, nil
}

// ImportLists answers the instance's import lists.
func (c SonarrClient) ImportLists(ctx context.Context) ([]ImportList, error) {
	return c.inner.importLists(ctx, "/api/v3/importlist")
}

// Indexers answers the instance's indexers.
func (c SonarrClient) Indexers(ctx context.Context) ([]Indexer, error) {
	return c.inner.indexers(ctx, "/api/v3/indexer")
}

// SetMonitored writes the monitored flag of one resource, by its collection path and id.
func (c SonarrClient) SetMonitored(ctx context.Context, path string, id int64, monitored bool) error {
	return c.inner.SetMonitored(ctx, path, id, monitored)
}

// ScoredProfiles are QualityProfiles, named as the release filter conversion asks for them.
func (c SonarrClient) ScoredProfiles(ctx context.Context) ([]ScoredProfile, error) {
	return c.QualityProfiles(ctx)
}

// ReleaseProfiles answers Lidarr's release profiles.
func (c LidarrClient) ReleaseProfiles(ctx context.Context) ([]ReleaseProfile, error) {
	var profiles []ReleaseProfile
	if err := c.get(ctx, "/api/v1/releaseprofile", &profiles); err != nil {
		return nil, err
	}
	return profiles, nil
}

// CustomFormats answers Lidarr's custom formats; an instance without them answers an error.
func (c LidarrClient) CustomFormats(ctx context.Context) ([]CustomFormat, error) {
	var formats []CustomFormat
	if err := c.get(ctx, "/api/v1/customformat", &formats); err != nil {
		return nil, err
	}
	return formats, nil
}

// ScoredProfiles answers Lidarr's quality profiles with their custom format scores.
func (c LidarrClient) ScoredProfiles(ctx context.Context) ([]ScoredProfile, error) {
	var profiles []ScoredProfile
	if err := c.get(ctx, "/api/v1/qualityprofile", &profiles); err != nil {
		return nil, err
	}
	return profiles, nil
}
