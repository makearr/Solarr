package media_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/media"
)

func TestNamedPeople_KeepsEachNameWholeAndSkipsBlanks(t *testing.T) {
	want := []media.Credit{{Name: "Doe, Jane"}, {Name: "A. Writer"}}
	if got := media.NamedPeople(" Doe, Jane ", "", "A. Writer"); !reflect.DeepEqual(got, want) {
		t.Errorf("credits = %+v, want %+v", got, want)
	}
}
