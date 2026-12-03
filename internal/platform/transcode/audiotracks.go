package transcode

import (
	"context"
	"encoding/json"
)

// AudioTrack is one audio stream of a video, as the player's track menu names it.
type AudioTrack struct {
	// ID is the stream's place among the file's audio streams, which Spec.AudioTrack takes.
	ID       int
	Language string
	Title    string
	Codec    string
	Channels int
	Default  bool
}

// AudioTracks lists the audio streams of the file at filePath, in file order.
func (s *Service) AudioTracks(ctx context.Context, filePath string) ([]AudioTrack, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	out, err := s.runner.Run(ctx, ffprobe, "-v", "error", "-protocol_whitelist", "file", "-select_streams", "a", "-show_entries",
		"stream=codec_name,channels:stream_tags=language,title:stream_disposition=default", "-of", "json", filePath)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Streams []struct {
			CodecName   string            `json:"codec_name"`
			Channels    int               `json:"channels"`
			Tags        map[string]string `json:"tags"`
			Disposition struct {
				Default int `json:"default"`
			} `json:"disposition"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, err
	}
	tracks := make([]AudioTrack, len(parsed.Streams))
	for ordinal, stream := range parsed.Streams {
		tracks[ordinal] = AudioTrack{
			ID: ordinal, Language: stream.Tags["language"], Title: stream.Tags["title"], Codec: stream.CodecName, Channels: stream.Channels,
			Default: stream.Disposition.Default == 1,
		}
	}
	return tracks, nil
}
