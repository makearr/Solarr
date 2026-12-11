package apiserver

import (
	"reflect"
	"testing"
	"time"
)

func TestLibraryTagCache_CountsOncePerWindowAndSet(t *testing.T) {
	var cache libraryTagCache
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	calls := 0
	count := func() ([]TagRow, error) {
		calls++
		return []TagRow{{ID: int64(calls), Name: "tag"}}, nil
	}
	first, _ := cache.rows(start, []int64{1, 2}, count)
	again, _ := cache.rows(start.Add(libraryTagTTL-time.Second), []int64{1, 2}, count)
	other, _ := cache.rows(start, []int64{3}, count)
	later, _ := cache.rows(start.Add(libraryTagTTL), []int64{1, 2}, count)
	if calls != 3 {
		t.Errorf("counted %d times, want 3", calls)
	}
	if !reflect.DeepEqual(first, again) || other[0].ID != 2 || later[0].ID != 3 {
		t.Errorf("answers = %v %v %v %v", first, again, other, later)
	}
}
