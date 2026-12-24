package settings_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/secrets"
)

// DB-14: everything a library owns in settings.db follows a merge or blocks a delete, never dangles.
func TestMergeCategory_CarriesWhatTheSourceOwns(t *testing.T) {
	cache, _ := newCache(t)
	ctx := t.Context()
	from, err := cache.CreateCategory(ctx, "music", "From", 100)
	if err != nil {
		t.Fatal(err)
	}
	into, err := cache.CreateCategory(ctx, "music", "Into", 101)
	if err != nil {
		t.Fatal(err)
	}
	list := settings.ImportListRequest{Name: "Favourites", Type: "watchlist", URL: "https://example.invalid/a", CadenceHours: 24, Enabled: true}
	for _, owner := range []int64{from.ID, into.ID} {
		if _, err := cache.CreateImportList(ctx, owner, list); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := cache.CreateDownloadFolder(ctx, settings.DownloadFolderRequest{Path: "/downloads/from", Label: "x", CategoryID: &from.ID, Readable: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.CreateExclusionPattern(ctx, settings.ExclusionPattern{Pattern: "*.nfo", Action: settings.ExclusionIgnore, MediaType: "music", CategoryID: &from.ID, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	root, err := cache.CreateRootFolder(ctx, t.TempDir(), "merge")
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.SetPlacementAffinity(ctx, from.ID, "key", root.ID, 1); err != nil {
		t.Fatal(err)
	}

	if _, err := cache.SaveRule(ctx, settings.Rule{Name: "r", Event: "imported", CategoryID: from.ID, WebhookID: 1}, 1); err != nil {
		t.Fatal(err)
	}

	if err := cache.DeleteCategory(ctx, from.ID); !errors.Is(err, settings.ErrInUse) {
		t.Fatalf("delete with owned rows: %v, want in use", err)
	}
	if err := cache.MergeCategory(ctx, from.ID, into.ID); err != nil {
		t.Fatalf("MergeCategory: %v", err)
	}
	lists, err := cache.ImportLists(ctx, into.ID)
	if err != nil || len(lists) != 2 {
		t.Errorf("import lists of the target = %+v, %v; want both, the second renamed", lists, err)
	}
	folders, _ := cache.DownloadFolders(ctx)
	if len(folders) != 1 || folders[0].CategoryID == nil || *folders[0].CategoryID != into.ID {
		t.Errorf("download folders = %+v, want the one moved to the target", folders)
	}
	patterns := 0
	for _, pattern := range cache.Snapshot().ExclusionPatterns() {
		if pattern.CategoryID != nil && *pattern.CategoryID == into.ID {
			patterns++
		}
	}
	if patterns != 1 {
		t.Errorf("patterns of the target = %d, want 1", patterns)
	}
	if got, found, _ := cache.PlacementAffinity(ctx, into.ID, "key"); !found || got != root.ID {
		t.Errorf("placement rule of the target = %d %v", got, found)
	}
	if rules, err := cache.Rules(ctx); err != nil || len(rules) != 1 || rules[0].CategoryID != into.ID {
		t.Errorf("rules = %+v, %v; want the one moved to the target", rules, err)
	}
}

// A media server or webhook tied to the library that goes serves the one it went into, each library named once.
func TestMergeCategory_KeepsMediaServersAndWebhooksOnTheTarget(t *testing.T) {
	cache, _ := newCache(t)
	cipher, err := secrets.New(testCipherKey())
	if err != nil {
		t.Fatal(err)
	}
	cache.EnableSecrets(cipher)
	ctx := t.Context()
	var ids []int64
	for _, name := range []string{"From", "Into", "Other"} {
		created, err := cache.CreateCategory(ctx, "tv", name, 100)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, created.ID)
	}
	from, into, other := ids[0], ids[1], ids[2]
	server, err := cache.CreateMediaServer(ctx, settings.MediaServerRequest{Kind: "jellyfin", Name: "Den", BaseURL: "http://media.local:8096", Enabled: true}, "key", 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.SetMediaServerLibraries(ctx, server.ID, []settings.MediaServerLibrary{
		{CategoryID: from, ServerLibraryID: "a"}, {CategoryID: from, ServerLibraryID: "b"}, {CategoryID: into, ServerLibraryID: "b"},
	}); err != nil {
		t.Fatal(err)
	}
	outgoing := func(libraries ...int64) int64 {
		t.Helper()
		id, err := cache.SaveWebhook(ctx, settings.Webhook{Name: "Chat", Preset: "discord", URL: "https://hooks.example.org/x", Events: []string{"imported"}, CategoryIDs: libraries}, 1)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	limited, both, elsewhere, all := outgoing(from), outgoing(other, from, into), outgoing(other), outgoing()
	incoming, err := cache.SaveInboundWebhook(ctx, settings.InboundWebhook{Name: "In", TokenHash: "h", Actions: []string{"scan"}, CategoryIDs: []int64{from}}, 1)
	if err != nil {
		t.Fatal(err)
	}

	if err := cache.MergeCategory(ctx, from, into); err != nil {
		t.Fatalf("MergeCategory: %v", err)
	}
	want := []settings.MediaServerLibrary{{CategoryID: into, ServerLibraryID: "a"}, {CategoryID: into, ServerLibraryID: "b"}}
	if got, err := cache.MediaServerLibraries(ctx, server.ID); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("mapping = %+v, %v; want %+v", got, err, want)
	}
	for id, want := range map[int64][]int64{limited: {into}, both: {other, into}, elsewhere: {other}, all: {}} {
		if hook, err := cache.WebhookByID(ctx, id); err != nil || !reflect.DeepEqual(hook.CategoryIDs, want) {
			t.Errorf("webhook %d libraries = %v, %v; want %v", id, hook.CategoryIDs, err, want)
		}
	}
	if hook, err := cache.InboundWebhookByID(ctx, incoming); err != nil || !reflect.DeepEqual(hook.CategoryIDs, []int64{into}) {
		t.Errorf("incoming webhook libraries = %v, %v; want the target", hook.CategoryIDs, err)
	}
}
