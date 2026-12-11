package apiserver

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestLibraryTagCache_CountsOncePerWindowAndSetAndServesStaleWhileRefreshing(t *testing.T) {
	var cache libraryTagCache
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	calls := 0
	refreshed := make(chan struct{}, 1)
	count := func(context.Context) ([]TagRow, error) {
		calls++
		rows := []TagRow{{ID: int64(calls), Name: "tag"}}
		if calls == 3 {
			refreshed <- struct{}{}
		}
		return rows, nil
	}
	ctx := t.Context()
	first, _ := cache.rows(ctx, start, []int64{1, 2}, count)
	again, _ := cache.rows(ctx, start.Add(libraryTagTTL-time.Second), []int64{1, 2}, count)
	other, _ := cache.rows(ctx, start, []int64{3}, count)
	stale, _ := cache.rows(ctx, start.Add(libraryTagTTL), []int64{1, 2}, count)
	<-refreshed
	var fresh []TagRow
	for range 100 {
		cache.mu.Lock()
		fresh = cache.entries["1,2,"].rows
		cache.mu.Unlock()
		if fresh[0].ID == 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !reflect.DeepEqual(first, again) || other[0].ID != 2 || !reflect.DeepEqual(stale, first) || fresh[0].ID != 3 {
		t.Errorf("answers = %v %v %v %v, then %v", first, again, other, stale, fresh)
	}
}
