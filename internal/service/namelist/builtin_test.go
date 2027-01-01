package namelist_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/blockrules"
	"github.com/makearr/Solarr/internal/identify/listfile"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/service/namelist"
)

// The shipped file is the one place real names stand, so each row must say where it came from.
func TestShippedListReadsWholeAndSaysWhereEveryRowCameFrom(t *testing.T) {
	data, err := os.ReadFile("default.csv")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	column := func(name string) int { return slices.Index(rows[0], name) }
	claimed := map[[4]string]string{}
	for line, row := range rows[1:] {
		source, licence := row[column("source")], row[column("licence")]
		if source == "" || !slices.Contains([]string{"CC0-1.0", "MIT", "GPL-3.0", "AGPL-3.0", "LGPL-3.0", "Apache-2.0"}, licence) {
			t.Errorf("line %d: source %q, licence %q", line+2, source, licence)
		}
		key := [4]string{row[column("type")], row[column("entity")], library.AliasKey(row[column("alias")]), row[column("id")]}
		name := library.AliasKey(row[column("name")])
		if have, ok := claimed[key]; ok && have != name {
			t.Errorf("line %d: one alias names two things", line+2)
		}
		claimed[key] = name
	}

	held := &names{}
	stored := &lists{}
	service := namelist.Service{Lists: stored, Names: held, Clock: clock.NewFakeAtEpoch()}
	if err := service.Refresh(t.Context(), settings.NameList{ID: 1, Purpose: settings.PurposeAlias, Kind: settings.NameListDefault, Format: "csv", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	outcome := namelist.OutcomeOf(stored.saved[0])
	if outcome.Skipped != 0 || outcome.Failure != namelist.FailureNone || outcome.Entries != len(rows)-1 {
		t.Fatalf("outcome = %+v, %d rows", outcome, len(rows)-1)
	}
	if held.replaced[0][0].Rank != library.RankShipped {
		t.Fatal("rows of the shipped list are not marked")
	}
}

type oneList struct {
	lists
	list settings.NameList
}

func (o *oneList) NameLists(context.Context) ([]settings.NameList, error) {
	return []settings.NameList{o.list}, nil
}

func (o *oneList) NameList(context.Context, int64) (settings.NameList, error) { return o.list, nil }

func TestShippedListIsReadAgainOnlyWhenItsBytesChangeAndCannotBeRemoved(t *testing.T) {
	stored := &oneList{list: settings.NameList{ID: 7, Purpose: settings.PurposeAlias, Kind: settings.NameListDefault, Format: "csv", Enabled: true}}
	service := namelist.Service{Lists: stored, Names: &names{}, Clock: clock.NewFakeAtEpoch(),
		Shipped: []byte("type,entity,name,alias\ncomic,work,Harbour Lights,Harbor Lamps\n")}
	outdated := func() bool {
		t.Helper()
		found, err := service.Outdated(t.Context(), settings.PurposeAlias)
		if err != nil || len(found) > 1 || len(found) == 1 && found[0].ID != 7 {
			t.Fatal(found, err)
		}
		return len(found) == 1
	}
	if !outdated() {
		t.Fatal("a list never read is not outdated")
	}
	if err := service.Refresh(t.Context(), stored.list); err != nil {
		t.Fatal(err)
	}
	stored.list = stored.saved[0]
	if outdated() {
		t.Fatal("unchanged bytes are outdated")
	}
	service.Shipped = append(service.Shipped, "comic,work,Tide Line,Tidal Line\n"...)
	if !outdated() {
		t.Fatal("other bytes are not outdated")
	}
	stored.list.Enabled = false
	if outdated() {
		t.Fatal("a list turned off is queued")
	}
	if err := service.Delete(t.Context(), 7); !errors.Is(err, settings.ErrBuiltinList) {
		t.Fatalf("delete = %v", err)
	}
}

type blockStore struct {
	lists
	replaced []listfile.Block
}

func (b *blockStore) ReplaceBlockEntries(_ context.Context, _ int64, entries []listfile.Block) error {
	b.replaced = entries
	return nil
}

func TestShippedBlockListReadsWhole(t *testing.T) {
	data, err := os.ReadFile("default_blocks.csv")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	column := func(name string) int { return slices.Index(rows[0], name) }
	seen := map[string]bool{}
	for line, row := range rows[1:] {
		source, licence := row[column("source")], row[column("licence")]
		if source == "" || !slices.Contains([]string{"CC0-1.0", "MIT", "GPL-3.0", "AGPL-3.0", "LGPL-3.0", "Apache-2.0"}, licence) {
			t.Errorf("line %d: source %q, licence %q", line+2, source, licence)
		}
		key := row[column("type")] + " " + row[column("match")] + " " + blockrules.Key(row[column("match")], row[column("value")])
		if seen[key] {
			t.Errorf("line %d: listed twice", line+2)
		}
		seen[key] = true
	}
	read := func(location string) []listfile.Block {
		t.Helper()
		stored := &blockStore{}
		service := namelist.Service{Lists: stored, Clock: clock.NewFakeAtEpoch()}
		list := settings.NameList{ID: 1, Purpose: settings.PurposeBlock, Kind: settings.NameListDefault, Location: location, Format: "csv", Enabled: true}
		if err := service.Refresh(t.Context(), list); err != nil {
			t.Fatal(err)
		}
		if outcome := namelist.OutcomeOf(stored.saved[0]); outcome.Skipped != 0 || outcome.Failure != namelist.FailureNone {
			t.Fatalf("outcome = %+v", outcome)
		}
		return stored.replaced
	}
	groups, rest := read(settings.ShippedGroups), read("")
	if len(groups)+len(rest) != len(rows)-1 || len(groups) == 0 {
		t.Fatalf("%d groups and %d others read of %d rows", len(groups), len(rest), len(rows)-1)
	}
	for _, block := range groups {
		if block.Category != listfile.CategoryGroup {
			t.Errorf("%s stands in the group list", block.Value)
		}
	}
	for _, block := range rest {
		if block.Category == listfile.CategoryGroup {
			t.Errorf("group %s stands in the other list", block.Value)
		}
	}
}

type stored struct {
	lists
	entries []settings.BlockEntry
}

func (s *stored) BlockEntries(context.Context) ([]settings.BlockEntry, error) { return s.entries, nil }

func TestOneEntryForSeveralMediaTypesIsOneRowAndTypedOnesComeFirst(t *testing.T) {
	entry := func(id int64, kind, mediaType, value string) settings.BlockEntry {
		return settings.BlockEntry{ID: id, ListName: kind, ListKind: kind, Block: listfile.Block{Type: mediaType, Match: listfile.MatchWord, Value: value, Category: listfile.CategoryVersion}}
	}
	service := namelist.Service{Lists: &stored{entries: []settings.BlockEntry{
		entry(1, settings.NameListOwn, "movie", "zzz"), entry(2, settings.NameListOwn, "tv", "zzz"),
		{ID: 5, ListName: "own", ListKind: settings.NameListOwn, Block: listfile.Block{Type: "tv", Match: listfile.MatchWord, Value: "aaa", Category: listfile.CategoryVersion, Allow: true}},
		entry(3, settings.NameListDefault, "movie", "aaa"), entry(4, settings.NameListDefault, "tv", "aaa"),
	}}}
	merged, err := service.MergedBlocks(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, row := range merged {
		got = append(got, fmt.Sprintf("%s %v %v allow=%t off=%t", row.Value, row.Types, row.OwnIDs, row.Allow, row.Off))
	}
	// The one allowed for series stands apart from the films' entry, which is still refused.
	want := []string{"aaa [tv] [5] allow=true off=false", "zzz [movie tv] [1 2] allow=false off=false", "aaa [movie] [] allow=false off=false"}
	if !slices.Equal(got, want) {
		t.Fatalf("rows = %q, want %q", got, want)
	}
}
