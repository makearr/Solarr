package apiserver

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

func (s *Server) metadataSourcesView(category settings.Category) gen.LibraryMetadataSources {
	snapshot := s.auth.Settings.Snapshot()
	current, _ := snapshot.Category(category.ID)
	defaults := snapshot.TypeMetadataSources(category.MediaType, category.Kind)
	view := gen.LibraryMetadataSources{
		Sources: snapshot.MetadataSourcesFor(current), Custom: new(len(current.MetadataSources) > 0 && !slices.Equal(current.MetadataSources, defaults)),
		Default: defaults, IncludeBootlegOnly: new(current.IncludeBootlegOnly), MusicVideos: new(current.MusicVideos),
		PreferAdvisory: new(gen.LibraryMetadataSourcesPreferAdvisory(cmp.Or(string(current.PreferAdvisory), "none"))),
		Available:      []gen.MetadataProviderInfo{},
	}
	for _, provider := range settings.MetadataProvidersFor(category.MediaType) {
		if (provider.Provisional && !snapshot.LocalSourceOffered(category.ID, provider.Key)) || !provider.ServesKind(category.Kind) || s.hidden("metadata", provider.Key) || s.narrowedOut(provider.Key, category.MediaType) {
			continue
		}
		view.Available = append(view.Available, s.providerInfo(snapshot, provider))
	}
	return view
}

// The states a metadata provider can be in, for Settings -> Metadata.
const (
	ProviderAnswering   = "answering"
	ProviderFailing     = "failing"
	ProviderKeyRejected = "key_rejected"
	ProviderPaused      = "paused"
)

// MetadataProviderStatus is how a provider stands; Until is when it is asked again, zero while it answers.
type MetadataProviderStatus struct {
	State string
	Until time.Time
	// Calls are the requests of each of the last 24 hours, this hour last.
	Calls []int64
}

func (s *Server) providerInfo(snapshot *settings.Snapshot, provider settings.MetadataProvider) gen.MetadataProviderInfo {
	pace, _ := snapshot.ProviderPace(provider.Key)
	ceiling := provider.MaxPerMinute
	if ceiling == 0 {
		ceiling = settings.MaxProviderPerMinute
	}
	status := MetadataProviderStatus{State: ProviderAnswering}
	if s.providerStatus != nil {
		status = s.providerStatus(provider.Key)
	}
	var until *time.Time
	if !status.Until.IsZero() {
		until = &status.Until
	}
	var sharedWith *int
	if s.federation != nil {
		if count := s.federation.SharedWith(provider.Key); count > 0 {
			sharedWith = &count
		}
	}
	return gen.MetadataProviderInfo{
		SharedWith: sharedWith,
		Status:     gen.MetadataProviderInfoStatus(status.State), StatusUntil: until, Calls: nonNil(status.Calls),
		Key: provider.Key, Label: provider.Label, Carries: nonNil(provider.Carries), NeedsKey: provider.NeedsKey && !keyStored(snapshot, provider.Key),
		Enabled: snapshot.ProviderEnabled(provider.Key), CanDisable: snapshot.ProviderCanBeSwitchedOff(provider.Key),
		KeyStored:  snapshot.ProviderKeyStored(provider.Key),
		MediaTypes: nonNil(provider.MediaTypes), AlsoFor: nonNil(provider.AlsoFor),
		Provisional: new(provider.Provisional), Custom: new(provider.Custom),
		PerMinute: pace, DefaultPerMinute: provider.PerMinute, MaxPerMinute: ceiling, Published: provider.Published,
	}
}

// SetMetadataProviderPace sets a provider's pace for every library; the limiter reads it at the next request.
func (s *Server) SetMetadataProviderPace(w http.ResponseWriter, r *http.Request, key string) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var body gen.SetMetadataProviderPaceJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected per_minute") {
		return
	}
	if err := s.auth.Registry.LookupAll(settings.KeyMetadataProviderPaces); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if err := s.auth.Settings.SetProviderPace(r.Context(), s.wall, key, body.PerMinute); err != nil {
		s.writeSettingsProblem(w, err, "Bad request", "the provider", "Nothing was changed.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// keyStored says the owner's key for a provider that needs one is in place.
func keyStored(snapshot *settings.Snapshot, key string) bool { return snapshot.ProviderKeyStored(key) }

// SetMetadataProviderKey stores or clears the owner's key for a provider.
func (s *Server) SetMetadataProviderKey(w http.ResponseWriter, r *http.Request, key string) {
	setting, takesKey := settings.ProviderKeySetting(key)
	if !takesKey {
		s.notFound(w, "that provider takes no key")
		return
	}
	if err := s.auth.Registry.LookupAll(setting); err != nil {
		writeError(w, s.logger, err)
		return
	}
	hadKey := s.auth.Settings.Snapshot().ProviderKeyStored(key)
	s.setProviderKey(w, r, setting, func(ctx context.Context, cl clock.Clock, secret secrets.Secret) error {
		if err := s.auth.Settings.SetProviderKey(ctx, cl, key, secret); err != nil {
			return err
		}
		if key == settings.SourceAcoustID && !hadKey && !secret.IsZero() {
			s.retryFingerprintSkipped(ctx)
		}
		// A wait the old key earned does not hold for the new one.
		if s.resumeProvider != nil {
			s.resumeProvider(key)
		}
		return nil
	})
}

// SetAcoustidUserKey stores or clears the account key lookups carry; a first one runs what was skipped for want of it.
func (s *Server) SetAcoustidUserKey(w http.ResponseWriter, r *http.Request) {
	if !s.requireAdministrator(w, r) {
		return
	}
	hadKey := s.auth.Settings.Snapshot().AcoustIDUserKeyStored()
	s.setProviderKey(w, r, settings.KeyAcoustIDUserKey, func(ctx context.Context, cl clock.Clock, secret secrets.Secret) error {
		if err := s.auth.Settings.SetAcoustIDUserKey(ctx, cl, secret); err != nil {
			return err
		}
		if !hadKey && !secret.IsZero() {
			s.retryFingerprintSkipped(ctx)
		}
		return nil
	})
}

// The files an absent AcoustID key made the fingerprint pass skip run again once one arrives (D12); never fatal.
func (s *Server) retryFingerprintSkipped(ctx context.Context) {
	if s.fingerprintRetrier == nil {
		return
	}
	if directories, err := s.fingerprintRetrier.RetryFingerprintSkipped(ctx); err != nil {
		s.logger.Warn("could not re-run what a missing AcoustID key skipped", "error", err)
	} else if directories > 0 {
		s.logger.Info("re-running what a missing AcoustID key skipped", "directories", directories)
	}
}

// ListMetadataProviders answers every provider, what it serves and whether it is on.
func (s *Server) ListMetadataProviders(w http.ResponseWriter, r *http.Request) {
	if _, err := authz.FromContext(r.Context()); err != nil {
		writeError(w, s.logger, err)
		return
	}
	snapshot := s.auth.Settings.Snapshot()
	compiled := settings.AllMetadataProviders()
	providers := make([]gen.MetadataProviderInfo, 0, len(compiled))
	for _, provider := range compiled {
		if (provider.Provisional && !snapshot.LocalSourceInUse(provider.Key)) || s.hidden("metadata", provider.Key) {
			continue
		}
		providers = append(providers, s.providerInfo(snapshot, provider))
	}
	writeJSON(w, s.logger, http.StatusOK, struct {
		Providers []gen.MetadataProviderInfo `json:"providers"`
	}{providers})
}

// ResumeMetadataProvider ends a failing provider's wait.
func (s *Server) ResumeMetadataProvider(w http.ResponseWriter, r *http.Request, key string) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if _, known := settings.MetadataProviderByKey(key); !known || s.resumeProvider == nil {
		s.notFound(w, "no such provider")
		return
	}
	s.resumeProvider(key)
	w.WriteHeader(http.StatusNoContent)
}

// SetMetadataProviderEnabled switches a provider on or off for every library.
func (s *Server) SetMetadataProviderEnabled(w http.ResponseWriter, r *http.Request, key string) {
	if !s.requireAdministrator(w, r) {
		return
	}
	var body gen.SetMetadataProviderEnabledJSONRequestBody
	if !s.decodeBody(w, r, maxUserBody, &body, "expected enabled") {
		return
	}
	if err := s.auth.Registry.LookupAll(settings.KeyMetadataDisabledProviders, settings.KeyMetadataWikidata, settings.KeyMetadataTheAudioDB, settings.KeyMetadataAcoustID); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if err := s.auth.Settings.SetProviderEnabled(r.Context(), s.wall, key, body.Enabled); err != nil {
		s.writeSettingsProblem(w, err, "Bad request", "the provider", "Nothing was changed.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// GetLibraryMetadataSources answers a library's provider order and what its media type could use.
func (s *Server) GetLibraryMetadataSources(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	category, err := s.libraryFor(r, id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, s.metadataSourcesView(category))
}

// SetLibraryMetadataSources saves a library's provider order; an empty list returns it to the instance's.
func (s *Server) SetLibraryMetadataSources(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	category, err := s.libraryFor(r, id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	var body struct {
		Sources            *[]string `json:"sources"`
		IncludeBootlegOnly *bool     `json:"include_bootleg_only"`
		MusicVideos        *bool     `json:"music_videos"`
		PreferAdvisory     *string   `json:"prefer_advisory"`
	}
	if !s.decodeBody(w, r, maxUserBody, &body, "expected sources or include_bootleg_only") {
		return
	}
	if body.PreferAdvisory != nil && !oneOf(*body.PreferAdvisory, "none", string(settings.AdvisoryExplicit), string(settings.AdvisoryClean)) {
		s.writeBadEnum(w, "prefer_advisory", "none", string(settings.AdvisoryExplicit), string(settings.AdvisoryClean))
		return
	}
	if body.Sources != nil {
		err = s.auth.Settings.SetCategoryMetadataSources(r.Context(), id, *body.Sources)
	}
	if err == nil && body.IncludeBootlegOnly != nil {
		err = s.auth.Settings.SetCategoryIncludeBootlegOnly(r.Context(), id, *body.IncludeBootlegOnly)
	}
	if err == nil && body.MusicVideos != nil {
		err = s.auth.Settings.SetCategoryMusicVideos(r.Context(), id, *body.MusicVideos)
	}
	if err == nil && body.PreferAdvisory != nil {
		prefer := settings.Advisory(*body.PreferAdvisory)
		if prefer == "none" {
			prefer = ""
		}
		err = s.auth.Settings.SetCategoryPreferAdvisory(r.Context(), id, prefer)
	}
	if err != nil {
		s.writeSettingsProblem(w, err, "The providers have problems", "the providers", "Nothing was changed.")
		return
	}
	writeJSON(w, s.logger, http.StatusOK, s.metadataSourcesView(category))
}

// GetLibraryReleaseTypes answers the release types an artist followed in a library brings in.
func (s *Server) GetLibraryReleaseTypes(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	category, err := s.libraryFor(r, id)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, s.logger, http.StatusOK, gen.LibraryReleaseTypes{Types: category.MonitorReleaseTypes})
}

// SetLibraryReleaseTypes saves the release types followed artists bring in; at least one.
func (s *Server) SetLibraryReleaseTypes(w http.ResponseWriter, r *http.Request, id int64) {
	if !s.requireAdministrator(w, r) {
		return
	}
	if _, err := s.libraryFor(r, id); err != nil {
		writeError(w, s.logger, err)
		return
	}
	var body gen.LibraryReleaseTypes
	if !s.decodeBody(w, r, maxUserBody, &body, "expected types") {
		return
	}
	if err := s.auth.Settings.SetCategoryMonitorReleaseTypes(r.Context(), id, body.Types); err != nil {
		s.writeSettingsProblem(w, err, "The release types have problems", "the release types", "Nothing was changed.")
		return
	}
	writeJSON(w, s.logger, http.StatusOK, gen.LibraryReleaseTypes{Types: body.Types})
}
