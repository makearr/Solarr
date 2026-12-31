package music_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/clienttest"
	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/platform/keyedlock"
)

// fakeSabnzbdSender answers a canned client ref (or error) to every Add, recording what it was
// asked to send; the rest of download.Client is not needed here.
type fakeSabnzbdSender struct {
	download.Client
	clientRef string
	// refs are answered in turn before clientRef, for a test that sends several releases.
	refs     []string
	err      error
	refuse   map[string]bool
	mu       sync.Mutex
	requests []download.AddRequest
	removed  []string
	// afterAdd runs once the client has accepted a release: another sender winning the race, in a test.
	afterAdd func()
}

func (f *fakeSabnzbdSender) Remove(_ context.Context, clientRef string, _ bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, clientRef)
	return nil
}

func (f *fakeSabnzbdSender) Add(_ context.Context, request download.AddRequest) (string, error) {
	f.mu.Lock()
	f.requests = append(f.requests, request)
	f.mu.Unlock()
	if f.afterAdd != nil {
		f.afterAdd()
	}
	if f.refuse[request.Name] {
		return "", fmt.Errorf("fake: %w", download.ErrRefused)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.refs) > 0 {
		ref := f.refs[0]
		f.refs = f.refs[1:]
		return ref, f.err
	}
	return f.clientRef, f.err
}

func (env *searchTestEnv) dispatch(downloaders []music.DownloaderConn) music.Dispatch {
	return music.Dispatch{
		Candidates: env.candidates, Acquisitions: env.acquisitions, Desired: env.desired,
		Downloaders: func(context.Context) ([]music.DownloaderConn, error) {
			return downloaders, nil
		},
		Fetch: func(context.Context, int64, string) ([]byte, error) {
			return clienttest.NZB(), nil
		},
	}
}

// recordDecision persists a candidate and a decision against itemID directly
// -- Dispatch tests care about what happens after a decision exists, not
// about how SearchItem produced it.
func (env *searchTestEnv) recordDecision(t *testing.T, itemID int64, outcome string) library.DecisionDetail {
	t.Helper()
	candidate, err := env.candidates.Upsert(t.Context(), library.NewReleaseCandidate{
		IndexerID: 1, GUID: "guid-dispatch", Title: "Nosi Zada-Devokavur-2001-FLAC-GROUP",
		Protocol: "usenet", DownloadURL: "https://indexer.example/nzb/1", Source: "search",
		FirstSeenAt: env.clock.Now().Unix(), ExpiresAt: env.clock.Now().Unix() + 1_000_000,
	})
	if err != nil {
		t.Fatalf("Upsert candidate: %v", err)
	}
	decision, err := env.candidates.RecordDecision(t.Context(), library.NewDecision{
		CandidateID: candidate.ID, DesiredItemID: itemID, Outcome: outcome, Score: 10,
		ComponentsJSON: "[]", RejectionsJSON: "[]", DeferralsJSON: "[]",
		DecidedAt: env.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatalf("RecordDecision: %v", err)
	}
	return library.DecisionDetail{Decision: decision, ReleaseCandidate: candidate}
}

func TestDispatch_SendCreatesAQueuedAcquisition(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	detail := env.recordDecision(t, item.ID, "ACCEPT")
	sender := &fakeSabnzbdSender{clientRef: "nzo-123"}

	acquisition, err := env.dispatch([]music.DownloaderConn{
		{ID: 5, Protocol: "usenet", Client: sender, Category: "music"},
	}).Send(t.Context(), item.ID, detail.Decision.ID, nil, env.clock.Now())
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if acquisition.State != "QUEUED" || acquisition.DownloadClientRef != "nzo-123" {
		t.Errorf("acquisition = %+v, want state=QUEUED download_client_ref=nzo-123", acquisition)
	}
	if acquisition.DownloaderID != 5 {
		t.Errorf("DownloaderID = %d, want 5", acquisition.DownloaderID)
	}
	// The NZB is fetched from the listing indexer and sent under the release's own name.
	want := []download.AddRequest{{
		Name: "Nosi Zada-Devokavur-2001-FLAC-GROUP", File: clienttest.NZB(),
		Category: "music",
	}}
	if !reflect.DeepEqual(sender.requests, want) {
		t.Errorf("sender.requests = %+v, want %+v", sender.requests, want)
	}
}

// A grab is history: M1's acceptance test wants a "grabbed" entry for the album.
func TestDispatch_RecordsTheGrab(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	detail := env.recordDecision(t, item.ID, "ACCEPT")
	dispatch := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: &fakeSabnzbdSender{clientRef: "nzo-1"}}})
	var recorded []string
	dispatch.History = func(_ context.Context, kind download.HistoryKind, acquisition library.Acquisition, _ string) {
		recorded = append(recorded, fmt.Sprintf("%s %s", kind, acquisition.DownloadClientRef))
	}

	if _, err := dispatch.Send(t.Context(), item.ID, detail.Decision.ID, nil, env.clock.Now()); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if want := []string{"download.grabbed nzo-1"}; !reflect.DeepEqual(recorded, want) {
		t.Errorf("history = %q, want %q", recorded, want)
	}
}

// Two senders for one item (a hunt and a click) must not both put the release in the client.
func TestDispatch_TwoSendersOfOneItemSendOnce(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	detail := env.recordDecision(t, item.ID, "ACCEPT")
	sender := &fakeSabnzbdSender{clientRef: "nzo-1"}
	dispatch := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: sender}})
	dispatch.Locks = &keyedlock.Locks{}

	var wait sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, errs[i] = dispatch.Send(t.Context(), item.ID, detail.Decision.ID, nil, env.clock.Now())
		}()
	}
	wait.Wait()
	sent := 0
	for _, err := range errs {
		if err == nil {
			sent++
		} else if !errors.Is(err, library.ErrAcquisitionAlreadyInFlight) {
			t.Errorf("err = %v, want nil or already in flight", err)
		}
	}
	if sent != 1 || len(sender.requests) != 1 {
		t.Errorf("%d sends succeeded and the client was asked %d times, want exactly one", sent, len(sender.requests))
	}
}

// A release the client accepted but no row records would never be followed: it is taken back out.
func TestDispatch_ARowThatCannotBeRecordedTakesTheReleaseBackOutOfTheClient(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	detail := env.recordDecision(t, item.ID, "ACCEPT")
	sender := &fakeSabnzbdSender{clientRef: "nzo-late"}
	// Another sender records its own download between this one's check and its row.
	sender.afterAdd = func() {
		itemID := item.ID
		if _, err := env.acquisitions.Create(t.Context(), library.NewAcquisition{
			DesiredItemID: &itemID, DownloaderID: 5, DownloadClientRef: "nzo-other", Protocol: "usenet", State: "QUEUED",
			CreatedAt: env.clock.Now().Unix(), UpdatedAt: env.clock.Now().Unix(),
		}); err != nil {
			t.Error(err)
		}
	}

	_, err := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: sender}}).
		Send(t.Context(), item.ID, detail.Decision.ID, nil, env.clock.Now())
	if err == nil {
		t.Fatal("Send succeeded, want the failed row to be reported")
	}
	if want := []string{"nzo-late"}; !reflect.DeepEqual(sender.removed, want) {
		t.Errorf("removed %v, want %v", sender.removed, want)
	}
}

// A busy item (many RSS rounds) has more decisions than one listing holds; any of them can still be sent.
func TestDispatch_SendsADecisionPastTheNewestHundred(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	var last library.DecisionDetail
	for range 101 {
		last = env.recordDecision(t, item.ID, "ACCEPT")
	}
	sender := &fakeSabnzbdSender{clientRef: "nzo-1"}

	acquisition, err := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: sender}}).
		Send(t.Context(), item.ID, last.Decision.ID, nil, env.clock.Now())
	if err != nil || acquisition.DownloadClientRef != "nzo-1" {
		t.Errorf("Send = %+v, %v; want the 101st decision found and sent", acquisition, err)
	}
}

func TestDispatch_RefusesANonAcceptDecision(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	detail := env.recordDecision(t, item.ID, "REJECT")
	sender := &fakeSabnzbdSender{clientRef: "nzo-123"}

	_, err := env.dispatch([]music.DownloaderConn{
		{ID: 5, Protocol: "usenet", Client: sender},
	}).Send(t.Context(), item.ID, detail.Decision.ID, nil, env.clock.Now())
	if !errors.Is(err, music.ErrDecisionNotAccepted) {
		t.Errorf("err = %v, want ErrDecisionNotAccepted", err)
	}
	if len(sender.requests) != 0 {
		t.Error("Add was called for a REJECTed decision -- it must never be")
	}
}

func TestDispatch_SendAnywaySendsARefusedDecision(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	detail := env.recordDecision(t, item.ID, "REJECT")
	sender := &fakeSabnzbdSender{clientRef: "nzo-123"}

	acquisition, err := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: sender}}).
		SendAnyway(t.Context(), item.ID, detail.Decision.ID, nil, env.clock.Now())
	if err != nil || acquisition.DownloadClientRef != "nzo-123" || len(sender.requests) != 1 {
		t.Errorf("SendAnyway = %+v, %v, %d sent; want the refused release sent once", acquisition, err, len(sender.requests))
	}
}

func TestDispatch_RefusesWhenNoDownloaderMatchesTheProtocol(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	detail := env.recordDecision(t, item.ID, "ACCEPT")

	_, err := env.dispatch([]music.DownloaderConn{
		{ID: 5, Protocol: "torrent", Client: &fakeSabnzbdSender{}},
	}).Send(t.Context(), item.ID, detail.Decision.ID, nil, env.clock.Now())
	if !errors.Is(err, music.ErrNoDownloaderForProtocol) {
		t.Errorf("err = %v, want ErrNoDownloaderForProtocol", err)
	}
}

func TestDispatch_RefusesAnUnknownDecisionID(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	env.recordDecision(t, item.ID, "ACCEPT")

	_, err := env.dispatch([]music.DownloaderConn{
		{ID: 5, Protocol: "usenet", Client: &fakeSabnzbdSender{}},
	}).Send(t.Context(), item.ID, 999_999, nil, env.clock.Now())
	if !errors.Is(err, music.ErrDecisionNotFound) {
		t.Errorf("err = %v, want ErrDecisionNotFound", err)
	}
}

func TestDispatch_RefusesASecondSendWhileTheFirstIsInFlight(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	first := env.recordDecision(t, item.ID, "ACCEPT")
	second := env.recordDecision(t, item.ID, "ACCEPT")

	dispatch := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: &fakeSabnzbdSender{clientRef: "nzo-1"}}})
	if _, err := dispatch.Send(t.Context(), item.ID, first.Decision.ID, nil, env.clock.Now()); err != nil {
		t.Fatalf("first Send: %v", err)
	}

	_, err := dispatch.Send(t.Context(), item.ID, second.Decision.ID, nil, env.clock.Now())
	if !errors.Is(err, library.ErrAcquisitionAlreadyInFlight) {
		t.Errorf("err = %v, want ErrAcquisitionAlreadyInFlight", err)
	}
}

func TestDispatch_DoesNotRecordAnAcquisitionWhenAddFails(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	detail := env.recordDecision(t, item.ID, "ACCEPT")
	sender := &fakeSabnzbdSender{err: errors.New("connection refused")}

	_, err := env.dispatch([]music.DownloaderConn{
		{ID: 5, Protocol: "usenet", Client: sender},
	}).Send(t.Context(), item.ID, detail.Decision.ID, nil, env.clock.Now())
	if err == nil {
		t.Fatal("Send succeeded despite Add failing")
	}

	active, err := env.acquisitions.ListActive(t.Context())
	if err != nil {
		t.Fatalf("ListActive: %v", err)
	}
	if len(active) != 0 {
		t.Errorf("active acquisitions = %+v, want none recorded when the client refused the job", active)
	}
}

// An NZB that cannot be fetched is never sent, and nothing is recorded as acquired.
func TestDispatch_SendsNothingWhenTheReleaseCannotBeFetched(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	detail := env.recordDecision(t, item.ID, "ACCEPT")
	sender := &fakeSabnzbdSender{clientRef: "nzo-123"}
	dispatch := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: sender}})
	dispatch.Fetch = func(context.Context, int64, string) ([]byte, error) { return nil, errors.New("410 gone") }

	if _, err := dispatch.Send(t.Context(), item.ID, detail.Decision.ID, nil, env.clock.Now()); err == nil {
		t.Fatal("Send succeeded without the release file")
	}
	active, err := env.acquisitions.ListActive(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(sender.requests) != 0 || len(active) != 0 {
		t.Errorf("sent %d, recorded %d; want nothing sent and nothing recorded", len(sender.requests), len(active))
	}
}

// A second send while the first download is on its way never reaches the client.
func TestDispatch_ASecondSendNeverReachesTheClient(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	detail := env.recordDecision(t, item.ID, "ACCEPT")
	sender := &fakeSabnzbdSender{clientRef: "nzo-1"}
	dispatch := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: sender}})

	if _, err := dispatch.Send(t.Context(), item.ID, detail.Decision.ID, nil, env.clock.Now()); err != nil {
		t.Fatalf("first Send: %v", err)
	}
	if _, err := dispatch.Send(t.Context(), item.ID, detail.Decision.ID, nil, env.clock.Now()); !errors.Is(err, library.ErrAcquisitionAlreadyInFlight) {
		t.Errorf("second Send = %v, want ErrAcquisitionAlreadyInFlight", err)
	}
	if len(sender.requests) != 1 {
		t.Errorf("client received %d releases, want 1", len(sender.requests))
	}
}

// decide records one decision for a release called title, best first when recorded first.
func (env *searchTestEnv) decide(t *testing.T, itemID int64, title, outcome string) library.DecisionDetail {
	t.Helper()
	candidate, err := env.candidates.Upsert(t.Context(), library.NewReleaseCandidate{
		IndexerID: 1, GUID: "guid-" + title, Title: title, Protocol: "usenet", DownloadURL: "https://indexer.example/nzb/" + title,
		Source: "search", FirstSeenAt: env.clock.Now().Unix(), ExpiresAt: env.clock.Now().Unix() + 1_000_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	decision, err := env.candidates.RecordDecision(t.Context(), library.NewDecision{
		CandidateID: candidate.ID, DesiredItemID: itemID, Outcome: outcome, Score: 10,
		ComponentsJSON: "[]", RejectionsJSON: "[]", DeferralsJSON: "[]", DecidedAt: env.clock.Now().Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return library.DecisionDetail{Decision: decision, ReleaseCandidate: candidate}
}

// SRCH-5: an item that is a set may have several downloads on their way when their parts do not overlap; a pack of
// every part ends the turn.
func TestSendBest_SendsEachReleaseOfPartsNothingSentHolds(t *testing.T) {
	partsByTitle := map[string][]string{"ep3": {"e3"}, "ep4": {"e4"}, "ep4-again": {"e4"}, "pack": {"e3", "e4"}}
	for name, tc := range map[string]struct {
		decisions []string
		want      []string
	}{
		"episodes when the pack is not accepted": {[]string{"ep3", "ep4", "ep4-again"}, []string{"ep3", "ep4"}},
		"the pack alone when it ranks first":     {[]string{"pack", "ep3", "ep4"}, []string{"pack"}},
	} {
		t.Run(name, func(t *testing.T) {
			env := newSearchTestEnv(t)
			item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
			sender := &fakeSabnzbdSender{refs: []string{"nzo-1", "nzo-2", "nzo-3"}}
			dispatcher := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: sender}})
			dispatcher.PartsOf = func(_ context.Context, _ int64, release library.ReleaseCandidate) []string {
				return partsByTitle[release.Title]
			}
			var decisions []library.DecisionDetail
			for _, title := range tc.decisions {
				decisions = append(decisions, env.decide(t, item.ID, title, "ACCEPT"))
			}
			if _, err := dispatcher.SendBest(t.Context(), item.ID, decisions, dispatch.Headroom{}, music.GrabAutomatic, env.clock.Now()); err != nil {
				t.Fatal(err)
			}
			var sent []string
			for _, request := range sender.requests {
				sent = append(sent, request.Name)
			}
			if !reflect.DeepEqual(sent, tc.want) {
				t.Errorf("sent %v, want %v", sent, tc.want)
			}
		})
	}
}

// A release whose numbers fit two episodes is sent as the one a person says it is, and never as one it was not read as.
func TestDispatch_SendTakesTheChosenReading(t *testing.T) {
	env := newSearchTestEnv(t)
	item := env.createSearchableWork(t, "Nosi Zada", "Devokavur", 2001, alwaysAcceptRules)
	listed := env.recordDecision(t, item.ID, "REJECT")
	ambiguous, err := env.candidates.RecordDecision(t.Context(), library.NewDecision{
		CandidateID: listed.ReleaseCandidate.ID, DesiredItemID: item.ID, Outcome: "REJECT", ComponentsJSON: "[]", DeferralsJSON: "[]",
		RejectionsJSON: `[{"Rule":"ambiguous_numbering","Choices":[{"Label":"one","Parts":["s01:e01"]},{"Label":"three","Parts":["s01:e03"]}]}]`,
		DecidedAt:      env.clock.Now().Unix() + 1,
	})
	if err != nil {
		t.Fatalf("RecordDecision: %v", err)
	}
	sending := env.dispatch([]music.DownloaderConn{{ID: 5, Protocol: "usenet", Client: &fakeSabnzbdSender{clientRef: "nzo-1"}}})
	if _, err := sending.Send(t.Context(), item.ID, ambiguous.ID, []string{"s01:e02"}, env.clock.Now()); !errors.Is(err, dispatch.ErrNoSuchChoice) {
		t.Fatalf("parts nobody offered: err = %v, want ErrNoSuchChoice", err)
	}
	acquisition, err := sending.Send(t.Context(), item.ID, ambiguous.ID, []string{"s01:e03"}, env.clock.Now())
	if err != nil || !reflect.DeepEqual(acquisition.Parts, []string{"s01:e03"}) {
		t.Errorf("sent parts %v, %v; want the chosen one", acquisition.Parts, err)
	}
}
