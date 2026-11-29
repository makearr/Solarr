package adapters

import (
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
)

// A converted copy has no recycle entry and stays restorable; an original in the bin is restorable as long as the bin holds it.
func TestMarkRestorable(t *testing.T) {
	expiries := map[int64]int64{7: 1000}
	for _, test := range []struct {
		name      string
		view      apiserver.TranscodeItemView
		recycleID int64
		want      apiserver.TranscodeItemView
	}{
		{"converted copy", apiserver.TranscodeItemView{Restorable: true, CopyPath: "a.mp4"}, 0, apiserver.TranscodeItemView{Restorable: true, CopyPath: "a.mp4"}},
		{"original in the bin", apiserver.TranscodeItemView{Restorable: true}, 7, apiserver.TranscodeItemView{Restorable: true, RestorableUntil: time.Unix(1000, 0)}},
		{"original gone from the bin", apiserver.TranscodeItemView{Restorable: true}, 8, apiserver.TranscodeItemView{}},
		{"not restorable", apiserver.TranscodeItemView{}, 7, apiserver.TranscodeItemView{}},
	} {
		view := test.view
		Transcode{}.markRestorable(&view, test.recycleID, expiries)
		if !reflect.DeepEqual(view, test.want) {
			t.Errorf("%s: got %+v, want %+v", test.name, view, test.want)
		}
	}
}
