// Package remoteimage keeps provider pictures (posters, photos, logos) in Solarr's own image cache, fetched once when
// first asked for and resized like cover art, so the browser never talks to a provider's CDN.
package remoteimage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/platform/artwork"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/hitcount"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/keyedlock"
)

// ErrNotAllowed means the address is neither on a provider's image host nor one the library holds.
var ErrNotAllowed = errors.New("remoteimage: not an allowed image address")

// ErrUnavailable means the provider did not hand over a usable picture.
var ErrUnavailable = errors.New("remoteimage: the picture could not be fetched")

// maxBytes bounds one fetched picture.
const maxBytes = 20 << 20

// Doer is the one method of httpx.Client this package needs.
type Doer interface {
	Get(ctx context.Context, url string) (*http.Response, error)
}

// Crops is where the person's choice of the part of a picture to show is kept.
type Crops interface {
	// CropOf answers the crop of the picture at the address; false shows the whole picture.
	CropOf(ctx context.Context, address string) (artwork.Crop, bool)
}

// Local fetches pictures a connection of the person's own serves, behind its sign-in; the address is never a provider's.
type Local interface {
	// Owns says the address is a picture of one of the person's connections.
	Owns(ctx context.Context, address string) bool
	Fetch(ctx context.Context, address string, limit int64) ([]byte, error)
}

// Peers are the paired instances, asked for a picture by its address.
type Peers interface {
	Picture(ctx context.Context, address string) ([]byte, bool)
}

// Held says whether the library itself names an address as a picture of a work or person, whatever host it is on.
type Held interface {
	Holds(ctx context.Context, address string) (bool, error)
}

// Cache fetches and stores pictures under Dir, which the cache budget evicts by age and size; a library item's
// picture is promoted to CoverDir, which the budget never touches.
type Cache struct {
	HTTP Doer
	FS   fsx.FS
	Dir  string
	// CoverDir holds the pictures of library items; empty keeps everything in Dir.
	CoverDir string
	// Hosts are the image hosts that may be fetched, each matching itself and its subdomains.
	Hosts []string
	// Held lets through any public https address the library holds as a picture, so a studio's CDN is not refused; optional.
	Held Held
	// Peers hands over a picture a paired instance already keeps, asked before the provider; optional.
	Peers Peers
	// Local serves the pictures of the person's media servers; optional.
	Local Local
	// Lookups counts the pictures found already cached; optional.
	Lookups *hitcount.Counter
	// Clock dates a use of a cached picture, which Shrink goes by; without it uses are not recorded.
	Clock clock.Clock
	// Crops answers the part of a picture to keep when its sizes are made; optional.
	Crops Crops

	locks keyedlock.Locks
}

// DefaultHosts are the CDNs the TV, film, book and album providers' pictures live on.
var DefaultHosts = []string{
	"image.tmdb.org", "thetvdb.com", "tvmaze.com", "anilist.co", "fanart.tv", "coverartarchive.org", "wikimedia.org",
	"openlibrary.org", "books.google.com", "googleusercontent.com", "media-amazon.com", "mzstatic.com", "fantlab.ru", "hardcover.app", "stashdb.org", "fansdb.cc", "theporndb.net", "dzcdn.net",
}

// Key is the cache key an address is stored under; it is stable, so a repeat request finds the file.
func Key(address string) string {
	sum := sha256.Sum256([]byte(address))
	return "remote-" + hex.EncodeToString(sum[:12])
}

func (c *Cache) allowed(ctx context.Context, address string) bool {
	if c.Local != nil && c.Local.Owns(ctx, address) {
		return true
	}
	if c.allowedHost(address) {
		return true
	}
	if c.Held == nil || !publicAddress(address) {
		return false
	}
	held, err := c.Held.Holds(ctx, address)
	return err == nil && held
}

// publicAddress says the address is an https one without a login in it.
func publicAddress(address string) bool {
	parsed, err := url.Parse(address)
	return err == nil && parsed.Scheme == "https" && parsed.User == nil
}

func (c *Cache) allowedHost(address string) bool {
	if !publicAddress(address) {
		return false
	}
	parsed, _ := url.Parse(address)
	host := strings.ToLower(parsed.Hostname())
	for _, allowed := range c.Hosts {
		if host == allowed || strings.HasSuffix(host, "."+allowed) {
			return true
		}
	}
	return false
}

// Ensure makes sure the picture at the address is cached at every size and answers its cache key; an address off the
// providers' hosts is served only once Adopt has fetched it.
func (c *Cache) Ensure(ctx context.Context, address string) (string, error) {
	return c.ensure(ctx, address, false)
}

// Adopt is Promote for an address the library itself holds (a podcast feed's cover, from any host): the host list does
// not apply, the connection's own address guard does, and the picture is kept so Ensure serves it afterwards.
func (c *Cache) Adopt(ctx context.Context, address string) (string, error) {
	return c.promote(ctx, address, true)
}

func (c *Cache) ensure(ctx context.Context, address string, trusted bool) (string, error) {
	key := Key(address)
	switch {
	case trusted && !publicAddress(address):
		return "", ErrNotAllowed
	case !trusted && !c.cached(key) && !c.stored(key) && !c.allowed(ctx, address):
		return "", ErrNotAllowed
	}
	if c.cached(key) || c.stored(key) {
		c.Lookups.Hit()
		c.renew(key)
		return key, nil
	}
	c.Lookups.Miss()
	release := c.locks.Lock(key)
	defer release()
	if c.cached(key) || c.stored(key) {
		return key, nil
	}
	source, err := c.download(ctx, address)
	if err != nil {
		return "", err
	}
	var crop *artwork.Crop
	if c.Crops != nil {
		if chosen, found := c.Crops.CropOf(ctx, address); found {
			crop = &chosen
		}
	}
	sizes, err := artwork.ProcessCropped(ctx, source, crop)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if err := c.FS.MkdirAll(c.Dir, 0o755); err != nil {
		return "", fmt.Errorf("remoteimage: create %s: %w", c.Dir, err)
	}
	// Full is written last: it is what cached() looks for, so a half-written set is fetched again.
	for _, size := range []artwork.Size{artwork.Thumb, artwork.Small, artwork.Full} {
		image := sizes[size]
		if err := fsx.WriteAtomic(c.FS, c.path(key, size), func(w io.Writer) error {
			_, err := w.Write(image.Bytes)
			return err
		}); err != nil {
			return "", fmt.Errorf("remoteimage: write: %w", err)
		}
	}
	return key, nil
}

// usedRenewal is how stale a picture's date must be before a use renews it, so a busy wall costs one write a day.
const usedRenewal = 24 * time.Hour

// renew dates a cached picture's use as now; best effort, and only for the cache, which is what Shrink reads.
func (c *Cache) renew(key string) {
	if c.Clock == nil {
		return
	}
	info, err := c.FS.Stat(c.storedPath(key, artwork.Full))
	now := c.Clock.Now()
	if err != nil || now.Sub(info.ModTime) < usedRenewal {
		return
	}
	for _, size := range []artwork.Size{artwork.Thumb, artwork.Small, artwork.Full} {
		_ = c.FS.Chtimes(c.storedPath(key, size), now)
	}
}

// Recrop makes the picture at the address be made again with the crop now chosen: its sizes are dropped, and fetched
// again at once when they were kept for the library (the cache refetches on its next view).
func (c *Cache) Recrop(ctx context.Context, address string) error {
	key := Key(address)
	release := c.locks.Lock(key)
	wasStored := c.stored(key)
	for _, dir := range []string{c.Dir, c.CoverDir} {
		if dir == "" {
			continue
		}
		for _, size := range []artwork.Size{artwork.Full, artwork.Small, artwork.Thumb} {
			for range 4 { // one file per format the picture may have been kept in
				found, ok := artwork.FindFile(c.FS, dir, stemOf(key, size))
				if !ok {
					break
				}
				if err := c.FS.Remove(found); err != nil {
					release()
					return fmt.Errorf("remoteimage: drop %s: %w", found, err)
				}
			}
		}
	}
	release()
	if wasStored {
		_, err := c.Adopt(ctx, address)
		return err
	}
	return nil
}

// Promote makes the picture a library item's: it moves from the cache to CoverDir without asking the provider, and is
// fetched straight into CoverDir only when the cache never had it.
func (c *Cache) Promote(ctx context.Context, address string) (string, error) {
	return c.promote(ctx, address, false)
}

func (c *Cache) promote(ctx context.Context, address string, trusted bool) (string, error) {
	key, err := c.ensure(ctx, address, trusted)
	if err != nil || c.CoverDir == "" {
		return key, err
	}
	release := c.locks.Lock(key)
	defer release()
	if c.stored(key) || !c.cached(key) {
		return key, nil
	}
	if err := PromoteFiles(c.FS, c.Dir, c.CoverDir, key); err != nil {
		return "", fmt.Errorf("remoteimage: promote %s: %w", key, err)
	}
	return key, nil
}

// Stored says whether the picture at the address is already kept for the library.
func (c *Cache) Stored(address string) bool {
	if c.CoverDir == "" {
		return c.Cached(address)
	}
	return c.stored(Key(address))
}

func (c *Cache) stored(key string) bool {
	if c.CoverDir == "" {
		return false
	}
	_, found := artwork.FindFile(c.FS, c.CoverDir, stemOf(key, artwork.Full))
	return found
}

// MoveLibraryCovers moves the covers of albums and people (work-N and person-N keys) from the cache directory to
// the library's, for an installation that kept them in the cache; it answers how many files moved.
func MoveLibraryCovers(fsys fsx.FS, from, to string) (int, error) {
	entries, err := fsys.ReadDir(from)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	moved := 0
	for _, entry := range entries {
		name := entry.Name
		if !strings.HasPrefix(name, "work-") && !strings.HasPrefix(name, "person-") {
			continue
		}
		destination, err := artwork.ShardedFor(fsys, to, name)
		if err != nil {
			return moved, err
		}
		if err := fsys.Rename(filepath.Join(from, name), destination); err != nil {
			return moved, err
		}
		moved++
	}
	return moved, nil
}

// stemOf is a picture's file name at a size, without its extension: the format it is stored in varies.
func stemOf(key string, size artwork.Size) string {
	name := map[artwork.Size]string{artwork.Thumb: "thumb", artwork.Small: "small", artwork.Full: "full"}[size]
	return key + "-" + name
}

// PromoteFiles moves a key's pictures, the full size last so a half-moved set reads as absent, from one directory to
// another; it copies when the two are different filesystems.
func PromoteFiles(fsys fsx.FS, from, to, key string) error {
	if err := fsys.MkdirAll(to, 0o755); err != nil {
		return err
	}
	for _, size := range []artwork.Size{artwork.Thumb, artwork.Small, artwork.Full} {
		source, _ := artwork.FindFile(fsys, from, stemOf(key, size))
		destination, err := artwork.ShardedFor(fsys, to, stemOf(key, size)+filepath.Ext(source))
		if err != nil {
			return err
		}
		if err := fsys.Rename(source, destination); err == nil {
			continue
		}
		file, err := fsys.Open(source)
		if err != nil {
			return err
		}
		err = fsx.WriteAtomic(fsys, destination, func(w io.Writer) error { _, err := io.Copy(w, file); return err })
		_ = file.Close()
		if err != nil {
			return err
		}
		if err := fsys.Remove(source); err != nil {
			return err
		}
	}
	return nil
}

// Kept is the full rendition of a picture already stored, for a paired instance; nothing is fetched for it, and a
// cropped one is not handed on as if it were the provider's.
func (c *Cache) Kept(ctx context.Context, address string) ([]byte, bool) {
	if !publicAddress(address) {
		return nil, false
	}
	if c.Crops != nil {
		if _, cropped := c.Crops.CropOf(ctx, address); cropped {
			return nil, false
		}
	}
	stored := c.storedPath(Key(address), artwork.Full)
	if stored == "" && c.CoverDir != "" {
		stored, _ = artwork.FindFile(c.FS, c.CoverDir, stemOf(Key(address), artwork.Full))
	}
	if stored == "" {
		return nil, false
	}
	file, err := c.FS.Open(stored)
	if err != nil {
		return nil, false
	}
	defer func() { _ = file.Close() }()
	data, err := httpx.ReadLimited(file, maxBytes)
	return data, err == nil
}

// Original answers the picture at the address as the provider serves it, for a file a media server reads; nothing is
// cached, and only the providers' image hosts are asked.
func (c *Cache) Original(ctx context.Context, address string) ([]byte, error) {
	if !c.allowed(ctx, address) {
		return nil, ErrNotAllowed
	}
	return c.fetch(ctx, address)
}

// path is where a picture of the cache is written, in the format in force.
func (c *Cache) path(key string, size artwork.Size) string {
	return filepath.Join(c.Dir, stemOf(key, size)+artwork.Ext())
}

// storedPath is where a picture of the cache is, in whatever format it was written in.
func (c *Cache) storedPath(key string, size artwork.Size) string {
	found, _ := artwork.FindFile(c.FS, c.Dir, stemOf(key, size))
	return found
}

// Cached says whether the picture at the address is already stored at every size.
func (c *Cache) Cached(address string) bool { return c.cached(Key(address)) }

func (c *Cache) cached(key string) bool {
	_, found := artwork.FindFile(c.FS, c.Dir, stemOf(key, artwork.Full))
	return found
}

// tmdbOriginal is the path TMDB serves a picture in its full size under; its 500-pixel rendition is all a wall needs.
const tmdbOriginal = "/t/p/original/"

func (c *Cache) download(ctx context.Context, address string) ([]byte, error) {
	if c.Peers != nil && publicAddress(address) && (c.Local == nil || !c.Local.Owns(ctx, address)) {
		if source, found := c.Peers.Picture(ctx, address); found {
			return source, nil
		}
	}
	if strings.HasPrefix(address, "https://image.tmdb.org"+tmdbOriginal) {
		smaller := strings.Replace(address, tmdbOriginal, "/t/p/w500/", 1)
		if source, err := c.fetch(ctx, smaller); err == nil {
			return source, nil
		}
	}
	return c.fetch(ctx, address)
}

func (c *Cache) fetch(ctx context.Context, address string) ([]byte, error) {
	if c.Local != nil && c.Local.Owns(ctx, address) {
		source, err := c.Local.Fetch(ctx, address, maxBytes)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		return source, nil
	}
	response, err := c.HTTP.Get(ctx, address)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: status %d", ErrUnavailable, response.StatusCode)
	}
	source, err := httpx.ReadLimited(response.Body, maxBytes)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return source, nil
}
