// Package bazarr reads an existing Bazarr's language profiles and provider switches over its REST API, GET only, so they
// can be carried into Solarr's subtitle settings. Bazarr's database is never opened.
package bazarr

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/makearr/Solarr/internal/platform/httpx"
)

const maxResponseBytes = 8 << 20

// Doer is the one method of httpx.Client this package needs.
type Doer interface {
	Do(ctx context.Context, request *http.Request) (*http.Response, error)
}

// Language is one wanted language of a profile.
type Language struct {
	Code            string
	Forced          bool
	HearingImpaired bool
}

// Profile is one of Bazarr's language profiles.
type Profile struct {
	ID        int64
	Name      string
	Languages []Language
	// MustContain and MustNotContain are the release words Bazarr filters by; Solarr has no such rule, so they are only reported.
	MustContain, MustNotContain []string
}

// Provider is a subtitle provider Bazarr has switched on, with the api key it holds when it holds one.
type Provider struct {
	Key    string
	APIKey string
}

// Settings is what a Bazarr holds that Solarr can use.
type Settings struct {
	Profiles  []Profile
	Providers []Provider
}

// Read asks the Bazarr at baseURL for its profiles and enabled providers.
func Read(ctx context.Context, doer Doer, baseURL, apiKey string) (Settings, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	var profiles []struct {
		ProfileID      int64    `json:"profileId"`
		Name           string   `json:"name"`
		MustContain    []string `json:"mustContain"`
		MustNotContain []string `json:"mustNotContain"`
		Items          []struct {
			Language string `json:"language"`
			HI       string `json:"hi"`
			Forced   string `json:"forced"`
		} `json:"items"`
	}
	if err := get(ctx, doer, baseURL+"/api/system/languages/profiles", apiKey, &profiles); err != nil {
		return Settings{}, err
	}
	var system map[string]json.RawMessage
	if err := get(ctx, doer, baseURL+"/api/system/settings", apiKey, &system); err != nil {
		return Settings{}, err
	}
	var out Settings
	for _, profile := range profiles {
		read := Profile{ID: profile.ProfileID, Name: profile.Name, MustContain: profile.MustContain, MustNotContain: profile.MustNotContain}
		for _, item := range profile.Items {
			read.Languages = append(read.Languages, Language{Code: strings.ToLower(item.Language), Forced: truthy(item.Forced), HearingImpaired: truthy(item.HI)})
		}
		out.Profiles = append(out.Profiles, read)
	}
	var general struct {
		Enabled []string `json:"enabled_providers"`
	}
	_ = json.Unmarshal(system["general"], &general)
	for _, name := range general.Enabled {
		var block struct {
			APIKey string `json:"api_key"`
		}
		_ = json.Unmarshal(system[name], &block)
		out.Providers = append(out.Providers, Provider{Key: solarrKey(name), APIKey: block.APIKey})
	}
	return out, nil
}

// solarrKey maps Bazarr's provider names onto Solarr's; Bazarr calls OpenSubtitles.com "opensubtitlescom".
func solarrKey(name string) string {
	if name == "opensubtitlescom" {
		return "opensubtitles"
	}
	return name
}

func truthy(text string) bool { return strings.EqualFold(strings.TrimSpace(text), "true") }

func get(ctx context.Context, doer Doer, address, apiKey string, into any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return fmt.Errorf("bazarr: %w", err)
	}
	request.Header.Set("X-API-KEY", apiKey)
	request.Header.Set("Accept", "application/json")
	response, err := doer.Do(ctx, request)
	if err != nil {
		return fmt.Errorf("bazarr: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := httpx.ReadLimited(response.Body, maxResponseBytes)
	if err != nil {
		return fmt.Errorf("bazarr: %w", err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return fmt.Errorf("bazarr: %s did not answer JSON (is this a Bazarr address?): %w", address, err)
	}
	return nil
}
