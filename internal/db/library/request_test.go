package library_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/platform/clock"
)

func createRequest(t *testing.T, opened *store.Store, userID int64, mediaType string) librarydb.Request {
	t.Helper()
	var row librarydb.Request
	write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
		created, err := q.CreateRequest(ctx, librarydb.CreateRequestParams{
			UserID: userID, MediaType: mediaType, State: "PENDING", CreatedAt: 1,
		})
		row = created
		return err
	})
	return row
}

func TestRequest_CreateAndGet(t *testing.T) {
	opened, queries := newLibrary(t)
	created := createRequest(t, opened, 7, "movie")

	found, err := queries.GetRequest(t.Context(), created.ID)
	if err != nil {
		t.Fatalf("GetRequest: %v", err)
	}
	if found.UserID != 7 || found.State != "PENDING" {
		t.Errorf("got %+v, want user 7, state PENDING", found)
	}
}

// A race between two admins, or a retried decision, must not silently overwrite
// who decided a request and when -- the second attempt has to report that nothing
// changed.
func TestRequest_CannotBeDecidedTwice(t *testing.T) {
	opened, queries := newLibrary(t)
	req := createRequest(t, opened, 1, "movie")

	decide := func(by int64) int64 {
		t.Helper()
		var rows int64
		write(t, opened, func(ctx context.Context, q *librarydb.Queries) error {
			count, err := q.DecideRequest(ctx, librarydb.DecideRequestParams{
				State: "APPROVED", DecidedBy: sql.NullInt64{Int64: by, Valid: true},
				DecidedAt: sql.NullInt64{Int64: 2, Valid: true}, ID: req.ID,
			})
			rows = count
			return err
		})
		return rows
	}

	if got := decide(9); got != 1 {
		t.Fatalf("first decision affected %d rows, want 1", got)
	}
	if got := decide(10); got != 0 {
		t.Fatalf("second decision affected %d rows, want 0: it must not be able to re-decide", got)
	}

	found, err := queries.GetRequest(t.Context(), req.ID)
	if err != nil {
		t.Fatalf("GetRequest: %v", err)
	}
	if found.DecidedBy.Int64 != 9 {
		t.Errorf("decided_by = %d, want 9: the second, no-op decision must not have overwritten it", found.DecidedBy.Int64)
	}
}

// Requests lists newest first with a cursor, filters by user and state, and decides a request once.
func TestRequests_FileListAndDecideOnce(t *testing.T) {
	opened, _ := newLibrary(t)
	requests := library.NewRequests(opened, clock.NewFakeAtEpoch())
	var ids []int64
	for _, userID := range []int64{1, 2, 1} {
		filed, err := requests.File(t.Context(), library.NewRequest{UserID: userID, CategoryID: 3, MediaType: "tv", ExternalRef: "tvdb:1", ScopeJSON: "{}", State: library.RequestPending})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, filed.ID)
	}
	page, err := requests.List(t.Context(), 1, "", ids[2], 10)
	if err != nil || len(page) != 1 || page[0].ID != ids[0] {
		t.Fatalf("user 1 before the newest = %+v (%v), want only the first request", page, err)
	}
	if changed, err := requests.Fulfil(t.Context(), ids[1], 9, 0); err != nil || !changed {
		t.Fatalf("Fulfil = %v, %v", changed, err)
	}
	if changed, _ := requests.Decline(t.Context(), ids[1], 9, "late"); changed {
		t.Error("a fulfilled request was declined")
	}
	got, err := requests.Get(t.Context(), ids[1])
	if err != nil || got.State != library.RequestFulfilled || got.DecidedBy != 9 || got.DecidedAt.IsZero() {
		t.Errorf("fulfilled request = %+v (%v)", got, err)
	}
	if _, err := requests.Get(t.Context(), 999); !errors.Is(err, library.ErrRequestNotFound) {
		t.Errorf("Get unknown = %v, want ErrRequestNotFound", err)
	}
}
