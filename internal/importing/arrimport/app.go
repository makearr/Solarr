package arrimport

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

// app is what Radarr, Sonarr, Readarr and Whisparr answer alike, each under its own API version.
type app struct {
	inner   LidarrClient
	version string
}

func (a app) path(resource string) string { return "/api/" + a.version + "/" + resource }

// SystemStatus is the connection test.
func (a app) SystemStatus(ctx context.Context) (LidarrStatus, error) {
	return read[LidarrStatus](ctx, a.inner, a.path("system/status"))
}

// RootFolders answers the instance's root folders.
func (a app) RootFolders(ctx context.Context) ([]LidarrRootFolder, error) {
	return read[[]LidarrRootFolder](ctx, a.inner, a.path("rootfolder"))
}

// QualityProfiles answers the instance's quality profiles, so an item's profile id can be read as a name.
func (a app) QualityProfiles(ctx context.Context) ([]ScoredProfile, error) {
	return read[[]ScoredProfile](ctx, a.inner, a.path("qualityprofile"))
}

// DownloadClients answers the instance's download clients, their address and category.
func (a app) DownloadClients(ctx context.Context) ([]DownloadClient, error) {
	return a.inner.downloadClients(ctx, a.path("downloadclient"))
}

// RemotePathMappings answers the instance's Remote Path Mappings.
func (a app) RemotePathMappings(ctx context.Context) ([]RemotePathMapping, error) {
	return read[[]RemotePathMapping](ctx, a.inner, a.path("remotepathmapping"))
}

// MediaManagement answers the instance's Media Management settings.
func (a app) MediaManagement(ctx context.Context) (MediaManagement, error) {
	return read[MediaManagement](ctx, a.inner, a.path("config/mediamanagement"))
}

// ImportLists answers the instance's import lists.
func (a app) ImportLists(ctx context.Context) ([]ImportList, error) {
	return a.inner.importLists(ctx, a.path("importlist"))
}

// Indexers answers the instance's indexers.
func (a app) Indexers(ctx context.Context) ([]Indexer, error) {
	return a.inner.indexers(ctx, a.path("indexer"))
}

// SetMonitored writes the monitored flag of one resource, by its collection path and id.
func (a app) SetMonitored(ctx context.Context, path string, id int64, monitored bool) error {
	return a.inner.SetMonitored(ctx, path, id, monitored)
}

// read answers one resource of an instance, the zero value with an error.
func read[T any](ctx context.Context, c LidarrClient, path string) (T, error) {
	var answer T
	if err := c.get(ctx, path, &answer); err != nil {
		var none T
		return none, err
	}
	return answer, nil
}

// idBatch is how many ids one read names; the address must stay short.
const idBatch = 100

// byIDs reads exactly the items named. An app refuses a whole batch naming one it no longer has, so such a batch is
// read item by item.
func byIDs[T any](ctx context.Context, c LidarrClient, path, parameter string, ids []int64) ([]T, error) {
	var found []T
	for batch := range slices.Chunk(ids, idBatch) {
		query := url.Values{}
		for _, id := range batch {
			query.Add(parameter, strconv.FormatInt(id, 10))
		}
		listed, err := read[[]T](ctx, c, path+"?"+query.Encode())
		if err == nil {
			found = append(found, listed...)
			continue
		}
		if status := statusOf(err); status != http.StatusInternalServerError && status != http.StatusNotFound {
			return nil, err
		}
		for _, id := range batch {
			one, err := read[T](ctx, c, path+"/"+strconv.FormatInt(id, 10))
			if statusOf(err) == http.StatusNotFound {
				continue
			}
			if err != nil {
				return nil, err
			}
			found = append(found, one)
		}
	}
	return found, nil
}

// statusOf is the status an app refused a request with, 0 for any other error.
func statusOf(err error) int {
	var refused *httpx.StatusError
	if errors.As(err, &refused) {
		return refused.Status
	}
	return 0
}
