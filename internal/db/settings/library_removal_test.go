package settings_test

import (
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
)

// Where items were placed is remembered per library; nobody can see or clear it, so it may not hold the library.
func TestRemoveCategory_ForgetsWhereItemsWerePlaced(t *testing.T) {
	cache, _ := newCache(t)
	library := mustCategory(t, cache, "music", "Music", 10)
	root := mustRoot(t, cache, "/media/music", "")
	attach(t, cache, library.ID, root.ID, 0, 1, true)
	if err := cache.SetPlacementAffinity(t.Context(), library.ID, "artist:1", root.ID, 1); err != nil {
		t.Fatal(err)
	}
	if err := cache.CheckRemoveCategory(t.Context(), library.ID); err != nil {
		t.Fatalf("CheckRemoveCategory: %v", err)
	}
	if err := cache.RemoveCategory(t.Context(), library.ID); err != nil {
		t.Fatalf("RemoveCategory: %v", err)
	}
}

// A further media type of a library opens to those who may see the library, and to nobody by the new-library grant.
func TestAddLibraryType_GivesNobodyMoreThanTheLibrary(t *testing.T) {
	cache, fake := newCache(t)
	library := mustCategory(t, cache, "tv", "Shows", 10)
	limits := cache.DefaultLimits(settings.RoleReadonly)
	limits.NewLibraryPermission = settings.PermissionManage
	user, err := cache.CreateAccount(t.Context(), fake, settings.NewAccount{Username: "guest", PasswordHash: "x", Role: settings.RoleReadonly, Limits: limits})
	if err != nil {
		t.Fatal(err)
	}
	member, err := cache.AddLibraryType(t.Context(), library.ID, "movie", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := cache.Snapshot().Permission(user.ID, member.ID); got != settings.PermissionNone && got != "" {
		t.Errorf("access to the new type = %q for an account without the library", got)
	}
}

func TestDelete_RefusesWhatAMediaTypeDefaultsTo(t *testing.T) {
	cache, fake := newCache(t)
	profile, err := cache.CreateQualityProfile(t.Context(), "Default", `{"require":{}}`, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	spare, err := cache.CreateQualityProfile(t.Context(), "Spare", `{"require":{}}`, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	language, err := cache.CreateLanguageProfile(t.Context(), settings.LanguageProfile{Name: "English"})
	if err != nil {
		t.Fatal(err)
	}
	target, err := cache.CreateQualityTarget(t.Context(), settings.QualityTarget{Name: "Small", MediaType: "music", AudioCodec: "opus", Container: "opus", TolerancePct: 10})
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.SetTypeDefaults(t.Context(), fake, "music", settings.TypeDefaults{QualityProfileIDs: []int64{profile.ID}, LanguageProfileID: &language.ID, TargetID: &target.ID}); err != nil {
		t.Fatal(err)
	}
	for name, refused := range map[string]error{
		"quality profile":          cache.DeleteQualityProfile(t.Context(), profile.ID),
		"quality profile replaced": cache.ReplaceQualityProfile(t.Context(), profile.ID, spare.ID),
		"language profile":         cache.DeleteLanguageProfile(t.Context(), language.ID),
		"quality target":           cache.DeleteQualityTarget(t.Context(), target.ID),
	} {
		if !errors.Is(refused, settings.ErrInUse) {
			t.Errorf("%s: %v, want it in use", name, refused)
		}
	}
	if err := cache.SetTypeDefaults(t.Context(), fake, "music", settings.TypeDefaults{}); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(cache.DeleteQualityProfile(t.Context(), profile.ID), cache.DeleteLanguageProfile(t.Context(), language.ID), cache.DeleteQualityTarget(t.Context(), target.ID)); err != nil {
		t.Errorf("once no type names them: %v", err)
	}
}

func TestProviderPace_OfALocalProvider(t *testing.T) {
	cache, fake := newCache(t)
	key := settings.LocalSource("jellyfin")
	if err := cache.SetProviderPace(t.Context(), fake, key, 90); err != nil {
		t.Fatal(err)
	}
	if pace, own := cache.Snapshot().ProviderPace(key); pace != 90 || !own {
		t.Errorf("pace = %d (own %v), want the 90 just set", pace, own)
	}
}

// An export carries the proxy without its password: importing it keeps the password, another proxy never receives it.
func TestImport_KeepsTheProxyPasswordForItsOwnProxyOnly(t *testing.T) {
	cache, fake := cacheWithSecrets(t)
	if err := cache.SetNetworkSettings(t.Context(), fake, settings.NetworkSettings{ProxyEnabled: true, ProxyURL: "http://user:hidden@proxy.example:3128"}, netip.Addr{}); err != nil {
		t.Fatal(err)
	}
	document := cache.Export()
	for _, step := range []struct{ imported, want string }{
		{document.Settings.NetworkProxyURL, "http://user:hidden@proxy.example:3128"},
		{"http://other.example:3128", "http://other.example:3128"},
		{"http://user:new@third.example:3128", "http://user:new@third.example:3128"},
	} {
		document.Settings.NetworkProxyURL = step.imported
		if err := cache.Import(t.Context(), fake, netip.Addr{}, document); err != nil {
			t.Fatal(err)
		}
		if got := cache.Snapshot().NetworkSettings(); got.ProxyURL != step.want || got.ProxyURLPublic == "http://user:new@third.example:3128" {
			t.Errorf("after importing %s: dialled %s, shown %s", step.imported, got.ProxyURL, got.ProxyURLPublic)
		}
	}
}

// A connection is a setting a person made, so changing one backs settings.db up as any other change does.
func TestBackupOnChange_CoversConnections(t *testing.T) {
	cache, opened, backups, fake := newCacheWithBackupDir(t)
	cache.EnableBackupOnChange(t.Context(), fake, backups, 5, nil)
	fake.Advance(25 * time.Hour)
	if _, err := cache.CreateProxy(t.Context(), settings.ProxyRequest{Name: "Out", Kind: settings.ProxyHTTP, URL: "http://proxy.example:3128"}, 1); err != nil {
		t.Fatal(err)
	}
	if count := rotationBackups(t, opened, backups); count != 2 {
		t.Errorf("rotation backups = %d, want 2 (startup, then the new proxy)", count)
	}
}

// An imported type of a library that exists already opens to whom the library is open, not to every account.
func TestImport_ANewTypeOfALibraryGivesNobodyMoreThanTheLibrary(t *testing.T) {
	cache, fake := newCache(t)
	mustCategory(t, cache, "tv", "Shows", 10)
	limits := cache.DefaultLimits(settings.RoleReadonly)
	limits.NewLibraryPermission = settings.PermissionManage
	user, err := cache.CreateAccount(t.Context(), fake, settings.NewAccount{Username: "guest", PasswordHash: "x", Role: settings.RoleReadonly, Limits: limits})
	if err != nil {
		t.Fatal(err)
	}
	document := settings.Document{Version: 1, Categories: []settings.CategoryEntry{{MediaType: "movie", Name: "Shows", LibraryOf: "tv/Shows"}}}
	if err := cache.Import(t.Context(), fake, netip.Addr{}, document); err != nil {
		t.Fatal(err)
	}
	for _, category := range cache.Snapshot().Categories() {
		if got := cache.Snapshot().Permission(user.ID, category.ID); got != settings.PermissionNone && got != "" {
			t.Errorf("access to %s = %q for an account without the library", category.MediaType, got)
		}
	}
}
