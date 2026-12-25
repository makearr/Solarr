package app

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sync"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/statistics"
	"github.com/makearr/Solarr/internal/metadata/subtitleprovider"
	"github.com/makearr/Solarr/internal/nodes/delegate"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/httpx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/service/subtitles"
)

// subtitleProviders builds the subtitle providers a person switched on, from their stored accounts. A provider is kept
// while its account is unchanged, so OpenSubtitles logs in once rather than for every search.
type subtitleProviders struct {
	p     *process
	mu    sync.Mutex
	built map[string]builtSubtitleProvider
}

type builtSubtitleProvider struct {
	credentials string
	provider    subtitleprovider.Provider
}

var _ subtitles.Providers = (*subtitleProviders)(nil)

// Enabled implements subtitles.Providers; a provider whose account is missing or unreadable is left out.
func (s *subtitleProviders) Enabled(ctx context.Context) ([]subtitleprovider.Provider, error) {
	states, err := s.p.cache.SubtitleProviderStates(ctx)
	if err != nil {
		return nil, err
	}
	var out []subtitleprovider.Provider
	for _, state := range states {
		if !state.Enabled {
			continue
		}
		credentials, err := s.p.cache.SubtitleCredentials(ctx, state.Provider)
		if err != nil {
			s.p.logger.Warn("subtitle provider account unreadable", "provider", state.Provider, "error", err)
			continue
		}
		provider, err := s.provider(state.Provider, string(credentials))
		if err != nil {
			continue
		}
		out = append(out, provider)
	}
	return out, nil
}

func (s *subtitleProviders) provider(key, credentials string) (subtitleprovider.Provider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if kept, ok := s.built[key]; ok && kept.credentials == credentials {
		return kept.provider, nil
	}
	client := s.p.providerClient(key, nil, httpx.ClientConfig{})
	agent := httpx.UserAgent(s.p.build.Version)
	var built subtitleprovider.Provider
	var err error
	switch key {
	case settings.SubtitleOpenSubtitles:
		built, err = subtitleprovider.NewOpenSubtitles(client, credentials, agent, clock.NewSystem().Now)
	case settings.SubtitleSubdl:
		built, err = subtitleprovider.NewSubdl(client, credentials, agent)
	case settings.SubtitleSubsource:
		built, err = subtitleprovider.NewSubsource(client, credentials, agent)
	default:
		err = fmt.Errorf("subtitles: no client for provider %q yet", key)
	}
	if err != nil {
		return nil, err
	}
	if s.built == nil {
		s.built = map[string]builtSubtitleProvider{}
	}
	s.built[key] = builtSubtitleProvider{credentials: credentials, provider: built}
	return built, nil
}

// subtitleFetcher is the one fetcher the routes and the jobs share, so its search cache is shared too.
func (p *process) subtitleFetcher() *subtitles.Fetcher {
	if p.subtitles == nil {
		p.subtitles = &subtitles.Fetcher{
			Providers: &subtitleProviders{p: p}, Tracks: library.NewSubtitles(p.library), FS: p.fsys, Clock: clock.NewSystem(), Reporter: subtitleReporter{p: p}, Recycle: p.recycleSubtitle, Sync: delegate.Syncer{Seam: p.seam(), Local: subtitles.AudioSyncer{Runner: mediatool.ExecRunner{IONice: mediatool.IONice{Class: 3}}}},
			ReadOnly: func(rootFolderID int64) bool {
				root, found := p.cache.Snapshot().RootFolder(rootFolderID)
				return found && root.ReadOnly
			},
			AbsolutePath: func(rootFolderID int64, relPath string) (string, bool) {
				for _, folder := range p.cache.Snapshot().RootFolders() {
					if folder.ID == rootFolderID {
						return path.Join(folder.Path, relPath), true
					}
				}
				return "", false
			},
		}
	}
	return p.subtitles
}

// recycleSubtitle moves a sidecar Solarr is replacing into its root's recycle bin, without telling media servers.
func (p *process) recycleSubtitle(ctx context.Context, file library.VideoFile, sidecarPath string) error {
	snapshot := p.cache.Snapshot()
	for _, root := range snapshot.RootFolders() {
		if root.ID != file.RootFolderID {
			continue
		}
		var categoryID int64
		if ids := snapshot.CategoriesForRootFolder(root.ID); len(ids) > 0 {
			categoryID = ids[0]
		}
		_, err := p.recycleRewritten(ctx, categoryID, root, sidecarPath)
		return err
	}
	return errors.New("subtitles: the video's root folder is not known")
}

// subtitleReporter puts every written subtitle in the history, under the first library of the video's root folder.
type subtitleReporter struct{ p *process }

// subtitleHistoryKind is the history row of a written subtitle; the download kinds carry "download.".
const subtitleHistoryKind = "file.subtitled"

func (r subtitleReporter) Downloaded(ctx context.Context, file library.VideoFile, track library.SubtitleTrack, candidate subtitles.Candidate) {
	var categoryID int64
	if ids := r.p.cache.Snapshot().CategoriesForRootFolder(file.RootFolderID); len(ids) > 0 {
		categoryID = ids[0]
	}
	detail := fmt.Sprintf("%s, score %d", candidate.Provider, candidate.Decision.Score)
	if track.SyncOffsetMs != nil && *track.SyncOffsetMs != 0 {
		detail += fmt.Sprintf(", moved %.1f s", float64(*track.SyncOffsetMs)/1000)
	}
	_, err := statistics.NewHistory(r.p.statistics).Append(ctx, statistics.HistoryEntry{
		At: clock.NewSystem().Now().Unix(), Kind: subtitleHistoryKind, CategoryID: categoryID, WorkID: file.WorkID,
		WorkTitle: file.Title, ReleaseTitle: track.FileName, Indexer: candidate.Provider, Detail: detail,
	})
	if err != nil {
		r.p.logger.Warn("subtitle history not recorded", "error", err)
	}
}
