package arrlink

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/importing/arrmap"
)

// A preview counts the parts a run with the same options would take.
func TestChosenParts(t *testing.T) {
	part := func(id string, monitored, hasFiles, complete bool) arrmap.PreviewPart {
		return arrmap.PreviewPart{ExternalID: id, Monitored: monitored, HasFiles: hasFiles, Complete: complete}
	}
	parts := []arrmap.PreviewPart{
		part("wanted", true, false, false), part("unwanted", false, false, false),
		part("half", false, true, false), part("whole", false, true, true),
	}
	for name, tc := range map[string]struct {
		options apiserver.ArrSyncOptions
		want    []string
	}{
		"monitored only":              {apiserver.ArrSyncOptions{Monitored: true}, []string{"wanted"}},
		"unmonitored":                 {apiserver.ArrSyncOptions{Unmonitored: true}, []string{"unwanted", "half", "whole"}},
		"what it holds":               {apiserver.ArrSyncOptions{Present: true}, []string{"half", "whole"}},
		"held, missing a track only":  {apiserver.ArrSyncOptions{Present: true, Albums: "missing"}, []string{"half"}},
		"held, held whole only":       {apiserver.ArrSyncOptions{Present: true, Albums: "complete"}, []string{"whole"}},
		"monitored and held together": {apiserver.ArrSyncOptions{Monitored: true, Present: true}, []string{"wanted", "half", "whole"}},
	} {
		var got []string
		for _, one := range chosenParts(tc.options, parts) {
			got = append(got, one.ExternalID)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: chosen = %v, want %v", name, got, tc.want)
		}
	}
}

func TestFollowed_NotInAFolderNoLibraryUses(t *testing.T) {
	library := int64(3)
	placed, unplaced := apiserver.ArrPreviewRoot{LibraryID: &library}, apiserver.ArrPreviewRoot{}
	if !followed(true, placed) || followed(true, unplaced) || followed(false, placed) {
		t.Errorf("followed = %v %v %v, want true false false", followed(true, placed), followed(true, unplaced), followed(false, placed))
	}
}
