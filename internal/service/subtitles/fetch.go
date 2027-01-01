package subtitles

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/identify/subtitlefile"
	"github.com/makearr/Solarr/internal/identify/subtitlesync"
	"github.com/makearr/Solarr/internal/metadata/subtitleprovider"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// Providers answers the providers switched on, in the order they are asked.
type Providers interface {
	Enabled(ctx context.Context) ([]subtitleprovider.Provider, error)
}

// Tracks keeps a file's subtitle tracks and the subtitles refused for it.
type Tracks interface {
	ReplaceTracks(ctx context.Context, mediaObjectID int64, tracks []library.SubtitleTrack) error
	Blocked(ctx context.Context, mediaObjectID int64) (map[string]bool, error)
	Block(ctx context.Context, mediaObjectID int64, provider, subtitleID string, at int64) error
}

// Reporter hears of a subtitle written beside a video.
type Reporter interface {
	Downloaded(ctx context.Context, file library.VideoFile, track library.SubtitleTrack, candidate Candidate)
}

// searchTTL is how long a provider's answer is kept: the same video asked about in several languages, or again by the
// next sweep, costs the provider's daily quota once.
const searchTTL = 6 * time.Hour

// Fetcher finds, scores and writes the subtitles a file lacks.
type Fetcher struct {
	Providers Providers
	Tracks    Tracks
	FS        fsx.FS
	Clock     clock.Clock
	// AbsolutePath is where a library file lives on disk.
	AbsolutePath func(rootFolderID int64, relPath string) (string, bool)
	// ReadOnly, when set, says a root nothing may be written to.
	ReadOnly func(rootFolderID int64) bool
	// Sync, when set, moves a downloaded subtitle to meet the video's speech and records the shift.
	Sync Syncer
	// Reporter, when set, hears of every subtitle written.
	Reporter Reporter
	// Recycle moves a sidecar Solarr is replacing into the recycle bin; nil means nothing can be replaced.
	Recycle func(ctx context.Context, file library.VideoFile, sidecarPath string) error

	mu    sync.Mutex
	cache map[string]cachedSearch
}

type cachedSearch struct {
	at    time.Time
	found []subtitleprovider.Candidate
}

// Candidate is a provider's subtitle with how it scored.
type Candidate struct {
	subtitleprovider.Candidate
	Decision Decision
	// Manual marks a subtitle a person picked: it replaces a Solarr-downloaded one whatever the scores, and is never upgraded by the job.
	Manual bool
	// Better marks a subtitle of the kind the profile asks for that replaces one of the other kind, whatever the scores.
	Better bool
}

// maxScore is what a person's own pick is recorded with, so the upgrade pass leaves it alone.
const maxScore = 100

// search asks one provider, answering from the cache while the earlier answer is fresh.
func (f *Fetcher) search(ctx context.Context, provider subtitleprovider.Provider, query subtitleprovider.Query) ([]subtitleprovider.Candidate, error) {
	key := fmt.Sprintf("%s|%+v", provider.Key(), query)
	now := f.Clock.Now()
	f.mu.Lock()
	cached, fresh := f.cache[key]
	f.mu.Unlock()
	if fresh && now.Sub(cached.at) < searchTTL {
		return cached.found, nil
	}
	found, err := provider.Search(ctx, query)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	if f.cache == nil {
		f.cache = map[string]cachedSearch{}
	}
	for old, entry := range f.cache {
		if now.Sub(entry.at) >= searchTTL {
			delete(f.cache, old)
		}
	}
	f.cache[key] = cachedSearch{at: now, found: found}
	f.mu.Unlock()
	return found, nil
}

// targetOf reads what the file's own name says besides the work's title and year.
func targetOf(file library.VideoFile, want subtitleWant, policy subtitlefile.Policy, now time.Time) Target {
	target := Target{FileName: path.Base(file.RelPath), Title: file.Title, Year: file.Year, Language: want.Language, Forced: want.Forced, Policy: policy}
	if info, ok := parsetv.Parse(stem(file.RelPath), now); ok && info.SeasonNumber > 0 && len(info.EpisodeNumbers) > 0 {
		target.Season, target.Episode = info.SeasonNumber, info.EpisodeNumbers[0]
		if info.SeriesTitle != "" {
			target.Title = info.SeriesTitle
		}
	}
	return target
}

type subtitleWant struct {
	Language string
	Forced   bool
}

// Search lists every provider's subtitles for one wanted subtitle of a file, best first; those refused are listed too, last.
// A provider that fails is skipped and named in failed.
func (f *Fetcher) Search(ctx context.Context, file library.VideoFile, language string, forced bool, policy subtitlefile.Policy) (candidates []Candidate, failed []string, err error) {
	providers, err := f.Providers.Enabled(ctx)
	if err != nil {
		return nil, nil, err
	}
	blocked, err := f.Tracks.Blocked(ctx, file.MediaObjectID)
	if err != nil {
		return nil, nil, err
	}
	target := targetOf(file, subtitleWant{language, forced}, policy, f.Clock.Now())
	query := subtitleprovider.Query{Title: target.Title, Year: target.Year, Season: target.Season, Episode: target.Episode, IMDb: file.IMDb, TMDb: file.TMDb, Languages: []string{language}}
	if absolute, ok := f.AbsolutePath(file.RootFolderID, file.RelPath); ok {
		if info, statErr := f.FS.Stat(absolute); statErr == nil {
			query.Size = info.Size
			if hash, hashErr := library.OSHash(f.FS, absolute, info.Size); hashErr == nil {
				query.Hash = hash
			}
		}
	}
	for _, provider := range providers {
		found, searchErr := f.search(ctx, provider, query)
		if searchErr != nil {
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			failed = append(failed, provider.Key())
			continue
		}
		for _, one := range found {
			decision := Score(target, one)
			if decision.Rejected == "" && blocked[one.Provider+"/"+one.ID] {
				decision.Rejected = RejectBlocked
			}
			candidates = append(candidates, Candidate{Candidate: one, Decision: decision})
		}
	}
	slices.SortStableFunc(candidates, func(a, b Candidate) int {
		switch {
		case (a.Decision.Rejected == "") != (b.Decision.Rejected == ""):
			if a.Decision.Rejected == "" {
				return -1
			}
			return 1
		case a.Decision.Rejected == "" && policy.Preferred(a.HearingImpaired) != policy.Preferred(b.HearingImpaired):
			if policy.Preferred(a.HearingImpaired) {
				return -1
			}
			return 1
		case a.Decision.Score != b.Decision.Score:
			return b.Decision.Score - a.Decision.Score
		case a.HashMatch != b.HashMatch:
			if a.HashMatch {
				return -1
			}
			return 1
		}
		return b.Downloads - a.Downloads
	})
	return candidates, failed, nil
}

// Best is the first candidate that may be used and reaches minScore.
func Best(candidates []Candidate, minScore int) (Candidate, bool) {
	for _, one := range candidates {
		if one.Decision.Rejected == "" && one.Decision.Score >= minScore {
			return one, true
		}
	}
	return Candidate{}, false
}

// ErrDownload means the provider could not deliver the chosen subtitle.
var ErrDownload = errors.New("subtitles: the download failed")

// ErrExists means the sidecar's name is taken by a file that may not be replaced: a person's own, or one at least as good.
var ErrExists = errors.New("subtitles: a subtitle file of that name exists")

// ErrReadOnly means the video lies on a root nothing may be written to (Invariant 69).
var ErrReadOnly = errors.New("subtitles: the video's root folder is read-only")

// SidecarName is the subtitle's file name beside a video: "<video name>.<language>[.forced][.hi].<extension>".
func SidecarName(videoRelPath, language string, forced, hearingImpaired bool, extension string) string {
	name := stem(videoRelPath) + "." + language
	if forced {
		name += ".forced"
	}
	if hearingImpaired {
		name += ".hi"
	}
	return name + "." + strings.TrimPrefix(strings.ToLower(extension), ".")
}

// Fetch downloads a candidate and writes it beside the video, then records it as the file's track. The companion
// mover carries a ".<language>.srt" next to a video along whenever the video moves or is recycled.
func (f *Fetcher) Fetch(ctx context.Context, file library.VideoFile, candidate Candidate, tracks []library.SubtitleTrack) (library.SubtitleTrack, error) {
	return f.place(ctx, file, candidate, tracks, nil)
}

// Upgrade writes a better candidate in place of old, a sidecar Solarr downloaded: old goes to the recycle bin only once
// the new subtitle is fully written beside it.
func (f *Fetcher) Upgrade(ctx context.Context, file library.VideoFile, candidate Candidate, tracks []library.SubtitleTrack, old library.SubtitleTrack) (library.SubtitleTrack, error) {
	if old.Provider == "" || !old.Sidecar || (candidate.Decision.Score <= old.Score && !candidate.Better) {
		return library.SubtitleTrack{}, fmt.Errorf("%w: %s", ErrExists, old.FileName)
	}
	return f.place(ctx, file, candidate, tracks, &old)
}

func (f *Fetcher) place(ctx context.Context, file library.VideoFile, candidate Candidate, tracks []library.SubtitleTrack, replacing *library.SubtitleTrack) (library.SubtitleTrack, error) {
	absolute, ok := f.AbsolutePath(file.RootFolderID, file.RelPath)
	if !ok {
		return library.SubtitleTrack{}, errors.New("subtitles: the video's folder is not available")
	}
	if f.ReadOnly != nil && f.ReadOnly(file.RootFolderID) {
		return library.SubtitleTrack{}, ErrReadOnly
	}
	downloaded, err := f.downloadFrom(ctx, candidate)
	if err != nil {
		return library.SubtitleTrack{}, fmt.Errorf("%w: %w", ErrDownload, err)
	}
	extension := path.Ext(downloaded.Name)
	if extension == "" {
		extension = ".srt"
	}
	var offset *int64
	if f.Sync != nil {
		if result, measured := f.Sync.Measure(ctx, absolute, downloaded.Data); measured {
			shift := int64(0)
			if !result.Aligned && result.Confidence >= syncMinConfidence {
				shift = result.OffsetMs
				downloaded.Data = subtitlesync.Shift(downloaded.Data, shift)
			}
			offset = &shift
		}
	}
	name := SidecarName(file.RelPath, candidate.Language, candidate.Forced, candidate.HearingImpaired, extension)
	target := path.Join(path.Dir(absolute), name)
	if _, statErr := f.FS.Stat(target); statErr == nil {
		taken := slices.IndexFunc(tracks, func(track library.SubtitleTrack) bool { return track.Sidecar && track.FileName == name })
		switch {
		case replacing != nil && replacing.FileName == name:
		case taken < 0 || tracks[taken].Provider == "" || (!candidate.Manual && candidate.Decision.Score <= tracks[taken].Score):
			return library.SubtitleTrack{}, fmt.Errorf("%w: %s", ErrExists, name)
		default:
			replacing = &tracks[taken]
		}
	}
	partial := target + ".part"
	writer, err := f.FS.Create(partial)
	if err != nil {
		return library.SubtitleTrack{}, fmt.Errorf("subtitles: write %s: %w", name, err)
	}
	_, writeErr := writer.Write(downloaded.Data)
	closeErr := writer.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = f.FS.Remove(partial)
		return library.SubtitleTrack{}, fmt.Errorf("subtitles: write %s: %w", name, err)
	}
	kept := tracks
	if replacing != nil {
		old := *replacing
		oldPath := path.Join(path.Dir(absolute), old.FileName)
		if _, statErr := f.FS.Stat(oldPath); statErr == nil {
			if f.Recycle == nil {
				_ = f.FS.Remove(partial)
				return library.SubtitleTrack{}, fmt.Errorf("%w: %s", ErrExists, old.FileName)
			}
			if err := f.Recycle(ctx, file, oldPath); err != nil {
				_ = f.FS.Remove(partial)
				return library.SubtitleTrack{}, fmt.Errorf("subtitles: recycle %s: %w", old.FileName, err)
			}
		}
		kept = slices.DeleteFunc(slices.Clone(tracks), func(track library.SubtitleTrack) bool { return track.Sidecar && track.FileName == old.FileName })
	}
	if err := f.FS.Rename(partial, target); err != nil {
		_ = f.FS.Remove(partial)
		return library.SubtitleTrack{}, fmt.Errorf("subtitles: place %s: %w", name, err)
	}
	track := library.SubtitleTrack{
		Sidecar: true, FileName: name, Language: candidate.Language, Forced: candidate.Forced,
		HearingImpaired: candidate.HearingImpaired, Format: strings.TrimPrefix(strings.ToLower(extension), "."), SyncOffsetMs: offset,
		Provider: candidate.Provider, Score: candidate.Decision.Score,
	}
	if candidate.Manual {
		track.Score = maxScore
	}
	if err := f.Tracks.ReplaceTracks(ctx, file.MediaObjectID, append(slices.Clone(kept), track)); err != nil {
		return track, fmt.Errorf("subtitles: record %s: %w", name, err)
	}
	if f.Reporter != nil {
		f.Reporter.Downloaded(ctx, file, track, candidate)
	}
	return track, nil
}

func (f *Fetcher) downloadFrom(ctx context.Context, candidate Candidate) (subtitleprovider.Subtitle, error) {
	providers, err := f.Providers.Enabled(ctx)
	if err != nil {
		return subtitleprovider.Subtitle{}, err
	}
	for _, provider := range providers {
		if provider.Key() == candidate.Provider {
			return provider.Download(ctx, candidate.Candidate)
		}
	}
	return subtitleprovider.Subtitle{}, fmt.Errorf("subtitles: provider %s is not switched on", candidate.Provider)
}

// Reject keeps a subtitle from being offered or chosen for the file again.
func (f *Fetcher) Reject(ctx context.Context, mediaObjectID int64, provider, subtitleID string) error {
	return f.Tracks.Block(ctx, mediaObjectID, provider, subtitleID, f.Clock.Now().Unix())
}
