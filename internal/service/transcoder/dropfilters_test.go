package transcoder_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/platform/transcode"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

// A filter the ffmpeg is known not to have is left out, one nobody has checked for stays, and the rest are untouched.
func TestDropAbsentFilters_LeavesOutOnlyWhatIsKnownAbsent(t *testing.T) {
	spec := transcode.ConvertSpec{
		Video: []transcode.VideoOut{{Index: 0, Filters: []transcode.VideoFilter{{Kind: transcode.FilterDering, Strength: "medium"}, {Kind: transcode.FilterHQDN3D, Strength: "low"}, {Kind: transcode.FilterVibrance, Strength: "low"}}}},
		Audio: []transcode.AudioOut{{Index: 1, Filters: []transcode.AudioFilter{{Kind: transcode.AudioBass, Strength: "medium"}, {Kind: transcode.AudioNormalize, Strength: "medium"}}}},
	}
	got := transcoder.DropAbsentFilters(spec, map[string]bool{"sab": false, "hqdn3d": true, "bass": false})
	want := transcode.ConvertSpec{
		Video: []transcode.VideoOut{{Index: 0, Filters: []transcode.VideoFilter{{Kind: transcode.FilterHQDN3D, Strength: "low"}, {Kind: transcode.FilterVibrance, Strength: "low"}}}},
		Audio: []transcode.AudioOut{{Index: 1, Filters: []transcode.AudioFilter{{Kind: transcode.AudioNormalize, Strength: "medium"}}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("spec = %+v, want %+v", got, want)
	}
	if again := transcoder.DropAbsentFilters(spec, nil); !reflect.DeepEqual(again, spec) {
		t.Errorf("with nothing known the spec changed: %+v", again)
	}
}
