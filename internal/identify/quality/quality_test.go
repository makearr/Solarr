package quality_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/quality"
	"github.com/makearr/Solarr/internal/identify/score"
)

func TestMeetsTarget_AVideoTargetNamesOnlyWhatItCaresAbout(t *testing.T) {
	file := score.FileFacts{Resolution: "1080p", VideoCodec: "h265", AudioCodec: "eac3", Extension: "mkv"}
	cases := []struct {
		name   string
		target settings.QualityTarget
		want   bool
	}{
		{"resolution and codec equal", settings.QualityTarget{Resolution: "1080p", VideoCodec: "h265"}, true},
		{"codec free", settings.QualityTarget{Resolution: "1080p"}, true},
		{"wrong resolution", settings.QualityTarget{Resolution: "2160p"}, false},
		{"wrong codec", settings.QualityTarget{Resolution: "1080p", VideoCodec: "h264"}, false},
		{"sdr target and a file without hdr", settings.QualityTarget{Resolution: "1080p", HDR: "sdr"}, true},
		{"hdr target and an sdr file", settings.QualityTarget{Resolution: "1080p", HDR: "hdr10"}, false},
		{"container named and different", settings.QualityTarget{Resolution: "1080p", Container: "mp4"}, false},
	}
	for _, c := range cases {
		if got := quality.MeetsTarget(c.target, file); got != c.want {
			t.Errorf("%s: MeetsTarget = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestMeetsTarget_ChannelsLanguagesBitratesFrameRateAndSeveralFileTypes(t *testing.T) {
	file := score.FileFacts{
		Resolution: "1080p", VideoCodec: "h264", AudioChannels: "5.1", AudioLanguages: []string{"de", "en"}, SubtitleLanguages: []string{"en"},
		VideoBitrate: 4_200_000, AudioBitrate: 384_000, FrameRate: 23.976, Container: "avi",
	}
	four, audio := int64(4000), int64(384)
	cases := []struct {
		name   string
		target settings.QualityTarget
		want   bool
	}{
		{"one of several file types", settings.QualityTarget{Resolution: "1080p", Container: "mkv,avi,wmv"}, true},
		{"none of the file types", settings.QualityTarget{Resolution: "1080p", Container: "mkv,mp4"}, false},
		{"channels equal", settings.QualityTarget{AudioChannels: "5.1"}, true},
		{"channels differ", settings.QualityTarget{AudioChannels: "2.0"}, false},
		{"one wanted audio language present", settings.QualityTarget{AudioLanguages: []string{"fr", "de"}}, true},
		{"no wanted audio language present", settings.QualityTarget{AudioLanguages: []string{"fr"}}, false},
		{"subtitle language present", settings.QualityTarget{SubtitleLanguages: []string{"en"}}, true},
		{"video bitrate within the default margin", settings.QualityTarget{VideoBitrateKbps: &four}, true},
		{"audio bitrate within the margin", settings.QualityTarget{AudioBitrateKbps: &audio, TolerancePct: 5}, true},
		{"frame rate 24 is 23.976", settings.QualityTarget{FrameRate: 24}, true},
		{"frame rate 30 is not", settings.QualityTarget{FrameRate: 30}, false},
	}
	for _, c := range cases {
		if got := quality.MeetsTarget(c.target, file); got != c.want {
			t.Errorf("%s: MeetsTarget = %v, want %v", c.name, got, c.want)
		}
	}
	if !quality.MeetsTarget(settings.QualityTarget{AudioLanguages: []string{"fr"}}, score.FileFacts{Resolution: "1080p"}) {
		t.Error("a file whose languages the probe could not read was held against a language target")
	}
}

// A file at or below the target's CRF (the same quality or better), or within two points above it, meets it; one that states no CRF is not held against it.
func TestMeetsTarget_CRFIsAtOrBelowAndUnknownIsFree(t *testing.T) {
	target := settings.QualityTarget{CRF: 20}
	cases := []struct {
		name string
		crf  float64
		want bool
	}{
		{"better than the target", 18, true},
		{"exactly the target", 20, true},
		{"within the tolerance", 22, true},
		{"just past the tolerance", 22.5, false},
		{"worse than the target", 26, false},
		{"states none", 0, true},
	}
	for _, c := range cases {
		if got := quality.MeetsTarget(target, score.FileFacts{Resolution: "1080p", VideoCodec: "h264", CRF: c.crf}); got != c.want {
			t.Errorf("%s: MeetsTarget = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestMeetsTarget_AudioSampleRateDepthChannelsAndAFrameRateCap(t *testing.T) {
	music := settings.QualityTarget{MediaType: "music", AudioCodec: "flac", Container: "flac", AudioChannels: "2.0", SampleRateHz: 48000, BitDepth: 16}
	file := score.FileFacts{AudioCodec: "flac", Extension: "flac", AudioChannels: "2.0", SampleRate: 48000, BitDepth: 16}
	if !quality.MeetsTarget(music, file) {
		t.Error("a 48 kHz 16-bit stereo flac must meet it")
	}
	for name, change := range map[string]func(*score.FileFacts){
		"rate": func(f *score.FileFacts) { f.SampleRate = 22050 }, "depth": func(f *score.FileFacts) { f.BitDepth = 8 },
		"channels": func(f *score.FileFacts) { f.AudioChannels = "5.1" },
	} {
		other := file
		change(&other)
		if quality.MeetsTarget(music, other) {
			t.Errorf("a file with a different %s must not meet it", name)
		}
	}
	for name, change := range map[string]func(*score.FileFacts){
		"44.1 kHz for a 48 kHz target":    func(f *score.FileFacts) { f.SampleRate = 44100 },
		"96 kHz 24-bit for 48 kHz 16-bit": func(f *score.FileFacts) { f.SampleRate, f.BitDepth = 96000, 24 },
	} {
		other := file
		change(&other)
		if !quality.MeetsTarget(music, other) {
			t.Errorf("%s must meet it: a transcode only lowers the rate", name)
		}
	}
	mono := settings.QualityTarget{MediaType: "audiobook", AudioCodec: "aac", Container: "m4b", AudioChannels: "1.0"}
	if !quality.MeetsTarget(mono, score.FileFacts{AudioCodec: "aac", Extension: "m4b", AudioChannels: "1.0"}) {
		t.Error("a mono audiobook target is an audio target, not a video one")
	}
	capped := settings.QualityTarget{MediaType: "movie", Resolution: "1080p", MaxFrameRate: 60}
	if !quality.MeetsTarget(capped, score.FileFacts{Resolution: "1080p", FrameRate: 59.94}) || quality.MeetsTarget(capped, score.FileFacts{Resolution: "1080p", FrameRate: 120}) {
		t.Error("a frame rate at or below the cap meets it, above does not")
	}
}

func TestDistance_IsAShareOfTheMatchedPartsAndSkipsWhatWasNotMeasured(t *testing.T) {
	target := settings.QualityTarget{MediaType: "movie", Resolution: "1080p", VideoCodec: "h265", Container: "mp4", CRF: 28, MaxFrameRate: 30}
	exact := score.FileFacts{Resolution: "1080p", VideoCodec: "h265", Extension: "mp4", CRF: 28, FrameRate: 29.97}
	if got, ok := quality.Distance(target, exact); !ok || got.Percent != 100 || len(got.Gaps()) != 0 {
		t.Errorf("an exact file = %+v ok %v, want 100%% and no gaps", got, ok)
	}
	// h264 at 720p: the codec part (weight 2) is lost, the resolution part (weight 2) loses 0.4, the rest match: 4.7 of 7.5.
	worse := score.FileFacts{Resolution: "720p", VideoCodec: "h264", Extension: "mp4", CRF: 28, FrameRate: 29.97}
	got, _ := quality.Distance(target, worse)
	if got.Percent != 63 {
		t.Errorf("a 720p h264 file = %d%%, want 63", got.Percent)
	}
	if gaps := got.Gaps(); len(gaps) != 2 || gaps[0].Dimension != "video codec" || gaps[1].Dimension != "resolution" {
		t.Errorf("gaps = %+v, want the codec then the resolution", gaps)
	}
	if _, ok := quality.Distance(target, score.FileFacts{}); ok {
		t.Error("a file nothing was read from has no closeness")
	}
	bitrate := settings.QualityTarget{MediaType: "movie", VideoBitrateKbps: new(int64)}
	*bitrate.VideoBitrateKbps = 1600
	if got, _ := quality.Distance(bitrate, score.FileFacts{VideoBitrate: 400_000}); got.Percent != 0 {
		t.Errorf("a quarter of the bitrate = %d%%, want 0", got.Percent)
	}
	for kbps, want := range map[int64]int{1500: 100, 1600: 100, 1700: 100, 2400: 150, 6400: 200} {
		if got, _ := quality.Distance(bitrate, score.FileFacts{VideoBitrate: kbps * 1000}); got.Percent != want {
			t.Errorf("%d kbit/s = %d%%, want %d: a little under the target is on it, over it counts above 100 up to 200", kbps, got.Percent, want)
		}
	}
	wrongCodec := settings.QualityTarget{MediaType: "movie", VideoCodec: "h265", VideoBitrateKbps: bitrate.VideoBitrateKbps}
	if got, _ := quality.Distance(wrongCodec, score.FileFacts{VideoCodec: "h264", VideoBitrate: 6_400_000}); got.Percent >= 100 {
		t.Errorf("a wrong codec = %d%%: being over elsewhere must not make up for a gap", got.Percent)
	}
}

func TestMeetsTarget_ATranscodedFileNearTheBitrateIsOnTargetWhateverItsSize(t *testing.T) {
	bitrate, audio := int64(1600), int64(128)
	target := settings.QualityTarget{MediaType: "movie", Resolution: "1080p", VideoCodec: "h265", Container: "mp4", AudioCodec: "aac", AudioChannels: "2.0",
		FrameRate: 30, VideoBitrateKbps: &bitrate, AudioBitrateKbps: &audio}
	file := score.FileFacts{Resolution: "1080p", VideoCodec: "h265", Extension: "mp4", AudioCodec: "aac", AudioChannels: "2.0", FrameRate: 29.97}
	for name, rate := range map[string]int64{"on": 1600, "a bit under": 1100, "a constant-quality encode of a quiet film": 700, "far over, never transcoded": 9000} {
		file.VideoBitrate, file.AudioBitrate = rate*1000, 128_000
		if !quality.MeetsTarget(target, file) {
			t.Errorf("%s (%d kbit/s): a file with the target's container, codecs, resolution, rate and channels must meet it", name, rate)
		}
	}
	file.VideoBitrate = 400_000
	if quality.MeetsTarget(target, file) {
		t.Error("a quarter of the bitrate is short of the target")
	}
	file.VideoBitrate, file.VideoCodec = 1_600_000, "h264"
	if quality.MeetsTarget(target, file) {
		t.Error("a different codec is short of the target however good its bitrate")
	}
}

func TestMeetsTarget_AVideoBitrateFarUnderIsFineWhenTheCRFIsWithinTheTarget(t *testing.T) {
	bitrate := int64(1600)
	target := settings.QualityTarget{MediaType: "movie", Resolution: "480p", VideoCodec: "h265", Container: "mp4", CRF: 28, VideoBitrateKbps: &bitrate}
	file := score.FileFacts{Resolution: "480p", VideoCodec: "h265", Extension: "mp4", VideoBitrate: 300_000, CRF: 30}
	if !quality.MeetsTarget(target, file) {
		t.Error("a 480p file at CRF 30 and 300 kbit/s is the quality a CRF 28 target asks for")
	}
	if got, _ := quality.Distance(target, file); got.Percent != 100 {
		t.Errorf("closeness = %d%%, want 100: the CRF vouches for the low bitrate", got.Percent)
	}
	file.CRF = 34
	if quality.MeetsTarget(target, file) {
		t.Error("a CRF well past the tolerance must not meet the target, whatever its bitrate")
	}
	file.CRF = 0
	if quality.MeetsTarget(target, file) {
		t.Error("with no CRF to vouch for it, a quarter of the bitrate is short")
	}
}

// A label off the old six-rung ladder still has a place on it, so the lowest-resolution files do not look closest (QUAL-5).
func TestDistance_ResolutionsOffTheTargetLadderStillCount(t *testing.T) {
	target := settings.QualityTarget{MediaType: "movie", Resolution: "480p"}
	tests := []struct {
		resolution string
		percent    int
	}{
		{"480p", 100},
		{"540p", 60},
		{"360p", 60},
		{"576p", 20},
		{"4320p", 0},
		{"odd", -1},
	}
	for _, test := range tests {
		got, ok := quality.Distance(target, score.FileFacts{Resolution: test.resolution})
		if test.percent < 0 {
			if ok {
				t.Errorf("%s: a label without lines has no closeness, got %+v", test.resolution, got)
			}
			continue
		}
		if !ok || got.Percent != test.percent {
			t.Errorf("%s: %d%% ok %v, want %d%%", test.resolution, got.Percent, ok, test.percent)
		}
	}
	tall := settings.QualityTarget{MediaType: "movie", Resolution: "1080p"}
	if got, _ := quality.Distance(tall, score.FileFacts{Resolution: "4320p"}); got.Percent != 20 {
		t.Errorf("4320p against 1080p = %d%%, want 20 (two rungs up)", got.Percent)
	}
	if got, _ := quality.Distance(tall, score.FileFacts{Resolution: "360p"}); got.Percent != 0 {
		t.Errorf("360p against 1080p = %d%%, want 0", got.Percent)
	}
	box := settings.QualityTarget{MediaType: "movie", Container: "mkv"}
	if got, _ := quality.Distance(box, score.FileFacts{Container: "matroska", Extension: "avi"}); got.Percent != 100 {
		t.Errorf("the probe's container wins over the extension: %d%%", got.Percent)
	}
}

func TestMeetsTarget_ComicPagesReachTheTargetsSizeAndUnknownIsFree(t *testing.T) {
	target := settings.QualityTarget{MediaType: "book", Container: "cbz", PageLong: 3056, PageShort: 1988}
	cases := []struct {
		name string
		file score.FileFacts
		want bool
	}{
		{"meets", score.FileFacts{Extension: "cbz", Width: 2000, Height: 3100}, true},
		{"trimmed within two percent", score.FileFacts{Extension: "cbz", Width: 1960, Height: 3000}, true},
		{"too small", score.FileFacts{Extension: "cbz", Width: 1280, Height: 1968}, false},
		{"only the long edge short", score.FileFacts{Extension: "cbz", Width: 2000, Height: 2000}, false},
		{"pages not measured", score.FileFacts{Extension: "cbz"}, true},
		{"other container at equal size", score.FileFacts{Extension: "cbr", Width: 2000, Height: 3100}, false},
	}
	for _, c := range cases {
		if got := quality.MeetsTarget(target, c.file); got != c.want {
			t.Errorf("%s: MeetsTarget = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestBelowTarget_AFileAboveTheTargetIsNotBelowItButOneShortOfItIs(t *testing.T) {
	target := settings.QualityTarget{Resolution: "1080p", VideoCodec: "h265", FrameRate: 30, AudioChannels: "2.0"}
	base := score.FileFacts{Resolution: "1080p", VideoCodec: "h265", FrameRate: 30, AudioChannels: "2.0"}
	with := func(change func(*score.FileFacts)) score.FileFacts {
		file := base
		change(&file)
		return file
	}
	cases := []struct {
		name string
		file score.FileFacts
		want bool
	}{
		{"on the target", base, false},
		{"larger picture", with(func(f *score.FileFacts) { f.Resolution = "2160p" }), false},
		{"smaller picture", with(func(f *score.FileFacts) { f.Resolution = "720p" }), true},
		{"higher frame rate", with(func(f *score.FileFacts) { f.FrameRate = 60 }), false},
		{"more channels", with(func(f *score.FileFacts) { f.AudioChannels = "5.1" }), false},
		{"another codec", with(func(f *score.FileFacts) { f.VideoCodec = "h264" }), true},
		{"larger picture and another codec", with(func(f *score.FileFacts) { f.Resolution, f.VideoCodec = "2160p", "h264" }), true},
	}
	for _, c := range cases {
		if got := quality.BelowTarget(target, c.file); got != c.want {
			t.Errorf("%s: BelowTarget = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestJudge_WithUpgradesBelowTargetOnlyAFileBelowTheTargetMissesTheCutoff(t *testing.T) {
	target := settings.QualityTarget{Resolution: "1080p", VideoCodec: "h265"}
	above := score.Facts{File: score.FileFacts{Resolution: "2160p", VideoCodec: "h265"}}
	below := score.Facts{File: score.FileFacts{Resolution: "720p", VideoCodec: "h265"}}
	cutoff := int64(5)
	library := settings.Category{QualityTarget: &target, QualityCutoffID: &cutoff, UpgradesBelowTarget: true}
	if judged, ok := quality.Judge(nil, library, above); !ok || judged.MeetsTarget || !judged.MeetsCutoff {
		t.Errorf("above = %+v, %v; want a file above the target to meet the cutoff", judged, ok)
	}
	if judged, ok := quality.Judge(nil, library, below); !ok || judged.MeetsCutoff {
		t.Errorf("below = %+v, %v; want a file below the target to miss the cutoff", judged, ok)
	}
	library.UpgradesBelowTarget = false
	if judged, _ := quality.Judge(nil, library, above); judged.MeetsCutoff {
		t.Errorf("above without the switch = %+v; want the old rule, where only the target or the profile list ends upgrades", judged)
	}
}

func TestBelowTarget_LosslessIsAboveALossyTargetAndALossyFileIsBelowALosslessOne(t *testing.T) {
	bitrate := int64(128)
	aac := settings.QualityTarget{AudioCodec: "aac", Container: "m4a", BitrateKbps: &bitrate, TolerancePct: 10}
	flac := score.FileFacts{AudioCodec: "flac", Container: "flac", Extension: "flac", AudioBitrate: 900_000, SampleRate: 44100}
	if quality.BelowTarget(aac, flac) {
		t.Error("a FLAC file against an AAC 128 target is below it; a conversion only brings it down")
	}
	pcm := score.FileFacts{AudioCodec: "pcm_s16le", Container: "wav", Extension: "wav"}
	if quality.BelowTarget(aac, pcm) {
		t.Error("a WAV file against an AAC target is below it")
	}
	mp3 := score.FileFacts{AudioCodec: "mp3", Container: "mp3", Extension: "mp3", AudioBitrate: 128_000}
	if !quality.BelowTarget(aac, mp3) {
		t.Error("an MP3 against an AAC target is not below it; it is another lossy codec")
	}
	lossless := settings.QualityTarget{AudioCodec: "flac", Container: "flac"}
	if !quality.BelowTarget(lossless, mp3) {
		t.Error("an MP3 against a FLAC target is not below it")
	}
	judged, _ := quality.Judge(nil, settings.Category{QualityTarget: &aac, UpgradesBelowTarget: true}, score.Facts{File: flac})
	if !judged.MeetsCutoff {
		t.Error("a FLAC album must not be upgrade-wanted in a library with an AAC target")
	}
}

func TestMeetsTarget_AVideosColourDepthAndChaptersAreJudgedOnlyWhenMeasured(t *testing.T) {
	cases := []struct {
		name   string
		target settings.QualityTarget
		file   score.FileFacts
		want   bool
	}{
		{"8-bit file, 10-bit target", settings.QualityTarget{Resolution: "1080p", BitDepth: 10}, score.FileFacts{Resolution: "1080p", ColourDepth: 8}, false},
		{"10-bit file, 10-bit target", settings.QualityTarget{Resolution: "1080p", BitDepth: 10}, score.FileFacts{Resolution: "1080p", ColourDepth: 10}, true},
		{"10-bit file, 8-bit target", settings.QualityTarget{Resolution: "1080p", BitDepth: 8}, score.FileFacts{Resolution: "1080p", ColourDepth: 10}, true},
		{"depth unknown", settings.QualityTarget{Resolution: "1080p", BitDepth: 10}, score.FileFacts{Resolution: "1080p"}, true},
		{"chapters wanted, file has none", settings.QualityTarget{Resolution: "1080p", Chapters: true}, score.FileFacts{Resolution: "1080p", ChaptersProbed: true}, false},
		{"chapters wanted, file has some", settings.QualityTarget{Resolution: "1080p", Chapters: true}, score.FileFacts{Resolution: "1080p", ChaptersProbed: true, ChapterCount: 4}, true},
		{"chapters wanted, never probed", settings.QualityTarget{Resolution: "1080p", Chapters: true}, score.FileFacts{Resolution: "1080p"}, true},
		{"chapters not wanted, file has none", settings.QualityTarget{Resolution: "1080p"}, score.FileFacts{Resolution: "1080p", ChaptersProbed: true}, true},
	}
	for _, c := range cases {
		if got := quality.MeetsTarget(c.target, c.file); got != c.want {
			t.Errorf("%s: MeetsTarget = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDistance_ColourDepthAndChaptersCountForAVideoTarget(t *testing.T) {
	target := settings.QualityTarget{Resolution: "1080p", BitDepth: 10, Chapters: true}
	closeness, ok := quality.Distance(target, score.FileFacts{Resolution: "1080p", ColourDepth: 8, ChaptersProbed: true})
	if !ok {
		t.Fatal("not judged")
	}
	dimensions := map[string]string{}
	for _, part := range closeness.Parts {
		dimensions[part.Dimension] = part.Have
	}
	if dimensions["colour depth"] != "8-bit" || dimensions["chapters"] != "none" {
		t.Errorf("parts = %+v, want a colour depth of 8-bit and no chapters", closeness.Parts)
	}
}
