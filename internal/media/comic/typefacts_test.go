package comic_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/media/comic"
)

func TestDescriptorDeclaresItsPageArchivesAndTargetLabels(t *testing.T) {
	descriptor := comic.Module{}.Descriptor()
	labels := map[string]string{}
	for _, kind := range descriptor.Kinds {
		labels[kind.Key] = kind.TargetLabel
	}
	want := map[string]string{"comics": "", "manga": "Manga default", "adult_comics": "", "hentai": "Manga default"}
	if !descriptor.PageArchives || descriptor.TargetLabel != "Comic default" || !reflect.DeepEqual(labels, want) {
		t.Errorf("page archives %v, label %q, kinds %v", descriptor.PageArchives, descriptor.TargetLabel, labels)
	}
}
