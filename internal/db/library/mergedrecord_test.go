package library_test

import (
	"context"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// A merged record known to a source the kept work never had is still only added to it.
func TestSeriesUpsert_AMergedRecordOfAnotherSourceOnlyAdds(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	identity := library.NewIdentity(opened)
	upsert := func(write library.SeriesWrite) int64 {
		result, err := series.Upsert(t.Context(), seriesAt, write)
		if err != nil {
			t.Fatalf("Upsert: %v", err)
		}
		return result.WorkID
	}
	first := shopRecord("a1", "Invented Pictures", "Short.", "Drama")
	second := shopRecord("b1", "Other House", "A longer account.", "Drama")
	second.IDs = []library.ExternalIDWrite{{Provider: "market", ExternalID: "m7"}}
	second.Work.CanonicalTitle, second.Work.SortTitle = "The Invented Harbour II", "invented harbour ii"
	keep, drop := upsert(first), upsert(second)
	if _, err := identity.MergeWork(t.Context(), drop, keep); err != nil {
		t.Fatalf("merge: %v", err)
	}
	second.Force = true
	for range 2 {
		if into := upsert(second); into != keep {
			t.Fatalf("the merged record went to work %d, want %d", into, keep)
		}
	}
	if got := texts(t, opened, `SELECT canonical_title FROM work WHERE id = ?`, keep); got != "The Invented Harbour" {
		t.Errorf("title = %q, want the kept work's", got)
	}
	if got := texts(t, opened, `SELECT provider || ' ' || confidence FROM work_external_id WHERE work_id = ? ORDER BY provider`, keep); got != "market 0.5 | shop 1.0" {
		t.Errorf("ids = %q", got)
	}
}

// After a merge the kept work's own record is the one that is read again, whatever sorts first.
func TestMergeWork_TheKeptRecordIsTheOneReadAgain(t *testing.T) {
	opened, _ := newLibrary(t)
	identity := library.NewIdentity(opened)
	keep := createWork(t, opened, "music", "Humovaki")
	drop := createWork(t, opened, "music", "Humovaki (other listing)")
	for workID, externalID := range map[int64]string{keep.ID: "rg-own", drop.ID: "rg-a-merged"} {
		write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
			return q.LinkWorkExternalID(ctx, librarydb.LinkWorkExternalIDParams{
				Provider: "musicbrainz:release-group", ExternalID: externalID, WorkID: workID, Confidence: 1, FirstSeenAt: 1,
			})
		})
	}
	if _, err := identity.MergeWork(t.Context(), drop.ID, keep.ID); err != nil {
		t.Fatalf("merge: %v", err)
	}
	own, _, err := identity.WorkExternalID(t.Context(), keep.ID, "musicbrainz:release-group")
	if err != nil || own != "rg-own" {
		t.Errorf("WorkExternalID = %q (%v), want rg-own", own, err)
	}
	ids, err := identity.ExternalIDsOf(t.Context(), keep.ID)
	if err != nil || ids["musicbrainz:release-group"] != "rg-own" {
		t.Errorf("ExternalIDsOf = %v (%v), want rg-own", ids, err)
	}
	unenriched, err := identity.UnenrichedWorks(t.Context(), 0, 10)
	if err != nil || len(unenriched) != 1 || unenriched[0].ReleaseGroupMBID != "rg-own" {
		t.Errorf("UnenrichedWorks = %+v (%v), want rg-own", unenriched, err)
	}
	artless, err := library.NewArtworks(opened).NeedingReleaseGroupArtwork(t.Context(), library.ArtworkAsk{Source: "caa", MissedSince: time.Unix(0, 0).Unix()}, 0, 10)
	if err != nil || len(artless) != 1 || artless[0].MBID != "rg-own" {
		t.Errorf("artwork = %+v (%v), want rg-own", artless, err)
	}
}
