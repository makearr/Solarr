package app

import (
	"context"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/metadata/bazarr"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// bazarrReader is apiserver.BazarrReader: an administrator-entered address, so its host is let through the guard like an *Arr's.
type bazarrReader struct{ p *process }

var _ apiserver.BazarrReader = bazarrReader{}

func (b bazarrReader) Read(ctx context.Context, baseURL, apiKey string) (apiserver.BazarrSettings, error) {
	client := b.p.providerClient(providerArrPrefix+"bazarr:"+arrHost(baseURL), connectionGuard(baseURL), httpx.ClientConfig{Timeout: 30 * time.Second})
	found, err := bazarr.Read(ctx, client, baseURL, apiKey)
	if err != nil {
		return apiserver.BazarrSettings{}, err
	}
	var out apiserver.BazarrSettings
	for _, profile := range found.Profiles {
		view := apiserver.BazarrProfile{ID: profile.ID, Name: profile.Name, FiltersIgnored: len(profile.MustContain)+len(profile.MustNotContain) > 0}
		for _, language := range profile.Languages {
			view.Languages = append(view.Languages, apiserver.BazarrLanguage{Language: language.Code, Forced: language.Forced, HearingImpaired: language.HearingImpaired})
		}
		out.Profiles = append(out.Profiles, view)
	}
	for _, provider := range found.Providers {
		out.Providers = append(out.Providers, apiserver.BazarrProvider{Key: provider.Key, APIKey: provider.APIKey})
	}
	return out, nil
}
