package app

import (
	"reflect"
	"testing"

	"github.com/goccy/go-yaml"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/listfile"
)

func TestListsAndOwnEntriesTravelWithTheConfiguration(t *testing.T) {
	first, second := newGoldenServer(t).process, newGoldenServer(t).process
	const address = "https://lists.example/blocks.json?apikey=zzsecret&raw=1"
	added, err := first.cache.CreateNameList(t.Context(), settings.NameListRequest{
		Name: "Theirs", Purpose: settings.PurposeBlock, Kind: settings.NameListURL, Location: address, Format: "json", Enabled: true, RefreshHours: 48,
	})
	if err != nil {
		t.Fatal(err)
	}
	lists, err := first.cache.NameLists(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range lists {
		if list.Location == settings.ShippedGroups {
			if _, err := first.cache.UpdateNameList(t.Context(), list.ID, settings.NameListRequest{Enabled: false}); err != nil {
				t.Fatal(err)
			}
		}
	}
	service := first.nameListService()
	block := listfile.Block{Match: listfile.MatchWord, Value: "zzbad", Category: listfile.CategoryJunk, Note: "mine"}
	if err := service.SaveBlock(t.Context(), 0, block); err != nil {
		t.Fatal(err)
	}
	if code, err := service.SaveAlias(t.Context(), 0, listfile.Entry{Type: "tv", Name: "Harbour Lights", Alias: "Harbor Lamps"}); err != nil || code != "" {
		t.Fatal(code, err)
	}

	exported := func(p *process) settings.Document {
		t.Helper()
		var document settings.Document
		if err := (configExtras{p: p}).Export(t.Context(), &document); err != nil {
			t.Fatal(err)
		}
		text, err := yaml.Marshal(document)
		if err != nil {
			t.Fatal(err)
		}
		var read settings.Document
		if err := yaml.Unmarshal(text, &read); err != nil {
			t.Fatal(err)
		}
		return read
	}
	document := exported(first)
	if len(document.NameLists) != 6 || len(document.BlockEntries) != 1 || len(document.AliasEntries) != 1 {
		t.Fatalf("exported %d lists, %d block and %d alias entries", len(document.NameLists), len(document.BlockEntries), len(document.AliasEntries))
	}
	for _, list := range document.NameLists {
		if list.Name == "Theirs" && list.Location != "https://lists.example/blocks.json?raw=1" {
			t.Errorf("address = %q", list.Location)
		}
	}

	// Twice over, to see that an import adds nothing it already has.
	for range 2 {
		extras := configExtras{p: second}
		if problems := extras.Check(t.Context(), document); len(problems) > 0 {
			t.Fatal(problems)
		}
		if err := extras.Apply(t.Context(), document); err != nil {
			t.Fatal(err)
		}
	}
	got := exported(second)
	if !reflect.DeepEqual(got.NameLists, document.NameLists) || !reflect.DeepEqual(got.BlockEntries, document.BlockEntries) ||
		!reflect.DeepEqual(got.AliasEntries, document.AliasEntries) {
		t.Errorf("imported:\n%+v\n%+v\n%+v\nwant:\n%+v\n%+v\n%+v", got.NameLists, got.BlockEntries, got.AliasEntries,
			document.NameLists, document.BlockEntries, document.AliasEntries)
	}

	// A built-in list of a later version is passed over, not made.
	newer := settings.Document{NameLists: []settings.NameListEntry{{Name: "Solarr: more", Purpose: settings.PurposeBlock, Kind: settings.NameListDefault, Location: "more"}}}
	if err := (configExtras{p: second}).Apply(t.Context(), newer); err != nil {
		t.Fatal(err)
	}

	if err := (configExtras{p: first}).Apply(t.Context(), document); err != nil {
		t.Fatal(err)
	}
	if list, err := first.cache.NameList(t.Context(), added.ID); err != nil || list.Location != address {
		t.Errorf("the stored address became %q, %v", list.Location, err)
	}

	document.BlockEntries = append(document.BlockEntries, listfile.Block{Match: listfile.MatchPattern, Value: "("})
	document.NameLists = append(document.NameLists, settings.NameListEntry{Name: "x", Purpose: "block", Kind: "url", Location: "ftp://x"})
	var paths []string
	for _, problem := range checkNameLists(document, nil) {
		paths = append(paths, problem.Path)
	}
	if want := []string{"name_lists[6].location", "block_entries[1]"}; !reflect.DeepEqual(paths, want) {
		t.Errorf("problems at %v, want %v", paths, want)
	}
}
