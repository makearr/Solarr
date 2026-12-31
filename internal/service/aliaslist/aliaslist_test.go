package aliaslist_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/service/aliaslist"
)

type lists struct {
	aliaslist.Lists
	saved []settings.AliasList
}

func (l *lists) SetAliasListState(_ context.Context, list settings.AliasList) error {
	l.saved = append(l.saved, list)
	return nil
}

type names struct {
	aliaslist.Names
	replaced [][]library.ListAlias
}

func (n *names) Replace(_ context.Context, _, _ int64, entries []library.ListAlias) error {
	n.replaced = append(n.replaced, entries)
	return nil
}

func (n *names) HeldExternalIDs(context.Context, string) (map[string]string, error) {
	return map[string]string{"tt1": "movie"}, nil
}

func (n *names) HeldTitleKeys(context.Context, string) (map[string]bool, error) { return nil, nil }

type answer struct {
	body  []byte
	etag  string
	asked []string
}

func (a *answer) Fetch(_ context.Context, url, etag string) (io.ReadCloser, string, bool, error) {
	a.asked = append(a.asked, url+" "+etag)
	if etag != "" && etag == a.etag {
		return nil, etag, true, nil
	}
	return io.NopCloser(bytes.NewReader(a.body)), a.etag, false, nil
}

func TestRefreshReplacesOnlyWhatChangedAndKeepsNamesOfAFailedRead(t *testing.T) {
	stored, held := &lists{}, &names{}
	remote := &answer{etag: `"1"`, body: []byte(`{"format":"solarr-aliases","aliases":[{"type":"movie","name":"Harbour","alias":"Hafen"},{"type":"movie"}]}`)}
	service := aliaslist.Service{Lists: stored, Names: held, Fetch: remote, Clock: clock.NewFakeAtEpoch()}
	list := settings.AliasList{ID: 1, Kind: settings.AliasListURL, Location: "https://lists.example/a.json", Format: "json", Enabled: true}

	if err := service.Refresh(t.Context(), list); err != nil {
		t.Fatal(err)
	}
	read := stored.saved[0]
	outcome := aliaslist.OutcomeOf(read)
	if len(held.replaced) != 1 || read.Entries != 1 || read.ETag != `"1"` || outcome.Skipped != 1 || outcome.Failure != aliaslist.FailureNone {
		t.Fatalf("list = %+v, outcome = %+v", read, outcome)
	}
	// Unchanged: nothing is rewritten and the report stays.
	if err := service.Refresh(t.Context(), read); err != nil {
		t.Fatal(err)
	}
	if len(held.replaced) != 1 || aliaslist.OutcomeOf(stored.saved[1]).Skipped != 1 {
		t.Fatalf("unchanged list was rewritten: %+v", stored.saved[1])
	}
	remote.etag, remote.body = `"2"`, []byte(`<html>`)
	if err := service.Refresh(t.Context(), stored.saved[1]); err != nil {
		t.Fatal(err)
	}
	broken := stored.saved[2]
	if len(held.replaced) != 1 || broken.Entries != 1 || broken.ETag != `"1"` || aliaslist.OutcomeOf(broken).Failure != aliaslist.FailureFormat {
		t.Fatalf("broken = %+v", broken)
	}
}

func TestIMDbDumpKeepsTheHeldTitlesUnderTheirType(t *testing.T) {
	var packed bytes.Buffer
	writer := gzip.NewWriter(&packed)
	_, _ = io.Copy(writer, strings.NewReader("titleId\tordering\ttitle\tregion\tlanguage\ttypes\tattributes\tisOriginalTitle\ntt1\t1\tHafen\tDE\tde\t\\N\t\\N\t0\ntt2\t1\tElse\tDE\tde\t\\N\t\\N\t0\n"))
	_ = writer.Close()
	stored, held := &lists{}, &names{}
	remote := &answer{body: packed.Bytes()}
	service := aliaslist.Service{Lists: stored, Names: held, Fetch: remote, Clock: clock.NewFakeAtEpoch()}
	if err := service.Refresh(t.Context(), settings.AliasList{ID: 2, Kind: settings.AliasListIMDb, Format: "json", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	want := [][]library.ListAlias{{{MediaType: "movie", Entity: "work", Provider: "imdb", ExternalID: "tt1", Alias: "Hafen", Language: "de", Kind: "alias", Confidence: 1}}}
	if !reflect.DeepEqual(held.replaced, want) || !reflect.DeepEqual(remote.asked, []string{aliaslist.IMDbDumpURL + " "}) {
		t.Fatalf("replaced = %+v, asked %v", held.replaced, remote.asked)
	}
}
