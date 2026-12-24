package settings_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// Every kind of secret the settings hold has to come out, or a diagnostics bundle could carry it.
func TestSealedValues_FindsEveryKindOfSecret(t *testing.T) {
	cache, fake := newCache(t)
	cipher, err := secrets.New(testCipherKey())
	if err != nil {
		t.Fatal(err)
	}
	cache.EnableSecrets(cipher)
	ctx, at := t.Context(), fake.Now().Unix()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	user, err := cache.CreateUser(ctx, fake, "owner", "hash", settings.RoleAdmin)
	must(err)
	_, err = cache.CreateIndexer(ctx, settings.IndexerRequest{Name: "i", Impl: "newznab", BaseURL: "http://i.invalid", Enabled: true}, "indexer-secret", at)
	must(err)
	_, err = cache.CreateDownloader(ctx, settings.DownloaderRequest{Name: "d", Impl: "sabnzbd", BaseURL: "http://d.invalid", Protocol: "usenet"},
		`{"username":"downloader-user","password":"downloader-secret"}`, at)
	must(err)
	_, err = cache.CreateArrInstance(ctx, settings.ArrInstanceRequest{App: settings.ArrAppLidarr, Name: "a", BaseURL: "http://a.invalid"}, "arr-secret", at)
	must(err)
	_, err = cache.CreateMediaServer(ctx, settings.MediaServerRequest{Kind: "jellyfin", Name: "m", BaseURL: "http://m.invalid"}, "media-secret", at)
	must(err)
	_, err = cache.SaveWebhook(ctx, settings.Webhook{Name: "w", Preset: "discord", URL: "https://hooks.invalid/address-secret", Secret: "hook-secret", Events: []string{"imported"}}, at)
	must(err)
	subtitle := secrets.Secret("subtitle-secret")
	must(cache.SetSubtitleProvider(ctx, settings.SubtitleSubdl, true, &subtitle))
	must(cache.SetProviderKey(ctx, fake, settings.SourceAcoustID, "provider-secret"))
	must(cache.SetAcoustIDUserKey(ctx, fake, "userkey-secret"))
	_, err = cache.CreateAPIKey(ctx, fake, settings.NewAPIKey{UserID: user.ID, Name: "k", Hash: "keyhash", Key: "api-secret", Expires: fake.Now().AddDate(1, 0, 0)})
	must(err)
	must(cache.SetCalendarFeed(ctx, fake, user.ID, "feed-secret", "feedhash"))

	opened, err := cache.SealedValues(ctx)
	must(err)
	reveal := func(values []secrets.Secret) (out []string) {
		for _, value := range values {
			out = append(out, value.Reveal())
		}
		return out
	}
	found := reveal(opened.Secrets)
	for _, want := range []string{
		"indexer-secret", "downloader-secret", "arr-secret", "media-secret", "https://hooks.invalid/address-secret",
		"hook-secret", "subtitle-secret", "provider-secret", "userkey-secret", "api-secret", "feed-secret",
	} {
		if !slices.Contains(found, want) {
			t.Errorf("%s is not found among %d", want, len(found))
		}
	}
	if names := reveal(opened.Usernames); !slices.Equal(names, []string{"downloader-user"}) || slices.Contains(found, "downloader-user") {
		t.Errorf("user names = %v, want the downloader's apart from the secrets", names)
	}
}
