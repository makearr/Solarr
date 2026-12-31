package music_test

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/acquiring/clienttest"
	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/acquiring/indexer"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

const losslessFirstRules = `{"quality_profile":"lossless-first","compare":["audio_codec","score"],` +
	`"tiers":{"audio_codec":[["flac"],["mp3"]]},"targets":{}}`

// Lidarr's automatic search sends the best release, whatever order the indexer listed them in.
func TestGrab_SendsTheBestReleaseAndNeverSearchesAnAlbumAlreadyDownloading(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, losslessFirstRules)
	searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{
			rawItem("guid-mp3", "Nosi Zada-Devokavur-2001-MP3-320-GROUP"),
			rawItem("guid-flac", "Nosi Zada-Devokavur-2001-FLAC-GROUP"),
		}, nil
	}}
	sender := &fakeSabnzbdSender{clientRef: "nzo-1"}
	grab := music.Grab{Search: env.search(), Dispatch: env.dispatch([]music.DownloaderConn{
		{ID: 5, Protocol: "usenet", Client: sender},
	})}
	indexers := []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}

	first, err := grab.SearchAndSend(t.Context(), item.ID, indexers, music.GrabAutomatic, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchAndSend: %v", err)
	}
	if first.Sent == nil || first.Sent.CandidateTitle != "Nosi Zada-Devokavur-2001-FLAC-GROUP" {
		t.Fatalf("sent %+v, want the FLAC release", first.Sent)
	}

	calls := len(searcher.requests)
	second, err := grab.SearchAndSend(context.Background(), item.ID, indexers, music.GrabAutomatic, env.clock.Now())
	if err != nil {
		t.Fatalf("second SearchAndSend: %v", err)
	}
	if !reflect.DeepEqual(second, music.GrabResult{Best: dispatch.Best{AlreadyInFlight: true}}) || len(searcher.requests) != calls {
		t.Errorf("second = %+v after %d more indexer calls; want AlreadyInFlight and no search",
			second, len(searcher.requests)-calls)
	}
}

// A torrent ranked best is passed over while no torrent client exists; the best usenet release goes.
func TestGrab_PassesOverAReleaseNoClientCanTake(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, losslessFirstRules)
	torrents := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{rawItem("guid-t", "Nosi Zada-Devokavur-2001-FLAC-GROUP")}, nil
	}}
	usenet := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{rawItem("guid-u", "Nosi Zada-Devokavur-2001-MP3-320-GROUP")}, nil
	}}
	sender := &fakeSabnzbdSender{clientRef: "nzo-1"}
	grab := music.Grab{Search: env.search(), Dispatch: env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: sender}})}

	result, err := grab.SearchAndSend(t.Context(), item.ID, []music.IndexerConn{
		{ID: 1, Impl: "torznab", Client: torrents}, {ID: 2, Impl: "newznab", Client: usenet},
	}, music.GrabAutomatic, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchAndSend: %v", err)
	}
	if result.Sent == nil || result.Sent.CandidateTitle != "Nosi Zada-Devokavur-2001-MP3-320-GROUP" {
		t.Errorf("sent %+v, want the usenet release", result.Sent)
	}
}

// A client that declines the best release (SABnzbd's duplicate detection, found live 2026-09-29)
// gets the next best, as Lidarr does, and the refusal is counted rather than reported as a failure.
func TestGrab_ARefusedReleaseGivesWayToTheNextBest(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, losslessFirstRules)
	searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{
			rawItem("guid-flac", "Nosi Zada-Devokavur-2001-FLAC-GROUP"),
			rawItem("guid-mp3", "Nosi Zada-Devokavur-2001-MP3-320-GROUP"),
		}, nil
	}}
	sender := &fakeSabnzbdSender{clientRef: "nzo-1", refuse: map[string]bool{"Nosi Zada-Devokavur-2001-FLAC-GROUP": true}}
	grab := music.Grab{Search: env.search(), Dispatch: env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: sender}})}

	result, err := grab.SearchAndSend(t.Context(), item.ID, []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, music.GrabAutomatic, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchAndSend: %v", err)
	}
	if result.Sent == nil || result.Sent.CandidateTitle != "Nosi Zada-Devokavur-2001-MP3-320-GROUP" || result.Refused != 1 {
		t.Errorf("sent %+v, refused %d; want the MP3 release after one refusal", result.Sent, result.Refused)
	}
	// Why it was refused is kept, so "found but nothing sent" is never unexplained (2026-09-30).
	if len(result.Refusals) != 1 || !strings.HasPrefix(result.Refusals[0], "Nosi Zada-Devokavur-2001-FLAC-GROUP: ") {
		t.Errorf("Refusals = %q, want the FLAC release named with its reason", result.Refusals)
	}
}

// Section 10.11: a release whose content failed before is refused under any listing, and the
// next best goes instead.
func TestGrab_ContentThatFailedBeforeIsRefusedUnderANewListing(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, losslessFirstRules)
	searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{
			rawItem("guid-flac", "Nosi Zada-Devokavur-2001-FLAC-GROUP"),
			rawItem("guid-mp3", "Nosi Zada-Devokavur-2001-MP3-320-GROUP"),
		}, nil
	}}
	sender := &fakeSabnzbdSender{clientRef: "nzo-1"}
	dispatch := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: sender}})
	failed := []byte(`<nzb xmlns="x"><file><segments><segment bytes="1" number="1">failed@x</segment></segments></file></nzb>`)
	dispatch.Fetch = func(_ context.Context, _ int64, link string) ([]byte, error) {
		if strings.Contains(link, "guid-flac") {
			return failed, nil
		}
		return []byte(`<nzb xmlns="x"><file><segments><segment bytes="1" number="1">fine@x</segment></segments></file></nzb>`), nil
	}
	blocklist := library.NewBlocklistStore(env.library)
	dispatch.Blocklist = &blocklist
	if _, err := blocklist.Create(t.Context(), library.NewBlocklistEntry{
		ContentHash: download.NZBContentHash(failed), Title: "the same upload on another indexer",
		Reason: library.BlocklistDownloadFailed, Source: library.BlocklistSourceAuto, CreatedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}

	grab := music.Grab{Search: env.search(), Dispatch: dispatch}
	result, err := grab.SearchAndSend(t.Context(), item.ID, []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}},
		music.GrabAutomatic, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchAndSend: %v", err)
	}
	if result.Sent == nil || result.Sent.CandidateTitle != "Nosi Zada-Devokavur-2001-MP3-320-GROUP" {
		t.Fatalf("sent %+v, want the MP3 release", result.Sent)
	}
	if want := download.NZBContentHash([]byte(`<segment bytes="1" number="1">fine@x</segment>`)); result.Sent.ContentHash != want {
		t.Errorf("sent content hash %q, want %q recorded for a later failure", result.Sent.ContentHash, want)
	}
}

// ADR-12: an automatic grab never fills a library past its reserve; a person's own grab still goes.
func TestGrab_AnAutomaticGrabLeavesTheReserveAlone(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	root, err := env.settings.CreateRootFolder(t.Context(), "/music", "")
	if err != nil {
		t.Fatalf("CreateRootFolder: %v", err)
	}
	if err := env.settings.AttachRootFolder(t.Context(), settings.CategoryRoot{
		CategoryID: item.CategoryID, RootFolderID: root.ID, Weight: 1, AcceptsNew: true,
	}); err != nil {
		t.Fatalf("AttachRootFolder: %v", err)
	}
	// 100 MB above the reserve; every release below is 500 MB.
	if err := env.settings.SetRootFolderCapacity(t.Context(), root.ID, settings.RootFolderCapacity{
		Writable: true, TotalBytes: 1_000_000_000_000, FreeBytes: settings.DefaultMinFreeBytes + 100_000_000, CheckedAt: 1,
	}); err != nil {
		t.Fatalf("SetRootFolderCapacity: %v", err)
	}
	searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{rawItem("guid-flac", "Nosi Zada-Devokavur-2001-FLAC-GROUP")}, nil
	}}
	sender := &fakeSabnzbdSender{clientRef: "nzo-1"}
	grab := music.Grab{Search: env.search(), Dispatch: env.dispatch([]music.DownloaderConn{
		{ID: 5, Protocol: "usenet", Client: sender, AlwaysSendUser: true},
	})}
	indexers := []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}

	automatic, err := grab.SearchAndSend(t.Context(), item.ID, indexers, music.GrabAutomatic, env.clock.Now())
	if err != nil || automatic.Sent != nil || automatic.NoRoom != 1 {
		t.Fatalf("automatic = sent %v, no room %d, %v; want the release passed over for room", automatic.Sent, automatic.NoRoom, err)
	}
	own, err := grab.SearchAndSend(t.Context(), item.ID, indexers, music.GrabUser, env.clock.Now())
	if err != nil || own.Sent == nil {
		t.Fatalf("own grab = %+v, %v; want it sent: a person's grab is never gated", own, err)
	}
}

// Free space is measured every 6 hours, so what is already downloading is subtracted first: two
// automatic grabs of 500 MB never both go into 700 MB above the reserve (2026-09-30).
func TestGrab_WhatIsAlreadyDownloadingCountsAgainstTheReserve(t *testing.T) {
	env := newSearchTestEnv(t)
	first := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	secondWork := env.createWork(t, "Humovaki", 1997)
	people := library.NewPeople(env.library)
	personID, err := people.ResolvePerson(t.Context(), env.clock.Now(), library.PersonLink{
		Provider: "test", ExternalID: "Nosi Zada", Person: library.PersonIdentity{Name: "Nosi Zada"},
	})
	if err != nil {
		t.Fatalf("ResolvePerson: %v", err)
	}
	if err := people.AddLeadCredit(t.Context(), secondWork, personID, "artist"); err != nil {
		t.Fatalf("AddCredit: %v", err)
	}
	second, err := env.desired.EnsureAlbumItem(t.Context(), library.AlbumRequest{
		WorkID: secondWork, CategoryID: first.CategoryID, ProfileID: first.ProfileID, Monitored: true,
	})
	if err != nil {
		t.Fatalf("EnsureAlbumItem: %v", err)
	}
	root, err := env.settings.CreateRootFolder(t.Context(), "/music", "")
	if err != nil {
		t.Fatalf("CreateRootFolder: %v", err)
	}
	if err := env.settings.AttachRootFolder(t.Context(), settings.CategoryRoot{
		CategoryID: first.CategoryID, RootFolderID: root.ID, Weight: 1, AcceptsNew: true,
	}); err != nil {
		t.Fatalf("AttachRootFolder: %v", err)
	}
	if err := env.settings.SetRootFolderCapacity(t.Context(), root.ID, settings.RootFolderCapacity{
		Writable: true, TotalBytes: 10_000_000_000, FreeBytes: settings.DefaultMinFreeBytes + 700_000_000, CheckedAt: 1,
	}); err != nil {
		t.Fatalf("SetRootFolderCapacity: %v", err)
	}
	searcher := &fakeIndexerSearcher{responses: func(request indexer.SearchRequest) ([]indexer.RawItem, error) {
		if strings.Contains(request.Query, "Humovaki") || request.Extra["album"] == "Humovaki" {
			return []indexer.RawItem{rawItem("guid-second", "Nosi Zada-Humovaki-1997-FLAC-GROUP")}, nil
		}
		return []indexer.RawItem{rawItem("guid-devokavur", "Nosi Zada-Devokavur-2001-FLAC-GROUP")}, nil
	}}
	grab := music.Grab{Search: env.search(), Dispatch: env.dispatch([]music.DownloaderConn{
		{ID: 5, Protocol: "usenet", Client: &fakeSabnzbdSender{clientRef: "nzo-1"}},
	})}
	indexers := []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}

	sent, err := grab.SearchAndSend(t.Context(), first.ID, indexers, music.GrabAutomatic, env.clock.Now())
	if err != nil || sent.Sent == nil {
		t.Fatalf("first grab = %+v, %v; want it sent into 700 MB", sent, err)
	}
	held, err := grab.SearchAndSend(t.Context(), second.ID, indexers, music.GrabAutomatic, env.clock.Now())
	if err != nil || held.Sent != nil || held.NoRoom != 1 {
		t.Fatalf("second grab = sent %v, no room %d, %v; want it passed over: 500 MB is already on its way",
			held.Sent, held.NoRoom, err)
	}
}

// A work its library's maximum rating does not admit is never searched for an automatic grab, but a person may still
// grab it (plan 10-libraries L2).
func TestGrab_HoldsAWorkAboveItsLibrarysRating(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, losslessFirstRules)
	searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{rawItem("guid-flac", "Nosi Zada-Devokavur-2001-FLAC-GROUP")}, nil
	}}
	held := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: &fakeSabnzbdSender{clientRef: "nzo-1"}}})
	var asked []int64
	held.Admits = func(_, age int64) bool {
		asked = append(asked, age)
		return false
	}
	grab := music.Grab{Search: env.search(), Dispatch: held}
	indexers := []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}

	result, err := grab.SearchAndSend(t.Context(), item.ID, indexers, music.GrabAutomatic, env.clock.Now())
	if err != nil {
		t.Fatalf("SearchAndSend: %v", err)
	}
	if !reflect.DeepEqual(result, music.GrabResult{Best: dispatch.Best{AboveRating: true}}) || len(searcher.requests) != 0 {
		t.Fatalf("automatic = %+v after %d searches; want held, nothing searched", result, len(searcher.requests))
	}
	if !reflect.DeepEqual(asked, []int64{-1}) {
		t.Errorf("asked about ages %v, want the unrated album's -1", asked)
	}
	own, err := grab.SearchAndSend(t.Context(), item.ID, indexers, dispatch.GrabUser, env.clock.Now())
	if err != nil || own.Sent == nil {
		t.Fatalf("a person's own grab = %+v, %v; want it sent", own, err)
	}
}

// live_test 40: after a failed grab the next automatic one may not jump far above its size; a person's own grab may.
func TestGrab_AnAutomaticRetryDoesNotJumpFarAboveTheReleaseThatFailed(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	small := rawItem("guid-small", "Nosi Zada-Devokavur-2001-MP3-320-GROUP")
	small.SizeBytes = 100_000_000
	huge := rawItem("guid-huge", "Nosi Zada-Devokavur-2001-FLAC-GROUP")
	huge.SizeBytes = 2_000_000_000
	offered := []indexer.RawItem{small}
	searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) { return offered, nil }}
	sender := &fakeSabnzbdSender{clientRef: "nzo-1"}
	grab := music.Grab{Search: env.search(), Dispatch: env.dispatch([]music.DownloaderConn{
		{ID: 5, Protocol: "usenet", Client: sender, AlwaysSendUser: true},
	})}
	indexers := []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}

	first, err := grab.SearchAndSend(t.Context(), item.ID, indexers, music.GrabAutomatic, env.clock.Now())
	if err != nil || first.Sent == nil {
		t.Fatalf("first grab = %+v, %v; want the small release sent", first, err)
	}
	if err := env.acquisitions.SetState(t.Context(), first.Sent.ID, "FAILED", "incomplete", env.clock.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	offered = []indexer.RawItem{huge}
	retry, err := grab.SearchAndSend(t.Context(), item.ID, indexers, music.GrabAutomatic, env.clock.Now())
	if err != nil || retry.Sent != nil || retry.TooBigAfterFailure != 1 {
		t.Fatalf("retry = sent %v, too big %d, %v; want the huge release passed over", retry.Sent, retry.TooBigAfterFailure, err)
	}
	sender.clientRef = "nzo-2"
	own, err := grab.SearchAndSend(t.Context(), item.ID, indexers, music.GrabUser, env.clock.Now())
	if err != nil || own.Sent == nil {
		t.Fatalf("own grab = %+v, %v; want it sent", own, err)
	}
}

// What decides whether an album is searched again lives in library.db: emptying statistics.db after a send changes
// nothing (revision 2, D7's invariant).
func TestGrab_AlreadyInFlightSurvivesStatisticsEmptied(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, losslessFirstRules)
	searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{rawItem("guid-flac", "Nosi Zada-Devokavur-2001-FLAC-GROUP")}, nil
	}}
	grab := music.Grab{Search: env.search(), Dispatch: env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: &fakeSabnzbdSender{clientRef: "nzo-1"}}})}
	indexers := []music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}
	if first, err := grab.SearchAndSend(t.Context(), item.ID, indexers, music.GrabAutomatic, env.clock.Now()); err != nil || first.Sent == nil {
		t.Fatalf("first = %+v, %v; want a send", first, err)
	}
	for _, table := range []string{"candidate_decision", "candidate", "decision_rollup", "history", "stat_rollup"} {
		if _, err := env.statistics.WriteDB().ExecContext(t.Context(), "DELETE FROM "+table); err != nil {
			t.Fatalf("empty %s: %v", table, err)
		}
	}
	calls := len(searcher.requests)
	second, err := grab.SearchAndSend(t.Context(), item.ID, indexers, music.GrabAutomatic, env.clock.Now())
	if err != nil || !second.AlreadyInFlight || len(searcher.requests) != calls {
		t.Errorf("second = %+v, %v after %d more indexer calls; want AlreadyInFlight and no search", second, err, len(searcher.requests)-calls)
	}
}

// A dead link (404), an HTML page and a timeout each leave the item with its next release instead of stuck on the best one.
func TestGrab_PassesOverAReleaseTheIndexerDoesNotHandOver(t *testing.T) {
	for _, test := range []struct {
		name          string
		first         func() ([]byte, error)
		wantSent      bool
		wantBlocklist bool
	}{
		{"a 404 is gone for a day", func() ([]byte, error) { return nil, &httpx.StatusError{Status: http.StatusNotFound} }, true, true},
		{"an HTML page is not a release", func() ([]byte, error) { return []byte("<html>sign in</html>"), nil }, true, false},
		{"a timeout leaves it a candidate", func() ([]byte, error) { return nil, errors.New("timeout") }, true, false},
		{"an item-gone answer blocks it", func() ([]byte, error) {
			return []byte(`<?xml version="1.0"?><error code="300" description="no such item"/>`), nil
		}, true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			env := newSearchTestEnv(t)
			item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, losslessFirstRules)
			searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
				return []indexer.RawItem{
					rawItem("guid-flac", "Nosi Zada-Devokavur-2001-FLAC-GROUP"),
					rawItem("guid-mp3", "Nosi Zada-Devokavur-2001-MP3-320-GROUP"),
				}, nil
			}}
			sender := &fakeSabnzbdSender{clientRef: "nzo-1"}
			dispatch := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: sender}})
			dispatch.Fetch = func(_ context.Context, _ int64, link string) ([]byte, error) {
				if strings.Contains(link, "guid-flac") {
					return test.first()
				}
				return clienttest.NZB(), nil
			}
			blocklist := library.NewBlocklistStore(env.library)
			dispatch.Blocklist = &blocklist

			result, err := music.Grab{Search: env.search(), Dispatch: dispatch}.SearchAndSend(t.Context(), item.ID,
				[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, music.GrabAutomatic, env.clock.Now())
			if err != nil {
				t.Fatalf("SearchAndSend: %v", err)
			}
			if (result.Sent != nil) != test.wantSent || (result.Sent != nil && result.Sent.CandidateTitle != "Nosi Zada-Devokavur-2001-MP3-320-GROUP") {
				t.Errorf("sent %+v, want the MP3 release", result.Sent)
			}
			indexerID := int64(1)
			blocked, err := blocklist.IsBlocked(t.Context(), &indexerID, "guid-flac", "", env.clock.Now().Unix())
			if err != nil || blocked != test.wantBlocklist {
				t.Errorf("blocklisted = %v (%v), want %v", blocked, err, test.wantBlocklist)
			}
			if test.wantBlocklist {
				entries, err := blocklist.List(t.Context(), 0, 10)
				if err != nil || len(entries) != 1 || entries[0].Reason != library.BlocklistGoneAtIndexer {
					t.Errorf("blocklist = %+v (%v), want one GONE_AT_INDEXER entry", entries, err)
				}
			}
		})
	}
}

// Nothing fetchable at all is still reported as a failure, so the hunt backs off as before.
func TestGrab_EveryReleaseFailingToFetchIsStillAnError(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, losslessFirstRules)
	searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{rawItem("guid-flac", "Nosi Zada-Devokavur-2001-FLAC-GROUP"), rawItem("guid-mp3", "Nosi Zada-Devokavur-2001-MP3-320-GROUP")}, nil
	}}
	sender := &fakeSabnzbdSender{clientRef: "nzo-1"}
	dispatch := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: sender}})
	dispatch.Fetch = func(context.Context, int64, string) ([]byte, error) { return nil, errors.New("timeout") }

	_, err := music.Grab{Search: env.search(), Dispatch: dispatch}.SearchAndSend(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, music.GrabAutomatic, env.clock.Now())
	if !errors.Is(err, music.ErrReleaseFetchFailed) || len(sender.requests) != 0 {
		t.Errorf("err = %v, sent %d; want ErrReleaseFetchFailed and nothing sent", err, len(sender.requests))
	}
}

// An indexer that refuses the account answers every fetch the same way, so one refusal ends its releases for the turn (IDX-9).
func TestGrab_ARefusedAccountSkipsTheIndexersOtherReleases(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, losslessFirstRules)
	searcher := &fakeIndexerSearcher{responses: func(indexer.SearchRequest) ([]indexer.RawItem, error) {
		return []indexer.RawItem{
			rawItem("guid-flac", "Nosi Zada-Devokavur-2001-FLAC-GROUP"),
			rawItem("guid-mp3", "Nosi Zada-Devokavur-2001-MP3-320-GROUP"),
		}, nil
	}}
	sender := &fakeSabnzbdSender{clientRef: "nzo-1"}
	dispatch := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: sender}})
	var fetched []string
	dispatch.Fetch = func(_ context.Context, _ int64, link string) ([]byte, error) {
		fetched = append(fetched, link)
		return []byte(`<?xml version="1.0"?><error code="100" description="Incorrect user credentials"/>`), nil
	}

	_, err := music.Grab{Search: env.search(), Dispatch: dispatch}.SearchAndSend(t.Context(), item.ID,
		[]music.IndexerConn{{ID: 1, Impl: "newznab", Client: searcher}}, music.GrabAutomatic, env.clock.Now())
	if !errors.Is(err, music.ErrReleaseFetchFailed) || len(fetched) != 1 || len(sender.requests) != 0 {
		t.Errorf("err = %v after %d fetches, sent %d; want one fetch, the failure reported and nothing sent", err, len(fetched), len(sender.requests))
	}
}

// Section 9.2: an automatic grab of a complete album waits while its files are new or it was imported often; a person's
// own grab does not (B3).
func TestGrab_AnUpgradeWaitsForTheHysteresis(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	if err := env.desired.SetAlbumState(t.Context(), item.ID, music.ItemStateUpgradable, 1); err != nil {
		t.Fatal(err)
	}
	now := env.clock.Now()
	exec := func(query string, args ...any) {
		t.Helper()
		if err := env.library.Write(t.Context(), store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, query, args...)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO work_arrival (work_id, arrived_at) VALUES (?, ?)", item.WorkID, now.Add(-2*time.Hour).Unix())
	sender := &fakeSabnzbdSender{clientRef: "nzo-1"}
	var minAge time.Duration
	var perWindow int64
	held := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: sender}})
	held.Upgrades = func(int64) (time.Duration, int64, time.Duration) { return minAge, perWindow, 7 * 24 * time.Hour }
	automatic := dispatch.Automatic{Dispatch: held, Name: "music"}
	send := func(origin dispatch.GrabOrigin) bool {
		t.Helper()
		best, err := automatic.Send(t.Context(), item.ID, nil, origin, now)
		if err != nil {
			t.Fatal(err)
		}
		return best.UpgradeHeld
	}
	for name, test := range map[string]struct {
		minAge    time.Duration
		perWindow int64
		origin    dispatch.GrabOrigin
		want      bool
	}{
		"a file too new":      {3 * time.Hour, 0, dispatch.GrabRSS, true},
		"a file old enough":   {time.Hour, 0, dispatch.GrabRSS, false},
		"a person's own grab": {3 * time.Hour, 0, dispatch.GrabUser, false},
		"under the window":    {0, 1, dispatch.GrabAutomatic, false},
	} {
		minAge, perWindow = test.minAge, test.perWindow
		if got := send(test.origin); got != test.want {
			t.Errorf("%s: held %v, want %v", name, got, test.want)
		}
	}
	exec("INSERT INTO acquisition (desired_item_id, downloader_id, download_client_ref, protocol, state, created_at, updated_at) VALUES (?, 5, 'nzo-0', 'usenet', 'IMPORTED', ?, ?)",
		item.ID, now.Unix(), now.Add(-time.Hour).Unix())
	minAge, perWindow = 0, 1
	if !send(dispatch.GrabAutomatic) {
		t.Error("an album at its limit of imports was not held")
	}
	if err := env.desired.SetAlbumState(t.Context(), item.ID, "MISSING", 0); err != nil {
		t.Fatal(err)
	}
	if send(dispatch.GrabAutomatic) {
		t.Error("a missing album was held as an upgrade")
	}
}
