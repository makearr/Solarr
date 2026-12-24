package acquire

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
)

// A torrent ranked best with no torrent client cannot be sent: it is marked and listed after
// every sendable release, each group keeping its best-first order (2026-09-30).
func TestSendableFirst_ListsWhatNoClientTakesLast(t *testing.T) {
	search := CandidateSearch{Dispatch: dispatch.Dispatch{
		Downloaders: func(context.Context) ([]dispatch.DownloaderConn, error) {
			return []dispatch.DownloaderConn{{ID: 1, Protocol: "usenet"}}, nil
		},
	}}
	views := []apiserver.CandidateDecision{
		{ID: 1, Protocol: "torrent"}, {ID: 2, Protocol: "usenet"}, {ID: 3, Protocol: "torrent"}, {ID: 4, Protocol: "usenet"},
	}

	got := search.sendableFirst(t.Context(), views)
	want := []apiserver.CandidateDecision{
		{ID: 2, Protocol: "usenet"}, {ID: 4, Protocol: "usenet"},
		{ID: 1, Protocol: "torrent", NoClient: true}, {ID: 3, Protocol: "torrent", NoClient: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sendableFirst = %+v, want %+v", got, want)
	}
}

// A release both a season and an episode query return is listed once, the best-ranked decision kept (2026-11-04).
func TestDistinctReleases_KeepsTheFirstDecisionOfEachRelease(t *testing.T) {
	detail := func(decisionID, indexerID int64, guid string) library.DecisionDetail {
		return library.DecisionDetail{
			Decision:         library.Decision{ID: decisionID},
			ReleaseCandidate: library.ReleaseCandidate{IndexerID: indexerID, GUID: guid},
		}
	}
	got := distinctReleases([]library.DecisionDetail{detail(1, 1, "a"), detail(2, 1, "a"), detail(3, 2, "a"), detail(4, 1, "b")})
	var ids []int64
	for _, kept := range got {
		ids = append(ids, kept.Decision.ID)
	}
	if want := []int64{1, 3, 4}; !reflect.DeepEqual(ids, want) {
		t.Errorf("kept decisions = %v, want %v", ids, want)
	}
}

// One season's failure does not end the search of the others; with no indexer there is nothing to go on for.
func TestGrabGroups_GoesOnAfterAFailureAndStopsWithoutIndexers(t *testing.T) {
	refused, sent := errors.New("refused"), &apiserver.Acquisition{ID: 7}
	for name, test := range map[string]struct {
		answers map[string]error
		sentIn  string
		asked   []string
		want    error
	}{
		"a later season is sent":     {map[string]error{"1": refused}, "3", []string{"1", "2", "3"}, nil},
		"nothing sent says why":      {map[string]error{"2": refused}, "", []string{"1", "2", "3"}, refused},
		"no indexer ends the search": {map[string]error{"1": apiserver.ErrNoIndexersConfigured}, "", []string{"1"}, apiserver.ErrNoIndexersConfigured},
	} {
		var asked []string
		got, err := grabGroups(t.Context(), []string{"1", "2", "3"}, func(group string) (apiserver.GrabResult, error) {
			asked = append(asked, group)
			if group == test.sentIn {
				return apiserver.GrabResult{Sent: sent}, nil
			}
			return apiserver.GrabResult{}, test.answers[group]
		})
		if !errors.Is(err, test.want) || !reflect.DeepEqual(asked, test.asked) || (got.Sent != nil) != (test.sentIn != "") {
			t.Errorf("%s: asked %v, sent %v, err %v", name, asked, got.Sent, err)
		}
	}
}

func TestTranslateDispatchError_SaysWhatARefusedFileListHeld(t *testing.T) {
	for code, program := range map[string]bool{dispatch.PayloadExecutable: true, "payload_not_lossless": false} {
		err := translateDispatchError(fmt.Errorf("send: %w", &dispatch.PayloadRefusal{Code: code, File: "a.bin"}))
		var refused *apiserver.PayloadRefusedError
		if !errors.As(err, &refused) || *refused != (apiserver.PayloadRefusedError{Program: program, File: "a.bin"}) {
			t.Errorf("%s: %v", code, err)
		}
	}
}
