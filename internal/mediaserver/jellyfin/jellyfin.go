// Package jellyfin is the client for a Jellyfin server, signed in with an API key from its dashboard or with a user name and password.
package jellyfin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/mediaserver"
)

// Client talks to one Jellyfin server.
type Client struct {
	doer mediaserver.Doer
	base string
	key  string
	// emby says the server is an Emby: the same calls under /emby, with the token also in its own header.
	emby bool
	// session is set when the connection signs in with a user name and password; the key is then empty.
	session *mediaserver.Session
	// indexes hold the id index per media type, built on first use for the life of the client.
	indexMu sync.Mutex
	indexes map[string]*idIndex
}

// New builds a client for the server at base with the API key.
func New(doer mediaserver.Doer, base, key string) *Client {
	return &Client{doer: doer, base: base, key: key}
}

// NewLogin builds a client that signs in as username; the password may be empty, as Jellyfin allows.
func NewLogin(doer mediaserver.Doer, base, username, password string) *Client {
	client := &Client{doer: doer, base: base}
	client.session = mediaserver.NewSession(func(ctx context.Context) (string, error) {
		return client.signIn(ctx, username, password)
	})
	return client
}

// NewEmby builds a client for an Emby server, whose API is Jellyfin's ancestor: calls go under /emby.
func NewEmby(doer mediaserver.Doer, base, key string) *Client {
	return &Client{doer: doer, base: mediaserver.Join(base, "/emby"), key: key, emby: true}
}

// NewEmbyLogin is NewLogin for an Emby server.
func NewEmbyLogin(doer mediaserver.Doer, base, username, password string) *Client {
	client := NewLogin(doer, mediaserver.Join(base, "/emby"), username, password)
	client.emby = true
	return client
}

const clientIdentity = `Client="Solarr", Device="Solarr", DeviceId="solarr", Version="1"`

func (c *Client) signIn(ctx context.Context, username, password string) (string, error) {
	var reply struct {
		AccessToken string `json:"AccessToken"`
	}
	body := struct {
		Username string `json:"Username"`
		Pw       string `json:"Pw"`
	}{username, password}
	header := http.Header{"Authorization": {"MediaBrowser " + clientIdentity}}
	if err := mediaserver.Call(ctx, c.doer, http.MethodPost, mediaserver.Join(c.base, "/Users/AuthenticateByName"), header, body, &reply); err != nil {
		return "", mediaserver.Refused(err)
	}
	if reply.AccessToken == "" {
		return "", fmt.Errorf("%w: the server sent no token", mediaserver.ErrRejected)
	}
	return reply.AccessToken, nil
}

func (c *Client) header(token string) http.Header {
	if c.session == nil {
		token = c.key
	}
	header := http.Header{"Authorization": {fmt.Sprintf("MediaBrowser %s, Token=%q", clientIdentity, token)}}
	if c.emby {
		header.Set("X-Emby-Token", token)
	}
	return header
}

func (c *Client) call(ctx context.Context, method, address string, body, into any) error {
	return mediaserver.CallSigned(ctx, c.doer, c.session, c.header, method, address, body, into)
}

// Test reads the public server facts, then asks for the library list, which only an administrator's key may do.
func (c *Client) Test(ctx context.Context) (mediaserver.Info, error) {
	var public struct {
		ServerName string `json:"ServerName"`
		Version    string `json:"Version"`
	}
	if err := mediaserver.Call(ctx, c.doer, http.MethodGet, mediaserver.Join(c.base, "/System/Info/Public"), nil, nil, &public); err != nil {
		return mediaserver.Info{}, err
	}
	info := mediaserver.Info{Name: public.ServerName, Version: public.Version}
	_, err := c.Libraries(ctx)
	switch {
	case err == nil:
		info.Admin = true
	case isNotAdmin(err):
		return info, nil
	default:
		return info, err
	}
	return info, nil
}

func isNotAdmin(err error) bool { return err != nil && errors.Is(err, mediaserver.ErrNotAdmin) }

// Libraries lists the virtual folders (libraries) with their paths.
func (c *Client) Libraries(ctx context.Context) ([]mediaserver.Library, error) {
	var folders []struct {
		Name           string   `json:"Name"`
		ItemID         string   `json:"ItemId"`
		CollectionType string   `json:"CollectionType"`
		Locations      []string `json:"Locations"`
	}
	if err := c.call(ctx, http.MethodGet, mediaserver.Join(c.base, "/Library/VirtualFolders"), nil, &folders); err != nil {
		return nil, mediaserver.Refused(err)
	}
	libraries := make([]mediaserver.Library, len(folders))
	for index, folder := range folders {
		libraries[index] = mediaserver.Library{ID: folder.ItemID, Name: folder.Name, Type: folder.CollectionType, Paths: folder.Locations}
	}
	return libraries, nil
}

// Users lists the accounts.
func (c *Client) Users(ctx context.Context) ([]mediaserver.User, error) {
	var accounts []struct {
		ID   string `json:"Id"`
		Name string `json:"Name"`
	}
	if err := c.call(ctx, http.MethodGet, mediaserver.Join(c.base, "/Users"), nil, &accounts); err != nil {
		return nil, mediaserver.Refused(err)
	}
	users := make([]mediaserver.User, len(accounts))
	for index, account := range accounts {
		users[index] = mediaserver.User{ID: account.ID, Name: account.Name}
	}
	return users, nil
}

// maxTargetedPaths is how many paths of one batch are told one by one before the whole library is scanned instead.
const maxTargetedPaths = 50

// Changed tells the server of the paths in one call, or scans when there are many.
func (c *Client) Changed(ctx context.Context, changes []mediaserver.Change) error {
	if len(changes) == 0 {
		return nil
	}
	if len(changes) > maxTargetedPaths {
		return c.call(ctx, http.MethodPost, mediaserver.Join(c.base, "/Library/Refresh"), nil, nil)
	}
	type update struct {
		Path       string `json:"Path"`
		UpdateType string `json:"UpdateType"`
	}
	updates := make([]update, len(changes))
	for index, change := range changes {
		updates[index] = update{Path: change.Path, UpdateType: updateType(change.Kind)}
	}
	body := struct {
		Updates []update `json:"Updates"`
	}{updates}
	return c.call(ctx, http.MethodPost, mediaserver.Join(c.base, "/Library/Media/Updated"), body, nil)
}

func updateType(kind string) string {
	switch kind {
	case "created":
		return "Created"
	case "deleted":
		return "Deleted"
	default:
		return "Modified"
	}
}

// Announce shows a message in every active session that can be remote controlled.
func (c *Client) Announce(ctx context.Context, text string) error {
	var sessions []struct {
		ID                    string `json:"Id"`
		IsActive              bool   `json:"IsActive"`
		SupportsRemoteControl bool   `json:"SupportsRemoteControl"`
	}
	if err := c.call(ctx, http.MethodGet, mediaserver.Join(c.base, "/Sessions"), nil, &sessions); err != nil {
		return err
	}
	message := struct {
		Header    string `json:"Header"`
		Text      string `json:"Text"`
		TimeoutMs int    `json:"TimeoutMs"`
	}{Header: "Solarr", Text: text, TimeoutMs: 8000}
	var failures []error
	for _, session := range sessions {
		if !session.IsActive || !session.SupportsRemoteControl {
			continue
		}
		address := mediaserver.Join(c.base, "/Sessions/"+url.PathEscape(session.ID)+"/Message")
		// A session that just ended refuses the message; the others still get it.
		if err := c.call(ctx, http.MethodPost, address, message, nil); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// Played lists a user's items by last play, newest first, with their files and provider ids.
func (c *Client) Played(ctx context.Context, userID string, since int64, offset, limit int) ([]mediaserver.Play, bool, error) {
	query := url.Values{
		"Recursive": {"true"}, "SortBy": {"DatePlayed"}, "SortOrder": {"Descending"}, "Fields": {"Path,ProviderIds"},
		"IncludeItemTypes": {"Movie,Episode,Audio,AudioBook,Book,Video"}, "EnableUserData": {"true"}, "EnableImages": {"false"},
		"StartIndex": {strconv.Itoa(offset)}, "Limit": {strconv.Itoa(limit)},
	}
	var page struct {
		Items []struct {
			Path        string            `json:"Path"`
			RunTime     int64             `json:"RunTimeTicks"`
			ProviderIDs map[string]string `json:"ProviderIds"`
			UserData    struct {
				Played    bool       `json:"Played"`
				PlayCount int64      `json:"PlayCount"`
				Position  int64      `json:"PlaybackPositionTicks"`
				Last      *time.Time `json:"LastPlayedDate"`
			} `json:"UserData"`
		} `json:"Items"`
	}
	if err := c.call(ctx, http.MethodGet, mediaserver.Join(c.base, "/Users/"+url.PathEscape(userID)+"/Items?"+query.Encode()), nil, &page); err != nil {
		return nil, false, mediaserver.Refused(err)
	}
	plays := make([]mediaserver.Play, 0, len(page.Items))
	for _, item := range page.Items {
		data := item.UserData
		if data.Last == nil || data.Last.Unix() < since {
			return plays, true, nil
		}
		ids := make(map[string]string, len(item.ProviderIDs))
		for name, id := range item.ProviderIDs {
			ids[strings.ToLower(name)] = id
		}
		plays = append(plays, mediaserver.Play{
			Path: item.Path, ProviderIDs: ids, Played: data.Played, PlayCount: data.PlayCount,
			PositionMS: data.Position / 10000, DurationMS: item.RunTime / 10000, LastPlayed: data.Last.Unix(),
		})
	}
	return plays, len(page.Items) < limit, nil
}

// Playing implements mediaserver.NowPlayer.
func (c *Client) Playing(ctx context.Context) ([]string, error) {
	var sessions []struct {
		NowPlaying *struct {
			Path string `json:"Path"`
		} `json:"NowPlayingItem"`
	}
	if err := c.call(ctx, http.MethodGet, mediaserver.Join(c.base, "/Sessions"), nil, &sessions); err != nil {
		return nil, mediaserver.Refused(err)
	}
	var paths []string
	for _, session := range sessions {
		if session.NowPlaying != nil && session.NowPlaying.Path != "" {
			paths = append(paths, session.NowPlaying.Path)
		}
	}
	return paths, nil
}

// OwnsImage implements mediaserver.ImageFetcher: only the item picture addresses toItem writes.
func (c *Client) OwnsImage(address string) bool {
	prefix := mediaserver.Join(c.base, "/Items/")
	return strings.HasPrefix(address, prefix) && strings.Contains(address[len(prefix):], "/Images/")
}

// FetchImage implements mediaserver.ImageFetcher.
func (c *Client) FetchImage(ctx context.Context, address string, limit int64) ([]byte, error) {
	if !c.OwnsImage(address) {
		return nil, mediaserver.ErrItemNotFound
	}
	return mediaserver.FetchSigned(ctx, c.doer, c.session, c.header, address, limit)
}
