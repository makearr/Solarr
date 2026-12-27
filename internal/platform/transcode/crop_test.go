package transcode

import (
	"slices"
	"strings"
	"testing"
)

func TestCrop_WorthwhileOnlyForRealBars(t *testing.T) {
	for _, c := range []struct {
		crop Crop
		want bool
	}{
		{Crop{Width: 1920, Height: 800, Y: 140}, true}, {Crop{Width: 1440, Height: 1080, X: 240}, true},
		{Crop{Width: 1920, Height: 1072, Y: 4}, false}, {Crop{Width: 600, Height: 400, X: 10, Y: 10}, false}, {Crop{Width: 1920, Height: 1080}, false},
		{Crop{Width: 600, Height: 1080, X: 660}, false}, {Crop{Width: 1920, Height: 400, Y: 340}, false},
	} {
		if got := c.crop.worthwhile(1920, 1080); got != c.want {
			t.Errorf("%+v worthwhile = %v, want %v", c.crop, got, c.want)
		}
	}
	if found, seen := parseCrop("x crop=1920:816:0:132\ny crop=1920:800:0:140\n"); !seen || found != (Crop{Width: 1920, Height: 800, Y: 140}) {
		t.Errorf("parsed %+v %v, want the last line", found, seen)
	}
	if _, seen := parseCrop("crop=-1904:-1072:1914:1078"); seen {
		t.Error("a black picture counted as a crop")
	}
	if got := (Crop{Width: 1920, Height: 800, Y: 140}).union(Crop{Width: 1440, Height: 1080, X: 240}); got != (Crop{Width: 1920, Height: 1080}) {
		t.Errorf("union = %+v, want the whole picture", got)
	}
}

func TestConvertArgs_TuneKeyframesCropAndPiece(t *testing.T) {
	video := VideoOut{Encoder: "libx265", Tune: "grain", KeyframeFrames: 600, Crop: &Crop{Width: 1920, Height: 800, Y: 140}, Rate: RateControl{Mode: RateModeQuality, Quality: 28}}
	spec := ConvertSpec{Input: "in", Output: "out", Container: "mkv", Engine: Software, Start: 30, Length: 15, Video: []VideoOut{video}}
	line := func() string {
		args, err := ConvertArgs(spec)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(args, " ")
	}
	for _, want := range []string{"-ss 30.0 -t 15.0 -protocol_whitelist file -i in", "-tune grain", "-g 600", "crop=1920:800:0:140,format=yuv420p"} {
		if got := line(); !strings.Contains(got, want) {
			t.Errorf("%s\nlacks %q", got, want)
		}
	}
	spec.Video[0].Encoder, spec.Engine, spec.FullGPU = "hevc_qsv", QSV, true
	got := line()
	if strings.Contains(got, "-tune") || !strings.Contains(got, "-g 600 -bf 7 -refs 5") || !strings.Contains(got, "vpp_qsv=cw=1920:ch=800:cx=0:cy=140") {
		t.Errorf("QSV: %s", got)
	}
	if CanRunOnGPU(VAAPI, spec.Video[0]) {
		t.Error("VAAPI has no crop, yet the frames would stay on the GPU")
	}
}

func TestStreamOf_WordsThatSayATrackIsNotTheFilmsOwn(t *testing.T) {
	var got []string
	for _, title := range []string{"Director's Commentary", "Audio Description", "English (AD)", "Kommentar", "Isolated Score", "Stereo", "Adventure mix", "SoundHandler", "Scored drama"} {
		if streamOf(probedStream{CodecType: "audio", Tags: map[string]string{"title": title}}).Commentary {
			got = append(got, title)
		}
	}
	if want := []string{"Director's Commentary", "Audio Description", "English (AD)", "Kommentar", "Isolated Score"}; !slices.Equal(got, want) {
		t.Errorf("beside the film: %q, want %q", got, want)
	}
}
