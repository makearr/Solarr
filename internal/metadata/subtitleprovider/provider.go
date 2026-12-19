// Package subtitleprovider asks subtitle sites (OpenSubtitles.com, Subdl, Subsource) for the subtitles of one video and
// downloads the one chosen. Each answer is structured facts; scoring them is the caller's job.
package subtitleprovider

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"

	"github.com/makearr/Solarr/internal/identify/subtitlefile"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

const (
	maxResponseBytes = 4 << 20
	maxSubtitleBytes = 8 << 20
)

// ErrUnauthorized means the provider refused the account or key, or its download quota is spent.
var ErrUnauthorized = errors.New("subtitleprovider: not authorised")

// Doer is the one method of httpx.Client this package needs.
type Doer interface {
	Do(ctx context.Context, request *http.Request) (*http.Response, error)
}

// Query names the video asked about; every field but Languages is optional and a provider uses what it can search by.
type Query struct {
	// Hash is the OpenSubtitles file hash (16 hex digits) and Size the file's length in bytes.
	Hash  string
	Size  int64
	Title string
	Year  int
	// Season and Episode are set for an episode, both zero for a film.
	Season, Episode int
	IMDb, TMDb      int64
	// Languages are two-letter codes.
	Languages []string
}

// Episode says the query is for an episode of a series.
func (q Query) IsEpisode() bool { return q.Season > 0 || q.Episode > 0 }

// Candidate is one subtitle a provider offers, with the facts a score needs.
type Candidate struct {
	Provider string
	// ID is whatever the provider needs to download it again.
	ID       string
	Language string
	Forced   bool
	// HearingImpaired marks a track with sound descriptions.
	HearingImpaired bool
	// HashMatch is the provider saying the subtitle was made for this exact file.
	HashMatch bool
	// Release is the release name the subtitle was timed against.
	Release   string
	Downloads int
	// FeatureTitle, FeatureYear, Season and Episode are what the provider says the subtitle belongs to; zero when unsaid.
	FeatureTitle    string
	FeatureYear     int
	Season, Episode int
}

// Subtitle is a downloaded subtitle file.
type Subtitle struct {
	Name string
	Data []byte
}

// Provider is one subtitle site.
type Provider interface {
	Key() string
	Search(ctx context.Context, query Query) ([]Candidate, error)
	Download(ctx context.Context, candidate Candidate) (Subtitle, error)
}

// fetch sends a request and reads the answer up to limit bytes; a refusal for the account answers ErrUnauthorized.
func fetch(ctx context.Context, doer Doer, request *http.Request, limit int64) ([]byte, error) {
	response, err := doer.Do(ctx, request.WithContext(ctx))
	if err != nil {
		var refused *httpx.StatusError
		if errors.As(err, &refused) && (refused.Status == http.StatusUnauthorized || refused.Status == http.StatusForbidden || refused.Status == http.StatusNotAcceptable) {
			return nil, fmt.Errorf("%w: status %d", ErrUnauthorized, refused.Status)
		}
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	return httpx.ReadLimited(response.Body, limit)
}

// subtitleFromArchive picks the subtitle file of a zip, the first by name when it holds several; data that is not a zip is the subtitle itself.
func subtitleFromArchive(name string, data []byte) (Subtitle, error) {
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		if subtitlefile.IsSubtitle(name) {
			return Subtitle{Name: path.Base(name), Data: data}, nil
		}
		return Subtitle{}, fmt.Errorf("subtitleprovider: %s is neither a subtitle nor a zip", name)
	}
	var best *zip.File
	for _, file := range reader.File {
		if file.FileInfo().IsDir() || !subtitlefile.IsSubtitle(file.Name) {
			continue
		}
		if best == nil || strings.ToLower(file.Name) < strings.ToLower(best.Name) {
			best = file
		}
	}
	if best == nil {
		return Subtitle{}, errors.New("subtitleprovider: the archive holds no subtitle")
	}
	opened, err := best.Open()
	if err != nil {
		return Subtitle{}, fmt.Errorf("subtitleprovider: open %s: %w", best.Name, err)
	}
	defer func() { _ = opened.Close() }()
	content, err := io.ReadAll(io.LimitReader(opened, maxSubtitleBytes+1))
	if err != nil {
		return Subtitle{}, fmt.Errorf("subtitleprovider: read %s: %w", best.Name, err)
	}
	if len(content) > maxSubtitleBytes {
		return Subtitle{}, errors.New("subtitleprovider: the subtitle is too large")
	}
	return Subtitle{Name: path.Base(best.Name), Data: content}, nil
}

func isUnauthorized(err error) bool { return errors.Is(err, ErrUnauthorized) }
