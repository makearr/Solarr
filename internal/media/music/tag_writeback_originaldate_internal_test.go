package music

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

func TestFillCredits_ARecordingsOwnDateIsFilledAsItsOriginalDate(t *testing.T) {
	fill := mediatool.Tags{}
	fillCredits(fill, []library.RecordingCredit{{Recording: "rec", Role: "originaldate", Name: "1987-03-01"}})
	if want := (mediatool.Tags{"originaldate": "1987-03-01"}); !reflect.DeepEqual(fill, want) {
		t.Errorf("fill = %v, want %v", fill, want)
	}
}
