package apiserver

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// BazarrLanguage is one wanted language of a Bazarr profile.
type BazarrLanguage struct {
	Language        string `json:"language"`
	Forced          bool   `json:"forced"`
	HearingImpaired bool   `json:"hearing_impaired"`
}

// BazarrProfile is one of an existing Bazarr's language profiles.
type BazarrProfile struct {
	ID        int64
	Name      string
	Languages []BazarrLanguage
	// FiltersIgnored is true when the profile has release-word filters, which Solarr has no rule for.
	FiltersIgnored bool
}

// BazarrProvider is a provider an existing Bazarr has switched on, with the api key it holds.
type BazarrProvider struct{ Key, APIKey string }

// BazarrSettings is what an existing Bazarr holds that Solarr can take over.
type BazarrSettings struct {
	Profiles  []BazarrProfile
	Providers []BazarrProvider
}

// BazarrReader reads an existing Bazarr over its REST API, GET only. Optional: without it the routes answer 503.
type BazarrReader interface {
	Read(ctx context.Context, baseURL, apiKey string) (BazarrSettings, error)
}

type bazarrProfileView struct {
	ID             int64            `json:"id"`
	Name           string           `json:"name"`
	Languages      []BazarrLanguage `json:"languages"`
	FiltersIgnored bool             `json:"filters_ignored"`
}

type bazarrProviderView struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	HasAPIKey bool   `json:"has_api_key"`
}

// bazarrRead validates the connection and reads the Bazarr, writing the problem itself when it cannot.
func (s *Server) bazarrRead(w http.ResponseWriter, r *http.Request, baseURL, apiKey string) (BazarrSettings, bool) {
	if !s.requireAdministrator(w, r) {
		return BazarrSettings{}, false
	}
	if s.bazarr == nil {
		writeProblem(w, s.logger, http.StatusServiceUnavailable, TypeUnavailable, "Unavailable", "reading a Bazarr is not available")
		return BazarrSettings{}, false
	}
	parsed, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || strings.TrimSpace(apiKey) == "" {
		writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "base_url must be an http or https address and api_key is required")
		return BazarrSettings{}, false
	}
	found, err := s.bazarr.Read(r.Context(), baseURL, apiKey)
	if err != nil {
		writeProblem(w, s.logger, http.StatusBadGateway, TypeUnavailable, "Bazarr did not answer", err.Error())
		return BazarrSettings{}, false
	}
	return found, true
}

// ReadBazarr shows what an existing Bazarr holds. Administrator only.
func (s *Server) ReadBazarr(w http.ResponseWriter, r *http.Request) {
	var body gen.BazarrConnection
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object") {
		return
	}
	found, ok := s.bazarrRead(w, r, body.BaseUrl, derefOr(body.ApiKey, ""))
	if !ok {
		return
	}
	out := struct {
		Profiles  []bazarrProfileView  `json:"profiles"`
		Providers []bazarrProviderView `json:"providers"`
	}{Profiles: []bazarrProfileView{}, Providers: []bazarrProviderView{}}
	for _, profile := range found.Profiles {
		view := bazarrProfileView{ID: profile.ID, Name: profile.Name, FiltersIgnored: profile.FiltersIgnored, Languages: append([]BazarrLanguage{}, profile.Languages...)}
		out.Profiles = append(out.Profiles, view)
	}
	for _, provider := range found.Providers {
		if known, label := subtitleProviderLabel(provider.Key); known {
			out.Providers = append(out.Providers, bazarrProviderView{Key: provider.Key, Label: label, HasAPIKey: provider.APIKey != ""})
		}
	}
	writeJSON(w, s.logger, http.StatusOK, out)
}

func subtitleProviderLabel(key string) (bool, string) {
	for _, provider := range settings.SubtitleProviders {
		if provider.Key == key {
			return true, provider.Label
		}
	}
	return false, ""
}

// profileOf turns a Bazarr profile into a library's: its languages in order, forced tracks wanted when any language asks for
// them, and hearing-impaired ones required when every language does and accepted when any does.
func profileOf(categoryID int64, minScore int, from BazarrProfile) settings.SubtitleProfile {
	profile := settings.SubtitleProfile{CategoryID: categoryID, Enabled: true, Forced: "ignore", HearingImpaired: "ignore", MinScore: minScore}
	hearing := 0
	for _, language := range from.Languages {
		code := strings.ToLower(language.Language)
		if len(code) > 2 {
			code = code[:2]
		}
		if !slices.Contains(profile.Languages, code) && len(profile.Languages) < 8 {
			profile.Languages = append(profile.Languages, code)
		}
		if language.Forced {
			profile.Forced = "also"
		}
		if language.HearingImpaired {
			hearing++
		}
	}
	switch {
	case hearing > 0 && hearing == len(from.Languages):
		profile.HearingImpaired = "only"
	case hearing > 0:
		profile.HearingImpaired = "any"
	}
	return profile
}

// ApplyBazarr takes the chosen Bazarr profiles into library profiles and switches on the chosen providers. Administrator only.
func (s *Server) ApplyBazarr(w http.ResponseWriter, r *http.Request) {
	var body gen.BazarrApply
	if !s.decodeBody(w, r, maxUserBody, &body, "expected a JSON object") {
		return
	}
	found, ok := s.bazarrRead(w, r, body.BaseUrl, derefOr(body.ApiKey, ""))
	if !ok {
		return
	}
	libraries, err := s.auth.Settings.SubtitleLibraries(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	for _, chosen := range body.Libraries {
		at := slices.IndexFunc(found.Profiles, func(profile BazarrProfile) bool { return profile.ID == chosen.ProfileId })
		held := slices.IndexFunc(libraries, func(library settings.SubtitleLibrary) bool { return library.CategoryID == chosen.CategoryId })
		if at < 0 || held < 0 || s.subtitles == nil || !s.subtitles.VideoLibrary(libraries[held].MediaType) {
			writeProblem(w, s.logger, http.StatusBadRequest, TypeBadRequest, "Bad request", "a chosen profile or library does not exist, or the library holds no video")
			return
		}
	}
	applied := gen.BazarrApplied{NeedsCredentials: []string{}}
	for _, chosen := range body.Libraries {
		from := found.Profiles[slices.IndexFunc(found.Profiles, func(profile BazarrProfile) bool { return profile.ID == chosen.ProfileId })]
		minScore := settings.DefaultSubtitleMinScore
		if held := slices.IndexFunc(libraries, func(library settings.SubtitleLibrary) bool { return library.CategoryID == chosen.CategoryId }); libraries[held].MinScore > 0 {
			minScore = libraries[held].MinScore
		}
		if s.writeSubtitleProblem(w, s.auth.Settings.SetSubtitleProfile(r.Context(), profileOf(chosen.CategoryId, minScore, from))) {
			return
		}
		applied.Libraries++
	}
	states, err := s.auth.Settings.SubtitleProviderStates(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	for _, key := range body.Providers {
		at := slices.IndexFunc(found.Providers, func(provider BazarrProvider) bool { return provider.Key == key })
		if at < 0 {
			continue
		}
		var credentials *secrets.Secret
		if account := subtitleAccountOf(key); account == "api key" && found.Providers[at].APIKey != "" {
			sealed := secrets.Secret(found.Providers[at].APIKey)
			credentials = &sealed
		}
		if s.writeSubtitleProblem(w, s.auth.Settings.SetSubtitleProvider(r.Context(), key, true, credentials)) {
			return
		}
		applied.Providers++
		stored := credentials != nil || slices.ContainsFunc(states, func(state settings.SubtitleProviderState) bool { return state.Provider == key && state.HasCredentials })
		if subtitleAccountOf(key) != "" && !stored {
			applied.NeedsCredentials = append(applied.NeedsCredentials, key)
		}
	}
	writeJSON(w, s.logger, http.StatusOK, applied)
}

func subtitleAccountOf(key string) string {
	for _, provider := range settings.SubtitleProviders {
		if provider.Key == key {
			return provider.Account
		}
	}
	return ""
}
