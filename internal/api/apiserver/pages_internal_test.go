package apiserver

import (
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/platform/paginate"
)

func TestCutPageNamesTheNextPageOnlyWhenThereIsOne(t *testing.T) {
	cursorOf := func(n int64) paginate.TextCursor { return paginate.TextCursor{ID: n} }
	rows, next := cutPage([]int64{1, 2, 3}, 2, cursorOf)
	if want := (paginate.TextCursor{ID: 2}).Encode(); !slices.Equal(rows, []int64{1, 2}) || next == nil || *next != want {
		t.Errorf("cutPage = %v %v, want [1 2] and the cursor of 2", rows, next)
	}
	if rows, next := cutPage([]int64{1, 2}, 2, cursorOf); len(rows) != 2 || next != nil {
		t.Errorf("a full last page = %v %v, want no next", rows, next)
	}
}

func TestPageRequestRefusesABadCursorAndBoundsTheLimit(t *testing.T) {
	s := &Server{}
	bad, huge := "!!", 100000
	recorder := httptest.NewRecorder()
	if _, _, ok := s.pageRequest(recorder, &bad, nil); ok || recorder.Code != 400 {
		t.Errorf("bad cursor: ok=%v code=%d, want a 400", ok, recorder.Code)
	}
	if _, limit, ok := s.pageRequest(httptest.NewRecorder(), nil, &huge); !ok || limit != paginate.MaxLimit {
		t.Errorf("limit = %d, %v; want %d", limit, ok, paginate.MaxLimit)
	}
}
