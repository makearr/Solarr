package app

import (
	"context"
	"fmt"
	"path"
	"sync"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/metadata/subtitleprovider"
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
		built, err = subtitleprovider.NewOpenSubtitles(client, credentials, agent)
	case settings.SubtitlePodnapisi:
		built = subtitleprovider.NewPodnapisi(client, agent)
	case settings.SubtitleSubdl:
		built, err = subtitleprovider.NewSubdl(client, credentials, agent)
	case settings.SubtitleSubsource:
		built, err = subtitleprovider.NewSubsource(client, credentials, agent)
	case settings.SubtitleAddic7ed:
		built, err = subtitleprovider.NewAddic7ed(client, credentials, agent)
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
			Providers: &subtitleProviders{p: p}, Tracks: library.NewSubtitles(p.library), FS: p.fsys, Clock: clock.NewSystem(), Sync: subtitles.AudioSyncer{Runner: mediatool.ExecRunner{IONice: mediatool.IONice{Class: 3}}},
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
