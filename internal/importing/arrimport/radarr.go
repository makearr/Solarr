package arrimport

import "context"

// RadarrMovie is GET /api/v3/movie trimmed to what an import maps: the TMDB id is the identity.
type RadarrMovie struct {
	ID                  int64   `json:"id"`
	Title               string  `json:"title"`
	Year                int     `json:"year"`
	TMDBID              int64   `json:"tmdbId"`
	IMDbID              string  `json:"imdbId"`
	Monitored           bool    `json:"monitored"`
	MinimumAvailability string  `json:"minimumAvailability"`
	RootFolderPath      string  `json:"rootFolderPath"`
	QualityProfileID    int64   `json:"qualityProfileId"`
	HasFile             bool    `json:"hasFile"`
	Tags                []int64 `json:"tags"`
}

// RadarrClient is the REST client for one Radarr v3/v4/v5 instance: GET only, API key only (ADR-52).
type RadarrClient struct{ app }

// Radarr reads the same instance as a Radarr: the transport and key are shared, only the API version differs.
func (c LidarrClient) Radarr() RadarrClient { return RadarrClient{app{inner: c, version: "v3"}} }

// Movies answers every movie in the instance.
func (c RadarrClient) Movies(ctx context.Context) ([]RadarrMovie, error) {
	return read[[]RadarrMovie](ctx, c.inner, "/api/v3/movie")
}
