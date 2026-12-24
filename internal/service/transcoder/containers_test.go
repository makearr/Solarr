package transcoder_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/platform/transcode"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

// Every row is a stream the container's muxer refuses, and what it becomes when the target names no codec for it.
func TestAnalyze_AStreamTheContainerCannotHoldIsConverted(t *testing.T) {
	source := func(container, videoCodec, audioCodec, subtitleCodec string) transcode.File {
		return transcode.File{Container: container, Streams: []transcode.Stream{
			video(videoCodec, 1920, 1080, 30, 1900), audio(1, audioCodec, "en", 2, 48000, 128),
			{Index: 2, Type: transcode.StreamSubtitle, Codec: subtitleCodec, Language: "en"},
		}}
	}
	type stream struct {
		action transcoder.Action
		codec  string
	}
	for _, row := range []struct {
		name, container        string
		file                   transcode.File
		video, audio, subtitle stream
	}{
		{"mov_text into mkv", "mkv", source("mov,mp4,m4a,3gp,3g2,mj2", "h264", "aac", "mov_text"),
			stream{transcoder.ActionCopy, "h264"}, stream{transcoder.ActionCopy, "aac"}, stream{transcoder.ActionConvert, "subrip"}},
		{"truehd into mp4", "mp4", source("matroska,webm", "h264", "truehd", "subrip"),
			stream{transcoder.ActionCopy, "h264"}, stream{transcoder.ActionEncode, "aac"}, stream{transcoder.ActionConvert, "mov_text"}},
		{"dts stays in mp4", "mp4", source("matroska,webm", "mpeg2video", "dts", "subrip"),
			stream{transcoder.ActionEncode, "h264"}, stream{transcoder.ActionCopy, "dts"}, stream{transcoder.ActionConvert, "mov_text"}},
		{"webm is not matroska", "webm", source("matroska,webm", "h264", "aac", "subrip"),
			stream{transcoder.ActionEncode, "vp9"}, stream{transcoder.ActionEncode, "opus"}, stream{transcoder.ActionConvert, "webvtt"}},
	} {
		target := movieTarget()
		target.Container, target.VideoCodec, target.AudioCodec = row.container, "", ""
		// A size far above the target makes every row worth converting.
		plan := analyze(sized(row.file, movieTarget(), 5), target)
		if len(plan.Video) != 1 || len(plan.Audio) != 1 || len(plan.Subtitles) != 1 {
			t.Errorf("%s: plan = %+v, want one stream of each kind", row.name, plan)
			continue
		}
		got := [3]stream{{plan.Video[0].Action, plan.Video[0].Codec}, {plan.Audio[0].Action, plan.Audio[0].Codec}, {plan.Subtitles[0].Action, plan.Subtitles[0].Codec}}
		if want := [3]stream{row.video, row.audio, row.subtitle}; got != want {
			t.Errorf("%s: streams = %v, want %v", row.name, got, want)
		}
	}
}

func TestAnalyze_AMusicTargetWithoutACodecKeepsLosslessAudioLossless(t *testing.T) {
	target := musicTarget()
	target.AudioCodec = ""
	file := sized(transcode.File{Container: "wav", Streams: []transcode.Stream{audio(0, "pcm_s16le", "", 2, 44100, 1411)}}, musicTarget(), 5)
	if plan := analyze(file, target); len(plan.Audio) != 1 || plan.Audio[0].Action != transcoder.ActionEncode || plan.Audio[0].Codec != "alac" {
		t.Errorf("audio = %+v, want alac, which m4a holds", plan.Audio)
	}
}
