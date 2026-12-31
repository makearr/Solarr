package arrimport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

// comicarrGuard is the header Comicarr demands on every request that changes something, the sign-in included.
const (
	comicarrGuardHeader = "X-Requested-With"
	comicarrGuard       = "ComicarrFrontend"
)

// ComicarrClient is the REST client for one Comicarr instance. Its series list answers only a signed-in session, so the
// connection's key holds "user:password".
type ComicarrClient struct {
	inner   LidarrClient
	cookies []*http.Cookie
}

// Comicarr reads the same instance as a Comicarr.
func (c LidarrClient) Comicarr() *ComicarrClient { return &ComicarrClient{inner: c} }

func (c *ComicarrClient) login(ctx context.Context) error {
	if c.cookies != nil {
		return nil
	}
	username, password, found := strings.Cut(c.inner.apiKey, ":")
	if !found {
		return errors.New("arrimport: comicarr needs a user name and a password")
	}
	body, err := json.Marshal(map[string]string{"username": username, "password": password})
	if err != nil {
		return err
	}
	response, err := c.send(ctx, http.MethodPost, "/api/auth/login", body)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	var answer struct {
		Success bool `json:"success"`
	}
	raw, err := httpx.ReadLimited(response.Body, maxLidarrResponseBytes)
	if err != nil {
		return fmt.Errorf("arrimport: comicarr sign-in: %w", err)
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return fmt.Errorf("arrimport: decode response for /api/auth/login: %w", err)
	}
	if !answer.Success || len(response.Cookies()) == 0 {
		return &httpx.StatusError{Status: http.StatusUnauthorized}
	}
	c.cookies = response.Cookies()
	return nil
}

func (c *ComicarrClient) send(ctx context.Context, method, endpoint string, body []byte) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.inner.baseURL+endpoint, reader)
	if err != nil {
		return nil, fmt.Errorf("arrimport: build request for %s: %w", endpoint, err)
	}
	if method != http.MethodGet {
		request.Header.Set(comicarrGuardHeader, comicarrGuard)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	for _, cookie := range c.cookies {
		request.AddCookie(cookie)
	}
	response, err := c.inner.client.Do(ctx, request)
	if err != nil {
		return nil, fmt.Errorf("arrimport: %s: %w", endpoint, err)
	}
	return response, nil
}

func (c *ComicarrClient) get(ctx context.Context, endpoint string, into any) error {
	if err := c.login(ctx); err != nil {
		return err
	}
	response, err := c.send(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := httpx.ReadLimited(response.Body, maxLidarrResponseBytes)
	if err != nil {
		return fmt.Errorf("arrimport: read response for %s: %w", endpoint, err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("arrimport: decode response for %s: %w", endpoint, err)
	}
	return nil
}

func (c *ComicarrClient) put(ctx context.Context, endpoint string, body []byte) error {
	if err := c.login(ctx); err != nil {
		return err
	}
	response, err := c.send(ctx, http.MethodPut, endpoint, body)
	if err != nil {
		return err
	}
	return response.Body.Close()
}

type comicarrConfig struct {
	Version             string `json:"version"`
	ComicDir            string `json:"comic_dir"`
	Destination         string `json:"destination_dir"`
	MangaDir            string `json:"manga_dir"`
	MangaDestinationDir string `json:"manga_destination_dir"`
}

// SystemStatus is the connection test: a sign-in and the version the settings name.
func (c *ComicarrClient) SystemStatus(ctx context.Context) (LidarrStatus, error) {
	var config comicarrConfig
	err := c.get(ctx, "/api/config", &config)
	return LidarrStatus{Version: config.Version}, err
}

// RootFolders answers where Comicarr files comics and manga.
func (c *ComicarrClient) RootFolders(ctx context.Context) ([]LidarrRootFolder, error) {
	var config comicarrConfig
	if err := c.get(ctx, "/api/config", &config); err != nil {
		return nil, err
	}
	var folders []LidarrRootFolder
	for _, pair := range [][2]string{{config.Destination, config.ComicDir}, {config.MangaDestinationDir, config.MangaDir}} {
		folder := pair[0]
		if folder == "" {
			folder = pair[1]
		}
		folder = strings.TrimRight(folder, "/")
		if folder != "" && (len(folders) == 0 || folders[0].Path != folder) {
			folders = append(folders, LidarrRootFolder{ID: int64(len(folders) + 1), Path: folder})
		}
	}
	return folders, nil
}

// comicarrManga marks a series Comicarr identifies by MangaDex: "md-<id>".
const comicarrManga = "md-"

// Series answers every series Comicarr holds.
func (c *ComicarrClient) Series(ctx context.Context) ([]ComicSeries, error) {
	roots, err := c.RootFolders(ctx)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		ID       string          `json:"ComicID"`
		Name     string          `json:"ComicName"`
		Year     string          `json:"ComicYear"`
		Status   string          `json:"Status"`
		Location string          `json:"ComicLocation"`
		Content  string          `json:"ContentType"`
		MangaDex string          `json:"MangaDexID"`
		Have     json.RawMessage `json:"Have"`
	}
	if err := c.get(ctx, "/api/series", &rows); err != nil {
		return nil, err
	}
	series := make([]ComicSeries, len(rows))
	for i, row := range rows {
		year, _ := strconv.Atoi(strings.TrimSpace(row.Year))
		one := ComicSeries{
			ID: row.ID, Title: row.Name, Year: year, Manga: row.Content == "manga", MangaDex: row.MangaDex,
			Monitored: !strings.EqualFold(row.Status, "Paused"), HasFiles: mylarHas(row.Have),
			Folder: row.Location, RootFolder: rootOf(row.Location, roots),
		}
		if id, manga := strings.CutPrefix(row.ID, comicarrManga); manga {
			one.MangaDex = id
		} else {
			one.ComicVine = strings.TrimPrefix(row.ID, "4050-")
		}
		series[i] = one
	}
	return series, nil
}

// rootOf is the root folder a series lies under, else the folder holding it.
func rootOf(location string, roots []LidarrRootFolder) string {
	best := ""
	for _, root := range roots {
		if strings.HasPrefix(location, root.Path+"/") && len(root.Path) > len(best) {
			best = root.Path
		}
	}
	if best == "" && location != "" {
		return path.Dir(location)
	}
	return best
}

// ComicIssue is one issue or chapter of a series and what Comicarr intends with it.
type ComicIssue struct {
	ID     string `json:"id"`
	Number string `json:"number"`
	Status string `json:"status"`
}

// Issues answers a series' issues or chapters; annuals are numbered apart and left out.
func (c *ComicarrClient) Issues(ctx context.Context, seriesID string) ([]ComicIssue, error) {
	var answer struct {
		Issues []ComicIssue `json:"issues"`
	}
	err := c.get(ctx, "/api/series/"+url.PathEscape(seriesID), &answer)
	return answer.Issues, err
}

// SetSeriesMonitored resumes or pauses a series.
func (c *ComicarrClient) SetSeriesMonitored(ctx context.Context, seriesID string, monitored bool) error {
	action := "pause"
	if monitored {
		action = "resume"
	}
	return c.put(ctx, "/api/series/"+url.PathEscape(seriesID)+"/"+action, nil)
}

// The two issue states that say whether an issue is wanted; every other one records what happened to it.
const (
	ComicIssueWanted  = "Wanted"
	ComicIssueSkipped = "Skipped"
)

// SetIssueMonitored marks an issue wanted or skipped.
func (c *ComicarrClient) SetIssueMonitored(ctx context.Context, issueID string, monitored bool) error {
	status := ComicIssueSkipped
	if monitored {
		status = ComicIssueWanted
	}
	body, err := json.Marshal(map[string]string{"status": status})
	if err != nil {
		return err
	}
	return c.put(ctx, "/api/series/issues/"+url.PathEscape(issueID)+"/status", body)
}
