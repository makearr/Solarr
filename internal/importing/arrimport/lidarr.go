// Package arrimport is ADR-52's home: one REST client per *Arr over its documented API and API key only, writing only a resource's monitored flag for a connection whose owner enabled it (2026-10-31); only Lidarr is wired at stage 4.
package arrimport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

// maxLidarrResponseBytes bounds one call's read at 128 MiB, above musicbrainz's 16 MiB because Lidarr's Album objects are large; a larger answer is refused.
const maxLidarrResponseBytes = 128 << 20

// ErrResponseTooLarge reports a response this package refused to finish
// reading past maxLidarrResponseBytes.
var ErrResponseTooLarge = errors.New("arrimport: response exceeded the size limit")

// LidarrStatus is GET /api/v1/system/status's own shape, trimmed to what a
// connection test needs.
type LidarrStatus struct {
	AppName string `json:"appName"`
	Version string `json:"version"`
}

// LidarrRootFolder is one of Lidarr's own configured root folders --
// ADR-52's "root folders are matched by path against roots Solarr
// already knows".
type LidarrRootFolder struct {
	ID   int64  `json:"id"`
	Path string `json:"path"`
}

// LidarrArtist is GET /api/v1/artist's shape trimmed to what todo 4.13 imports; ForeignArtistID is the artist's MusicBrainz id (ADR-8).
type LidarrArtist struct {
	ID                int64  `json:"id"`
	ArtistName        string `json:"artistName"`
	SortName          string `json:"sortName"`
	ForeignArtistID   string `json:"foreignArtistId"`
	Monitored         bool   `json:"monitored"`
	RootFolderPath    string `json:"rootFolderPath"`
	QualityProfileID  int64  `json:"qualityProfileId"`
	MetadataProfileID int64  `json:"metadataProfileId"`
	// MonitorNewItems is "all", "new" or "none": what the artist does with albums that appear later.
	MonitorNewItems string  `json:"monitorNewItems"`
	Tags            []int64 `json:"tags"`
	Statistics      struct {
		TrackFileCount int64 `json:"trackFileCount"`
		// AlbumCount is every album Lidarr lists for the artist.
		AlbumCount int64 `json:"albumCount"`
	} `json:"statistics"`
}

// HasFiles says Lidarr holds at least one track file of the artist.
func (a LidarrArtist) HasFiles() bool { return a.Statistics.TrackFileCount > 0 }

// LidarrAlbum is GET /api/v1/album's own shape, trimmed to what todo 4.13
// imports. ForeignAlbumID is Lidarr's own field name for the release
// group's MusicBrainz id.
type LidarrAlbum struct {
	ID             int64  `json:"id"`
	Title          string `json:"title"`
	ArtistID       int64  `json:"artistId"`
	ForeignAlbumID string `json:"foreignAlbumId"`
	Monitored      bool   `json:"monitored"`
	// ReleaseDate is an ISO timestamp, empty for an album with no date.
	ReleaseDate string `json:"releaseDate"`
	// SecondaryTypes and Genres are what Lidarr knows of the album from MusicBrainz, read to tell spoken word from music.
	SecondaryTypes []string `json:"secondaryTypes"`
	Genres         []string `json:"genres"`
	Statistics     struct {
		TrackFileCount  int64 `json:"trackFileCount"`
		TotalTrackCount int64 `json:"totalTrackCount"`
	} `json:"statistics"`
}

// Complete is an album Lidarr holds every track of.
func (a LidarrAlbum) Complete() bool {
	return a.Statistics.TotalTrackCount > 0 && a.Statistics.TrackFileCount >= a.Statistics.TotalTrackCount
}

// LidarrQualityProfile is GET /api/v1/qualityprofile's shape, report only (ADR-52) since no Solarr profile-creation UI can propose a mapping yet (todo 4.3).
type LidarrQualityProfile struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// LidarrMetadataProfile is GET /api/v1/metadataprofile's own shape: which album types an artist's discography brings in.
type LidarrMetadataProfile struct {
	ID                  int64                `json:"id"`
	Name                string               `json:"name"`
	PrimaryAlbumTypes   []LidarrAlbumTypeUse `json:"primaryAlbumTypes"`
	SecondaryAlbumTypes []LidarrAlbumTypeUse `json:"secondaryAlbumTypes"`
}

// LidarrAlbumTypeUse is one album type of a metadata profile and whether the profile allows it.
type LidarrAlbumTypeUse struct {
	AlbumType struct {
		Name string `json:"name"`
	} `json:"albumType"`
	Allowed bool `json:"allowed"`
}

// LidarrTag is GET /api/v1/tag's own shape.
type LidarrTag struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
}

// LidarrClient is a thin REST client over one Lidarr instance's own
// documented v1 API. API key only, sent as X-Api-Key -- no writes back to
// the source (ADR-52).
type LidarrClient struct {
	client  *httpx.Client
	baseURL string
	apiKey  string
	// listed is called for each entry of a long list as it arrives.
	listed func()
}

// Counting is the client calling listed for each entry a long list answers, to show how far it is read.
func (c LidarrClient) Counting(listed func()) LidarrClient {
	c.listed = listed
	return c
}

// NewLidarrClient builds one over an already-configured httpx.Client (its
// own rate limiter/breaker/proxy policy, ADR-13/ADR-58 -- this package has
// no opinion on any of that).
func NewLidarrClient(client *httpx.Client, baseURL, apiKey string) LidarrClient {
	return LidarrClient{client: client, baseURL: strings.TrimRight(baseURL, "/"), apiKey: apiKey}
}

// SystemStatus answers the instance's own version -- ADR-52's connection
// test: a wrong base URL or API key fails here, before anything else asks it.
func (c LidarrClient) SystemStatus(ctx context.Context) (LidarrStatus, error) {
	return read[LidarrStatus](ctx, c, "/api/v1/system/status")
}

// RootFolders answers every root folder Lidarr itself knows about.
func (c LidarrClient) RootFolders(ctx context.Context) ([]LidarrRootFolder, error) {
	return read[[]LidarrRootFolder](ctx, c, "/api/v1/rootfolder")
}

// Artists answers every artist in the instance's own library.
func (c LidarrClient) Artists(ctx context.Context) ([]LidarrArtist, error) {
	return read[[]LidarrArtist](ctx, c, "/api/v1/artist")
}

// Albums answers every album for one artist.
func (c LidarrClient) Albums(ctx context.Context, artistID int64) ([]LidarrAlbum, error) {
	return read[[]LidarrAlbum](ctx, c, "/api/v1/album?artistId="+strconv.FormatInt(artistID, 10))
}

// AlbumsByID answers the albums named, in batches, and no others.
func (c LidarrClient) AlbumsByID(ctx context.Context, ids []int64) ([]LidarrAlbum, error) {
	return byIDs[LidarrAlbum](ctx, c, "/api/v1/album", "albumIds", ids)
}

// AllAlbums answers every album of every artist in one read, which a large library makes far bigger than any other answer.
func (c LidarrClient) AllAlbums(ctx context.Context) ([]LidarrAlbum, error) {
	return streamList[LidarrAlbum](ctx, c, "/api/v1/album")
}

// QualityProfiles answers every quality profile configured on the instance
// -- a report only (this type's own doc comment).
func (c LidarrClient) QualityProfiles(ctx context.Context) ([]LidarrQualityProfile, error) {
	return read[[]LidarrQualityProfile](ctx, c, "/api/v1/qualityprofile")
}

// Tags answers every tag configured on the instance.
func (c LidarrClient) Tags(ctx context.Context) ([]LidarrTag, error) {
	return read[[]LidarrTag](ctx, c, "/api/v1/tag")
}

// DownloadClient is one download client an *Arr instance uses, from /api/v1/downloadclient -- the
// v1 shape Lidarr and Prowlarr share. Its secrets come back masked, so none is read.
type DownloadClient struct {
	Name           string
	Implementation string
	Protocol       string
	Enabled        bool
	Host           string
	Port           int64
	UseSSL         bool
	URLBase        string
	Category       string
	// Priority is the *Arr's own, 1 to 50; zero when it sends none.
	Priority int
	// Username is where the *Arr keeps one (qBittorrent); the password comes back masked, so none is read.
	Username string
}

type downloadClientWire struct {
	Name           string `json:"name"`
	Implementation string `json:"implementation"`
	Protocol       string `json:"protocol"`
	Enable         bool   `json:"enable"`
	Priority       int    `json:"priority"`
	Fields         []struct {
		Name  string          `json:"name"`
		Value json.RawMessage `json:"value"`
	} `json:"fields"`
}

// DownloadClients answers the instance's download clients, their address and category.
func (c LidarrClient) DownloadClients(ctx context.Context) ([]DownloadClient, error) {
	return c.downloadClients(ctx, "/api/v1/downloadclient")
}

// RemotePathMapping is one of an *Arr's Remote Path Mappings: where a download client's host says a download is, and where the *Arr sees it.
type RemotePathMapping struct {
	Host       string `json:"host"`
	RemotePath string `json:"remotePath"`
	LocalPath  string `json:"localPath"`
}

// RemotePathMappings answers the instance's Remote Path Mappings.
func (c LidarrClient) RemotePathMappings(ctx context.Context) ([]RemotePathMapping, error) {
	return read[[]RemotePathMapping](ctx, c, "/api/v1/remotepathmapping")
}

// downloadClients reads one *Arr's download clients from its own API version's path; the field shapes are shared.
func (c LidarrClient) downloadClients(ctx context.Context, path string) ([]DownloadClient, error) {
	var wire []downloadClientWire
	if err := c.get(ctx, path, &wire); err != nil {
		return nil, err
	}
	clients := make([]DownloadClient, len(wire))
	for index, entry := range wire {
		client := DownloadClient{
			Name: entry.Name, Implementation: entry.Implementation, Protocol: entry.Protocol, Enabled: entry.Enable, Priority: entry.Priority,
		}
		for _, field := range entry.Fields {
			decode := func(target any) error {
				// An *Arr leaves value out for an unset field: nothing to read, not a malformed answer.
				if len(field.Value) == 0 {
					return nil
				}
				if err := json.Unmarshal(field.Value, target); err != nil {
					return fmt.Errorf("arrimport: download client %q field %q: %w", entry.Name, field.Name, err)
				}
				return nil
			}
			switch field.Name {
			case "host":
				if err := decode(&client.Host); err != nil {
					return nil, err
				}
			case "port":
				if err := decode(&client.Port); err != nil {
					return nil, err
				}
			case "useSsl":
				if err := decode(&client.UseSSL); err != nil {
					return nil, err
				}
			case "urlBase":
				if err := decode(&client.URLBase); err != nil {
					return nil, err
				}
			case "username":
				if err := decode(&client.Username); err != nil {
					return nil, err
				}
			case "category", "musicCategory", "tvCategory", "movieCategory":
				var category string
				if err := decode(&category); err != nil {
					return nil, err
				}
				if category != "" && client.Category == "" {
					client.Category = category
				}
			}
		}
		clients[index] = client
	}
	return clients, nil
}

// BaseURL is the client's address as a URL: scheme, host, port and its URL base.
func (d DownloadClient) BaseURL() string {
	scheme := "http"
	if d.UseSSL {
		scheme = "https"
	}
	base := strings.Trim(d.URLBase, "/")
	address := scheme + "://" + net.JoinHostPort(strings.Trim(d.Host, "[]"), strconv.FormatInt(d.Port, 10))
	if base != "" {
		address += "/" + base
	}
	return address
}

// get is the common request: GET with the API key header, bounded read, decode; httpx.Client.Do turns a non-2xx (a wrong key is 401) into *httpx.StatusError.
func (c LidarrClient) get(ctx context.Context, path string, into any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return fmt.Errorf("arrimport: build request for %s: %w", path, err)
	}
	request.Header.Set("X-Api-Key", c.apiKey)
	return c.decode(ctx, request, path, into)
}

// decode sends the request and decodes its bounded answer; path names it in errors, without a key in its query.
func (c LidarrClient) decode(ctx context.Context, request *http.Request, path string, into any) error {
	response, err := c.client.Do(ctx, request)
	if err != nil {
		return fmt.Errorf("arrimport: %s: %w", path, err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := httpx.ReadLimited(response.Body, maxLidarrResponseBytes)
	var tooLarge *httpx.TooLargeError
	if errors.As(err, &tooLarge) {
		return fmt.Errorf("arrimport: %s: %w (over %d bytes)", path, ErrResponseTooLarge, maxLidarrResponseBytes)
	}
	if err != nil {
		return fmt.Errorf("arrimport: read response for %s: %w", path, err)
	}
	if err := json.Unmarshal(body, into); err != nil {
		return fmt.Errorf("arrimport: decode response for %s: %w", path, err)
	}
	return nil
}

// streamList is read for a list too large to hold as text: each entry is decoded as it arrives.
func streamList[T any](ctx context.Context, c LidarrClient, path string) ([]T, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("arrimport: build request for %s: %w", path, err)
	}
	request.Header.Set("X-Api-Key", c.apiKey)
	response, err := c.client.Do(ctx, request)
	if err != nil {
		return nil, fmt.Errorf("arrimport: %s: %w", path, err)
	}
	defer func() { _ = response.Body.Close() }()
	limited := &io.LimitedReader{R: response.Body, N: maxStreamedResponseBytes + 1}
	list, err := decodeList[T](limited, c.listed)
	if err != nil && limited.N <= 0 {
		return nil, fmt.Errorf("arrimport: %s: %w (over %d bytes)", path, ErrResponseTooLarge, maxStreamedResponseBytes)
	}
	if err != nil {
		return nil, fmt.Errorf("arrimport: decode response for %s: %w", path, err)
	}
	return list, nil
}

func decodeList[T any](body io.Reader, listed func()) ([]T, error) {
	decoder := json.NewDecoder(body)
	switch start, err := decoder.Token(); {
	case err != nil:
		return nil, err
	case start == nil:
		return nil, nil
	case start != json.Delim('['):
		return nil, fmt.Errorf("a list expected, got %v", start)
	}
	var list []T
	for decoder.More() {
		var entry T
		if err := decoder.Decode(&entry); err != nil {
			return nil, err
		}
		list = append(list, entry)
		if listed != nil {
			listed()
		}
	}
	// The closing bracket tells a whole list from one the connection cut short.
	_, err := decoder.Token()
	return list, err
}

// maxStreamedResponseBytes bounds a streamed list: a Whisparr library of tens of thousands of scenes answers over 120 MiB, a large Lidarr's albums more.
const maxStreamedResponseBytes = 1 << 30

// SetMonitored writes one resource's monitored flag: the resource is read, changed in that one field and written back, so
// nothing else of it changes. path is the resource's collection ("/api/v3/movie"), id the *Arr's own.
func (c LidarrClient) SetMonitored(ctx context.Context, path string, id int64, monitored bool) error {
	target := path + "/" + strconv.FormatInt(id, 10)
	var resource map[string]json.RawMessage
	if err := c.get(ctx, target, &resource); err != nil {
		return err
	}
	flag, err := json.Marshal(monitored)
	if err != nil {
		return err
	}
	resource["monitored"] = flag
	// Chaptarr's book also carries the flag under its format's name.
	var format string
	if json.Unmarshal(resource["mediaType"], &format) == nil {
		if _, kept := resource[format+"Monitored"]; kept {
			resource[format+"Monitored"] = flag
		}
	}
	body, err := json.Marshal(resource)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPut, c.baseURL+target, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("arrimport: build request for %s: %w", target, err)
	}
	request.Header.Set("X-Api-Key", c.apiKey)
	request.Header.Set("Content-Type", "application/json")
	response, err := c.client.Do(ctx, request)
	if err != nil {
		return fmt.Errorf("arrimport: PUT %s: %w", target, err)
	}
	return response.Body.Close()
}

// MediaManagement is GET config/mediamanagement trimmed to what a library's File Management can take; Lidarr, Sonarr
// and Radarr share the shape, each with its own word for the file date and its own unmonitor flag.
type MediaManagement struct {
	DownloadPropersAndRepacks string `json:"downloadPropersAndRepacks"`
	RescanAfterRefresh        string `json:"rescanAfterRefresh"`
	FileDate                  string `json:"fileDate"`
	DeleteEmptyFolders        bool   `json:"deleteEmptyFolders"`
	ImportExtraFiles          bool   `json:"importExtraFiles"`
	ExtraFileExtensions       string `json:"extraFileExtensions"`
	RecycleBinCleanupDays     int64  `json:"recycleBinCleanupDays"`
	SetPermissionsLinux       bool   `json:"setPermissionsLinux"`
	ChmodFolder               string `json:"chmodFolder"`
	ChownGroup                string `json:"chownGroup"`
	CreateEmptyArtistFolders  bool   `json:"createEmptyArtistFolders"`
	EpisodeTitleRequired      string `json:"episodeTitleRequired"`
	UnmonitorTracks           bool   `json:"autoUnmonitorPreviouslyDownloadedTracks"`
	UnmonitorEpisodes         bool   `json:"autoUnmonitorPreviouslyDownloadedEpisodes"`
	UnmonitorMovies           bool   `json:"autoUnmonitorPreviouslyDownloadedMovies"`
}

// MediaManagement answers the instance's Media Management settings.
func (c LidarrClient) MediaManagement(ctx context.Context) (MediaManagement, error) {
	return read[MediaManagement](ctx, c, "/api/v1/config/mediamanagement")
}

// NamingConfig is GET config/naming trimmed to what a library's naming can take.
type NamingConfig struct {
	RenameTracks             bool   `json:"renameTracks"`
	ReplaceIllegalCharacters bool   `json:"replaceIllegalCharacters"`
	ColonReplacementFormat   int    `json:"colonReplacementFormat"`
	StandardTrackFormat      string `json:"standardTrackFormat"`
	MultiDiscTrackFormat     string `json:"multiDiscTrackFormat"`
	ArtistFolderFormat       string `json:"artistFolderFormat"`
}

// NamingConfig answers the instance's naming formats; Lidarr 3 numbers its colon replacement (0 delete ... 4 smart).
func (c LidarrClient) NamingConfig(ctx context.Context) (NamingConfig, error) {
	return read[NamingConfig](ctx, c, "/api/v1/config/naming")
}

// Indexer is one of an *Arr's indexers as an import reads it: where it answers and with what key.
type Indexer struct {
	Name           string
	Implementation string
	Protocol       string
	Enabled        bool
	BaseURL        string
	APIKey         string
	Categories     []int
}

type indexerWire struct {
	Name                    string `json:"name"`
	Implementation          string `json:"implementation"`
	Protocol                string `json:"protocol"`
	EnableRss               bool   `json:"enableRss"`
	EnableAutomaticSearch   bool   `json:"enableAutomaticSearch"`
	EnableInteractiveSearch bool   `json:"enableInteractiveSearch"`
	Fields                  []struct {
		Name  string          `json:"name"`
		Value json.RawMessage `json:"value"`
	} `json:"fields"`
}

// indexers reads one *Arr's indexers from its own API version's path. An indexer is enabled when it takes part in any
// search; the Newznab and Torznab ones carry the address and key Solarr can search them with.
func (c LidarrClient) indexers(ctx context.Context, path string) ([]Indexer, error) {
	var wire []indexerWire
	if err := c.get(ctx, path, &wire); err != nil {
		return nil, err
	}
	out := make([]Indexer, len(wire))
	for index, entry := range wire {
		found := Indexer{Name: entry.Name, Implementation: entry.Implementation, Protocol: entry.Protocol,
			Enabled: entry.EnableRss || entry.EnableAutomaticSearch || entry.EnableInteractiveSearch}
		for _, field := range entry.Fields {
			switch field.Name {
			case "baseUrl":
				_ = json.Unmarshal(field.Value, &found.BaseURL)
			case "apiKey":
				_ = json.Unmarshal(field.Value, &found.APIKey)
			case "categories":
				_ = json.Unmarshal(field.Value, &found.Categories)
			}
		}
		out[index] = found
	}
	return out, nil
}

// ImportLists answers Lidarr's import lists.
func (c LidarrClient) ImportLists(ctx context.Context) ([]ImportList, error) {
	return c.importLists(ctx, "/api/v1/importlist")
}

// ImportList is one of an *Arr's import lists as a pull reads it: its kind and its settings by field name.
type ImportList struct {
	Name           string
	Implementation string
	Enabled        bool
	RootFolderPath string
	Fields         map[string]string
}

type importListWire struct {
	Name           string `json:"name"`
	Implementation string `json:"implementation"`
	Enable         bool   `json:"enable"`
	Enabled        bool   `json:"enabled"`
	EnableAuto     bool   `json:"enableAuto"`
	RootFolderPath string `json:"rootFolderPath"`
	Fields         []struct {
		Name  string          `json:"name"`
		Value json.RawMessage `json:"value"`
	} `json:"fields"`
}

// importLists reads one *Arr's import lists; each field's value is kept as the text it was (a number as its digits).
func (c LidarrClient) importLists(ctx context.Context, path string) ([]ImportList, error) {
	var wire []importListWire
	if err := c.get(ctx, path, &wire); err != nil {
		return nil, err
	}
	out := make([]ImportList, len(wire))
	for index, entry := range wire {
		found := ImportList{Name: entry.Name, Implementation: entry.Implementation, Enabled: entry.Enable || entry.Enabled || entry.EnableAuto,
			RootFolderPath: entry.RootFolderPath, Fields: map[string]string{}}
		for _, field := range entry.Fields {
			var text string
			if json.Unmarshal(field.Value, &text) != nil {
				text = strings.Trim(string(field.Value), `"`)
			}
			found.Fields[field.Name] = text
		}
		out[index] = found
	}
	return out, nil
}

// Indexers answers Lidarr's indexers.
func (c LidarrClient) Indexers(ctx context.Context) ([]Indexer, error) {
	return c.indexers(ctx, "/api/v1/indexer")
}

// Masked says a secret came back as the *Arr's mask (all asterisks), which is not the secret: current *Arrs hide every key.
func Masked(secret string) bool {
	return secret != "" && strings.Trim(secret, "*") == ""
}
