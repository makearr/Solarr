package settings

import (
	"context"
	"fmt"
	"slices"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// The owner's keys for the movie providers that need one, sealed like the others.
const (
	KeyMDBListAPIKey = "metadata.mdblist.api_key"
	KeyOMDbAPIKey    = "metadata.omdb.api_key"
	KeyFanartAPIKey  = "metadata.fanart.api_key"
	// KeyGoogleBooksAPIKey is optional: Google Books answers without one, on a small quota shared by everyone.
	KeyGoogleBooksAPIKey = "metadata.googlebooks.api_key"
	// KeyHardcoverAPIKey is the owner's Hardcover API token (hardcover.app/account/api).
	KeyHardcoverAPIKey = "metadata.hardcover.api_key"
	// The owner's keys for the stash-box servers, from the account page of each.
	KeyStashDBAPIKey   = "metadata.stashdb.api_key"
	KeyThePornDBAPIKey = "metadata.theporndb.api_key"
	KeyFansDBAPIKey    = "metadata.fansdb.api_key"
	// KeyComicVineAPIKey is the owner's ComicVine key; KeyMetronAccount is the Metron "user:password" pair, sealed as one value.
	KeyComicVineAPIKey = "metadata.comicvine.api_key"
	KeyMetronAccount   = "metadata.metron.account"
	// KeyGCDAccount is an optional comics.org "user:password" pair, sealed as one value.
	KeyGCDAccount = "metadata.gcd.account"
	// KeyLastFMAPIKey and KeyDiscogsToken are the owner's own; KeySpotifyClient is "client id:client secret", sealed as one value.
	KeyLastFMAPIKey  = "metadata.lastfm.api_key"
	KeyDiscogsToken  = "metadata.discogs.token"
	KeySpotifyClient = "metadata.spotify.client"
	// KeyMALClientID is the owner's MyAnimeList client id; KeyAniDBClient is the client name registered at anidb.net.
	KeyMALClientID = "metadata.myanimelist.client_id"
	KeyAniDBClient = "metadata.anidb.client"
)

// providerKeySettings maps a provider to the setting its key is sealed under.
var providerKeySettings = map[string]string{
	MovieSourceMDBList: KeyMDBListAPIKey, MovieSourceOMDb: KeyOMDbAPIKey, MovieSourceFanart: KeyFanartAPIKey,
	BookSourceGoogleBooks: KeyGoogleBooksAPIKey, BookSourceHardcover: KeyHardcoverAPIKey,
	AdultSourceStashDB: KeyStashDBAPIKey, AdultSourceThePornDB: KeyThePornDBAPIKey, AdultSourceFansDB: KeyFansDBAPIKey,
	ComicSourceComicVine: KeyComicVineAPIKey, ComicSourceMetron: KeyMetronAccount, ComicSourceGCD: KeyGCDAccount,
	SourceLastFM: KeyLastFMAPIKey, SourceDiscogs: KeyDiscogsToken, SourceSpotify: KeySpotifyClient,
	TVSourceMAL: KeyMALClientID, TVSourceAniDB: KeyAniDBClient,
	TVSourceTMDB: KeyTMDBAPIKey, TVSourceTVDB: KeyTVDBAPIKey, SourceTheAudioDB: KeyTheAudioDBAPIKey, SourceAcoustID: KeyAcoustIDAPIKey,
}

// ProviderKeySetting answers the setting a provider's key is sealed under, false for a provider without one.
func ProviderKeySetting(provider string) (string, bool) {
	setting, has := providerKeySettings[provider]
	return setting, has
}

// ProviderKeyProviders lists every provider that takes a key, in name order.
func ProviderKeyProviders() []string {
	providers := make([]string, 0, len(providerKeySettings))
	for provider := range providerKeySettings {
		providers = append(providers, provider)
	}
	slices.Sort(providers)
	return providers
}

// ProviderKeyStored reports whether the owner's key for a provider is stored, without opening it.
func (s *Snapshot) ProviderKeyStored(provider string) bool {
	setting, has := providerKeySettings[provider]
	return has && s.policy[setting] != ""
}

// ProviderKey opens the owner's key for a provider; empty when none is stored.
func (c *Cache) ProviderKey(provider string) (secrets.Secret, error) {
	setting, has := providerKeySettings[provider]
	if !has {
		return "", fmt.Errorf("settings: %s takes no key", provider)
	}
	return c.openSealedPolicy(setting)
}

// SetProviderKey stores the owner's key for a provider sealed, or clears it.
func (c *Cache) SetProviderKey(ctx context.Context, cl clock.Clock, provider string, key secrets.Secret) error {
	setting, has := providerKeySettings[provider]
	if !has {
		return fmt.Errorf("settings: %s takes no key", provider)
	}
	hadKey := c.Snapshot().ProviderKeyStored(provider)
	if err := c.setSealedPolicy(ctx, cl, setting, key); err != nil {
		return err
	}
	// A provider that starts off for want of a key comes on with its first one.
	if !hadKey && !key.IsZero() && !c.Snapshot().ProviderEnabled(provider) {
		return c.SetProviderEnabled(ctx, cl, provider, true)
	}
	return nil
}
