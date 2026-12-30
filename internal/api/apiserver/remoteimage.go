package apiserver

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/platform/artwork"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/remoteimage"
)

// RemoteImages caches the providers' pictures; remoteimage.Cache is the real one.
type RemoteImages interface {
	// Ensure fetches the picture at the address when it is not cached and answers the cache key it is stored under.
	Ensure(ctx context.Context, address string) (string, error)
	// Promote is Ensure for a library item's picture: it ends up in the library's own directory.
	Promote(ctx context.Context, address string) (string, error)
	// Original answers the picture as its provider serves it, unresized and not kept.
	Original(ctx context.Context, address string) ([]byte, error)
}

// No page waits for a provider: the wait only covers a picture already on disk and an address that is refused.
const (
	defaultPictureWait = 150 * time.Millisecond
	// pictureFailureHeld is how long an address that failed answers so without being asked again.
	pictureFailureHeld = 5 * time.Minute
	// providerPictureCaching: a provider's picture keeps its address, so a browser holds it for a month.
	providerPictureCaching = "private, max-age=2592000"
	pictureFetchLimit      = 2 * time.Minute
)

var errPictureOnItsWay = errors.New("apiserver: the picture is still being fetched")

// pictureFailure is why an address answered no picture, and when.
type pictureFailure struct {
	err error
	at  time.Time
}

// ensurePicture answers a picture that is at hand; another is fetched without the request and a later one finds it.
func (s *Server) ensurePicture(ctx context.Context, address string) (string, error) {
	if failure, held := s.failedPictures.Load(address); held {
		if known := failure.(pictureFailure); s.wall.Now().Sub(known.at) < pictureFailureHeld {
			return "", known.err
		}
		s.failedPictures.Delete(address)
	}
	type answer struct {
		key string
		err error
	}
	done := make(chan answer, 1)
	fetch, stop := context.WithTimeout(context.WithoutCancel(ctx), pictureFetchLimit)
	go func() {
		defer stop()
		key, err := s.remoteImages.Ensure(fetch, address)
		if err != nil {
			s.failedPictures.Store(address, pictureFailure{err: err, at: s.wall.Now()})
		}
		done <- answer{key, err}
	}()
	wait, cancel := context.WithTimeout(ctx, s.pictureWait)
	defer cancel()
	select {
	case got := <-done:
		return got.key, got.err
	case <-wait.Done():
		return "", errPictureOnItsWay
	}
}

// serveOriginal streams the provider's own picture of an address, for a viewer at full size; the error says why there is none.
func (s *Server) serveOriginal(w http.ResponseWriter, r *http.Request, address string) error {
	if address == "" || s.remoteImages == nil {
		return remoteimage.ErrNotAllowed
	}
	source, err := s.remoteImages.Original(r.Context(), address)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", http.DetectContentType(source))
	w.Header().Set("Cache-Control", imageCacheControl(r, providerPictureCaching))
	_, _ = w.Write(source)
	return nil
}

// openImage opens a picture of a key, from the library's directory first and the cache second, in whatever format it
// is stored in; contentType is that format's.
func (s *Server) openImage(key, size string) (file fsx.File, contentType string, err error) {
	stem := key + "-" + size
	if s.mediaCoverDir != "" {
		if stored, found := artwork.FindFile(s.fsys, s.mediaCoverDir, stem); found {
			if file, err := s.fsys.Open(stored); err == nil {
				return file, artwork.ContentTypeOfPath(stored), nil
			}
		}
	}
	cached, _ := artwork.FindFile(s.fsys, s.imagesDir, stem)
	file, err = s.fsys.Open(cached)
	return file, artwork.ContentTypeOfPath(cached), err
}

// openLibraryImage is openImage for a library item: a picture found only in the cache is moved to the library's
// directory first, so the cache budget cannot evict it.
func (s *Server) openLibraryImage(key, size string) (fsx.File, string, error) {
	if s.mediaCoverDir != "" {
		if _, found := artwork.FindFile(s.fsys, s.mediaCoverDir, key+"-full"); !found {
			_ = remoteimage.PromoteFiles(s.fsys, s.imagesDir, s.mediaCoverDir, key)
		}
	}
	return s.openImage(key, size)
}

func (s *Server) routeGetRemoteImage(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	params := gen.GetRemoteImageParams{Url: query.Get("url")}
	if raw := query.Get("size"); raw != "" {
		if !validArtworkSizes[raw] {
			s.badRequest(w, "size must be one of thumb, small, full, original")
			return
		}
		size := gen.GetRemoteImageParamsSize(raw)
		params.Size = &size
	}
	s.GetRemoteImage(w, r, params)
}

// GetRemoteImage serves a provider's picture from the local cache, fetching it once. Any signed-in user may ask, but
// only the providers' own image hosts are ever fetched.
func (s *Server) GetRemoteImage(w http.ResponseWriter, r *http.Request, params gen.GetRemoteImageParams) {
	if _, err := authz.FromContext(r.Context()); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if s.remoteImages == nil {
		s.unavailable(w, "images are not available")
		return
	}
	if params.Size != nil && *params.Size == gen.GetRemoteImageParamsSizeOriginal {
		switch err := s.serveOriginal(w, r, params.Url); {
		case errors.Is(err, remoteimage.ErrNotAllowed):
			s.badRequest(w, "that is not an image address Solarr serves")
		case err != nil:
			s.notFound(w, "the picture is not available")
		}
		return
	}
	key, err := s.ensurePicture(r.Context(), params.Url)
	switch {
	case errors.Is(err, errPictureOnItsWay):
		w.Header().Set("Retry-After", "5")
		w.Header().Set("Cache-Control", "no-store")
		s.unavailable(w, "the picture is still being fetched")
		return
	case errors.Is(err, remoteimage.ErrNotAllowed):
		s.badRequest(w, "that is not an image address Solarr serves")
		return
	case err != nil:
		s.notFound(w, "the picture is not available")
		return
	}
	var size *string
	if params.Size != nil {
		raw := string(*params.Size)
		size = &raw
	}
	file, contentType, err := s.openImage(key, artworkSizeSuffix(size))
	if err != nil {
		s.notFound(w, "the picture is not available")
		return
	}
	defer func() { _ = file.Close() }()
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", imageCacheControl(r, providerPictureCaching))
	http.ServeContent(w, r, "", time.Time{}, file)
}
