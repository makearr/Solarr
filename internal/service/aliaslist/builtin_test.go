package aliaslist_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/service/aliaslist"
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
	service := aliaslist.Service{Lists: stored, Names: held, Clock: clock.NewFakeAtEpoch()}
	if err := service.Refresh(t.Context(), settings.AliasList{ID: 1, Kind: settings.AliasListDefault, Format: "csv", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	outcome := aliaslist.OutcomeOf(stored.saved[0])
	if outcome.Skipped != 0 || outcome.Failure != aliaslist.FailureNone || outcome.Entries != len(rows)-1 {
		t.Fatalf("outcome = %+v, %d rows", outcome, len(rows)-1)
	}
	if !held.replaced[0][0].Builtin {
		t.Fatal("rows of the shipped list are not marked")
	}
}

type oneList struct {
	lists
	list settings.AliasList
}

func (o *oneList) AliasLists(context.Context) ([]settings.AliasList, error) {
	return []settings.AliasList{o.list}, nil
}

func (o *oneList) AliasList(context.Context, int64) (settings.AliasList, error) { return o.list, nil }

func TestShippedListIsReadAgainOnlyWhenItsBytesChangeAndCannotBeRemoved(t *testing.T) {
	stored := &oneList{list: settings.AliasList{ID: 7, Kind: settings.AliasListDefault, Format: "csv", Enabled: true}}
	service := aliaslist.Service{Lists: stored, Names: &names{}, Clock: clock.NewFakeAtEpoch(),
		Shipped: []byte("type,entity,name,alias\ncomic,work,Harbour Lights,Harbor Lamps\n")}
	outdated := func() bool {
		t.Helper()
		id, changed, err := service.Outdated(t.Context())
		if err != nil || id != 7 {
			t.Fatal(id, err)
		}
		return changed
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
