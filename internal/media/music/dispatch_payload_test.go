package music_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/clienttest"
	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	library "github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media/music"
)

// fetchPrograms serves an NZB holding a program for every release whose link names bad, and a clean one otherwise.
func fetchPrograms(bad string) func(context.Context, int64, string) ([]byte, error) {
	return func(_ context.Context, _ int64, link string) ([]byte, error) {
		if !strings.Contains(link, bad) {
			return clienttest.NZB(), nil
		}
		return []byte(`<?xml version="1.0"?><nzb xmlns="http://www.newzbin.com/DTD/2003/nzb"><file subject="&quot;setup.exe&quot; yEnc (1/1)">` +
			`<segments><segment bytes="1" number="1">a@b</segment></segments></file></nzb>`), nil
	}
}

func blockedReasons(t *testing.T, blocklist library.BlocklistStore) map[string]string {
	t.Helper()
	entries, err := blocklist.List(t.Context(), 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, entry := range entries {
		out[entry.GUID] = string(entry.Reason) + " " + entry.DetailJSON
	}
	return out
}

func TestSendBest_ARefusedFileListIsBlockedAndTheNextReleaseSent(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	sender := &fakeSabnzbdSender{clientRef: "nzo-1"}
	dispatcher := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: sender}})
	blocklist := library.NewBlocklistStore(env.library)
	dispatcher.Blocklist = &blocklist
	dispatcher.Fetch = fetchPrograms("bad")
	dispatcher.Payload = func() dispatch.PayloadRules { return dispatch.PayloadRules{Refused: []string{".exe"}} }
	decisions := []library.DecisionDetail{env.decide(t, item.ID, "bad", "ACCEPT"), env.decide(t, item.ID, "good", "ACCEPT")}

	result, err := dispatcher.SendBest(t.Context(), item.ID, decisions, dispatch.Headroom{}, music.GrabAutomatic, env.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if result.Refused != 1 || len(sender.requests) != 1 || sender.requests[0].Name != "good" {
		t.Errorf("refused %d, sent %v; want bad refused and good sent", result.Refused, sender.requests)
	}
	want := map[string]string{"guid-bad": `CORRUPT {"code":"payload_executable","file":"setup.exe"}`}
	if got := blockedReasons(t, blocklist); !reflect.DeepEqual(got, want) {
		t.Errorf("blocklist = %v, want %v", got, want)
	}
}

// A held release refused when its turn comes is dropped and blocked, and the one behind it still goes.
func TestHeld_ARefusedFileListIsBlockedAndTheNextReleaseSent(t *testing.T) {
	e := newHeldEnv(t, true)
	e.grab.Dispatch.Payload = func() dispatch.PayloadRules { return dispatch.PayloadRules{Refused: []string{".exe"}} }
	e.grab.Dispatch.Fetch = fetchPrograms("guid-pasulo")
	sent := e.grabItem(t, e.first.ID).Sent
	if sent == nil || !e.grabItem(t, e.second.ID).Held || !e.grabItem(t, e.third.ID).Held {
		t.Fatal("want the first sent and the two others held")
	}
	if err := e.acquisitions.SetState(t.Context(), sent.ID, "COMPLETED", "", 2); err != nil {
		t.Fatal(err)
	}
	e.sender.clientRef = "nzo-2"

	if got := e.sendHeld(t); got != 1 || e.sender.requests[len(e.sender.requests)-1].Name != "Nosi Zada-Kemaro-2005-FLAC-GROUP" {
		t.Errorf("sent %d, requests %v; want only the third album's release", got, e.sender.requests)
	}
	want := map[string]string{"guid-pasulo": `CORRUPT {"code":"payload_executable","file":"setup.exe"}`}
	if got := blockedReasons(t, e.blocklist); !reflect.DeepEqual(got, want) {
		t.Errorf("blocklist = %v, want %v", got, want)
	}
	if got := e.sendHeld(t); got != 0 {
		t.Errorf("SendHeld sent %d again; the refused release was to be dropped", got)
	}
}

// A grab by hand is blocked like any other, with a name that no JSON may trip over, and taking the block off is the
// override: the same release then goes.
func TestSend_ARefusedGrabByHandIsBlockedAndTheBlockIsItsOverride(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	sender := &fakeSabnzbdSender{clientRef: "nzo-1"}
	dispatcher := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: sender}})
	blocklist := library.NewBlocklistStore(env.library)
	dispatcher.Blocklist = &blocklist
	dispatcher.Fetch = fetchPrograms("bad")
	dispatcher.Payload = func() dispatch.PayloadRules { return dispatch.PayloadRules{Refused: []string{".exe"}} }
	decision := env.decide(t, item.ID, "bad", "ACCEPT")

	for range 2 {
		_, err := dispatcher.Send(t.Context(), item.ID, decision.Decision.ID, nil, env.clock.Now())
		var refused *dispatch.PayloadRefusal
		if !errors.As(err, &refused) || refused.File != "setup.exe" {
			t.Fatalf("Send = %v, want the file list refused", err)
		}
	}
	entries, err := blocklist.List(t.Context(), 0, 10)
	if err != nil || len(entries) != 1 {
		t.Fatalf("blocklist = %+v, %v; want one entry", entries, err)
	}
	if err := blocklist.Remove(t.Context(), entries[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := dispatcher.Send(t.Context(), item.ID, decision.Decision.ID, nil, env.clock.Now()); err != nil {
		t.Fatalf("Send after lifting the block: %v", err)
	}
	if len(sender.requests) != 1 || len(blockedReasons(t, blocklist)) != 0 {
		t.Errorf("sent %d, blocklist %v", len(sender.requests), blockedReasons(t, blocklist))
	}
}

// Only a file-list block is an override when taken off: any other leaves the list judged.
func TestBlocklist_RemovingAnotherBlockAllowsNothing(t *testing.T) {
	env := newSearchTestEnv(t)
	blocklist := library.NewBlocklistStore(env.library)
	indexerID := int64(1)
	for guid, entry := range map[string]library.NewBlocklistEntry{
		"guid-manual": {Reason: library.BlocklistManual, Source: library.BlocklistSourceUser},
		"guid-other":  {Reason: library.BlocklistCorrupt, DetailJSON: `{"code":"audio_gate"}`, Source: library.BlocklistSourceAuto},
	} {
		entry.IndexerID, entry.GUID, entry.Title, entry.CreatedAt = &indexerID, guid, "x", 1
		created, err := blocklist.Create(t.Context(), entry)
		if err != nil {
			t.Fatal(err)
		}
		if err := blocklist.Remove(t.Context(), created.ID); err != nil {
			t.Fatal(err)
		}
		if allowed, err := blocklist.Allowed(t.Context(), indexerID, guid); err != nil || allowed {
			t.Errorf("%s: allowed = %v, %v", guid, allowed, err)
		}
	}
}
