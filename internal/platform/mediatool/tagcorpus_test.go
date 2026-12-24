package mediatool_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// The containers the library tags, with the encoder ffmpeg generates each with.
var taggedContainers = []struct{ ext, codec string }{
	{"aiff", "pcm_s16be"}, {"flac", "flac"}, {"m4a", "aac"}, {"mp3", "libmp3lame"}, {"ogg", "libvorbis"}, {"opus", "libopus"},
}

// requireTagger puts the shipped helper on PATH and skips where the media tools are missing: `make test-media` has them.
func requireTagger(t *testing.T) {
	t.Helper()
	requireFFmpeg(t)
	if err := exec.CommandContext(t.Context(), "python3", "-c", "import mutagen").Run(); err != nil {
		t.Skip("python3 with mutagen is not available")
	}
	helper, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", helper+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// tone writes one second of generated audio with no tags but the ones asked for.
func tone(t *testing.T, directory, ext, codec string, metadata ...string) string {
	t.Helper()
	path := filepath.Join(directory, "tone."+ext)
	args := []string{"-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=1:sample_rate=48000",
		"-map_metadata", "-1", "-fflags", "+bitexact", "-flags:a", "+bitexact", "-c:a", codec}
	for _, pair := range metadata {
		args = append(args, "-metadata", pair)
	}
	if ext == "aiff" {
		args = append(args, "-write_id3v2", "1") // without it the muxer drops all but the name
	}
	if output, err := exec.CommandContext(t.Context(), "ffmpeg", append(args, path)...).CombinedOutput(); err != nil {
		t.Fatalf("generate %s: %v: %s", ext, err, output)
	}
	return path
}

func cover(t *testing.T, directory, name string, shade uint8) string {
	t.Helper()
	picture := image.NewGray(image.Rect(0, 0, 8, 8))
	for x := range 8 {
		picture.Set(x, x, color.Gray{Y: shade})
	}
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, picture, nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, name)
	if err := os.WriteFile(path, encoded.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func list(values ...string) string { return strings.Join(values, mediatool.ListSeparator) }

// scenario is one golden file: what a file starts with and the writes made to it, in order.
type scenario struct {
	name     string
	metadata []string
	writes   func(coverA, coverB string) []mediatool.TagEdit
}

var tagScenarios = []scenario{
	{name: "plain", writes: func(_, _ string) []mediatool.TagEdit {
		return []mediatool.TagEdit{{
			Fill: mediatool.Tags{"musicbrainz_releasegroupid": "rg-id", "musicbrainz_albumid": "release-id", "musicbrainz_trackid": "recording-id", "musicbrainz_albumartistid": "artist-id"},
			Set:  mediatool.Tags{"album": "Glass Harbour", "albumartist": "Vessa Lund", "title": "Low Tide", "tracknumber": "3", "discnumber": "1", "date": "2018", "genre": "ambient"},
		}}
	}},
	{name: "over-existing", writes: func(_, _ string) []mediatool.TagEdit {
		return []mediatool.TagEdit{
			{Set: mediatool.Tags{"album": "Old Album", "title": "Old Title", "tracknumber": "3/12", "date": "2018-10-05", "genre": "Country", "musicbrainz_albumid": "old-release"}},
			{Set: mediatool.Tags{"album": "Glass Harbour", "title": "Low Tide", "tracknumber": "3", "date": "2018", "genre": "country", "musicbrainz_albumid": "release-id"}},
		}
	}},
	{name: "navidrome", writes: func(_, _ string) []mediatool.TagEdit {
		fill := mediatool.Tags{"artist": "Vessa Lund", "artists": list("Vessa Lund", "Orrin Bale"), "albumartist": "Vessa Lund", "albumartists": "Vessa Lund", "musicbrainz_artistid": "artist-id"}
		for _, role := range []string{"composer", "lyricist", "arranger", "conductor", "producer", "engineer", "mixer", "djmixer", "remixer"} {
			fill[role] = list("Ada "+role, "Ben "+role)
			fill["musicbrainz_"+role+"id"] = list(role+"-1", role+"-2")
		}
		return []mediatool.TagEdit{{Fill: fill}}
	}},
	{name: "cover", writes: func(coverA, coverB string) []mediatool.TagEdit {
		return []mediatool.TagEdit{
			{Set: mediatool.Tags{"title": "Low Tide"}, Cover: coverA},
			{Set: mediatool.Tags{"title": "High Tide"}, Cover: coverB},
		}
	}},
	{name: "lyrics-kept", metadata: []string{"lyrics=first line"}, writes: func(_, _ string) []mediatool.TagEdit {
		return []mediatool.TagEdit{{Set: mediatool.Tags{"title": "Low Tide"}}}
	}},
	{name: "fill-only", writes: func(_, _ string) []mediatool.TagEdit {
		return []mediatool.TagEdit{
			{Set: mediatool.Tags{"title": "Kept Title"}},
			{Fill: mediatool.Tags{"title": "Other Title", "album": "Glass Harbour"}},
		}
	}},
	{name: "classical", writes: func(_, _ string) []mediatool.TagEdit {
		return []mediatool.TagEdit{{Set: mediatool.Tags{
			"composer": list("Ilse Marrow", "Tam Oster"), "conductor": "Ruben Vale", "arranger": "Nim Ashby",
			"artists":      list("Harbour Ensemble", "Ruben Vale"),
			"composersort": list("Marrow, Ilse", "Oster, Tam"),
			"work":         "Lantern Suite, op. 3", "grouping": "Lantern Suite, op. 3", "movement": "2", "movementtotal": "4",
			"movementname": "Lamps", "musicbrainz_workid": "9a1c7a52-0000-4000-8000-000000000003",
		}}}
	}},
	{name: "scripts", writes: func(_, _ string) []mediatool.TagEdit {
		return []mediatool.TagEdit{{Set: mediatool.Tags{
			"artist": "Весса Лунд", "albumartist": "海辺の灯", "album": "Γυάλινο Λιμάνι", "title": "潮 ~ Low Tide",
			"artists": list("Весса Лунд", "Vessa Lund"),
		}}}
	}},
}

func readFrames(t *testing.T, path string) map[string][]string {
	t.Helper()
	output, err := exec.CommandContext(t.Context(), "solarr-tag", "--read", path).CombinedOutput()
	if err != nil {
		t.Fatalf("solarr-tag --read: %v: %s", err, output)
	}
	var read []struct {
		Frames map[string][]string `json:"frames"`
	}
	if err := json.Unmarshal(output, &read); err != nil || len(read) != 1 {
		t.Fatalf("solarr-tag --read answered %s: %v", output, err)
	}
	return read[0].Frames
}

// The exact frames each write leaves in each container; `make tag-golden` rewrites them.
func TestTagCorpus(t *testing.T) {
	requireTagger(t)
	update := os.Getenv("SOLARR_GOLDEN") == "1"
	tool := mediatool.New(nil, 1)
	for _, scenario := range tagScenarios {
		t.Run(scenario.name, func(t *testing.T) {
			got := map[string]map[string][]string{}
			for _, container := range taggedContainers {
				directory := t.TempDir()
				path := tone(t, directory, container.ext, container.codec, scenario.metadata...)
				coverA, coverB := cover(t, directory, "a.jpg", 40), cover(t, directory, "b.jpg", 200)
				for step, edit := range scenario.writes(coverA, coverB) {
					edit.Path = path
					results, err := tool.WriteTags(t.Context(), []mediatool.TagEdit{edit})
					if err != nil || results[0].Err != nil {
						t.Fatalf("%s write %d: %v %v", container.ext, step, err, results)
					}
				}
				got[container.ext] = readFrames(t, path)
			}
			golden := filepath.Join("testdata", "tagging", scenario.name+".json")
			encoded, err := json.MarshalIndent(got, "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			encoded = append(encoded, '\n')
			if update {
				if err := os.WriteFile(golden, encoded, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(encoded, want) {
				t.Errorf("frames differ from %s:\n%s", golden, encoded)
			}
		})
	}
}

// Writing tags and a cover leaves the audio packets alone in every container, and one changed audio byte is seen.
func TestAudioStreamMD5_IgnoresTagsAndSeesAChangedByte(t *testing.T) {
	requireTagger(t)
	tool := mediatool.New(nil, 1)
	for _, container := range taggedContainers {
		t.Run(container.ext, func(t *testing.T) {
			directory := t.TempDir()
			path := tone(t, directory, container.ext, container.codec)
			before, err := tool.AudioStreamMD5(t.Context(), path)
			if err != nil {
				t.Fatal(err)
			}
			results, err := tool.WriteTags(t.Context(), []mediatool.TagEdit{{
				Path: path, Set: mediatool.Tags{"title": "Low Tide", "artist": "Vessa Lund"}, Cover: cover(t, directory, "a.jpg", 40),
			}})
			if err != nil || results[0].Err != nil || !slices.Contains(results[0].Changed, "title") {
				t.Fatalf("WriteTags: %v %+v", err, results)
			}
			after, err := tool.AudioStreamMD5(t.Context(), path)
			if err != nil || after != before {
				t.Fatalf("audio hash after tagging = %q, %v, want %q", after, err, before)
			}
			content, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			flipped := filepath.Join(directory, "flipped."+container.ext)
			content[audioByte(container.ext, content)] ^= 0x55
			if err := os.WriteFile(flipped, content, 0o644); err != nil {
				t.Fatal(err)
			}
			if got, err := tool.AudioStreamMD5(t.Context(), flipped); err == nil && got == before {
				t.Errorf("a changed audio byte left the hash at %q", got)
			}
		})
	}
}

// audioByte is an offset inside the audio data: MP4 keeps it in mdat before its tags, the others end with it.
func audioByte(ext string, content []byte) int {
	switch ext {
	case "m4a":
		return bytes.Index(content, []byte("mdat")) + 200
	case "aiff":
		return bytes.Index(content, []byte("SSND")) + 200
	}
	return len(content) - 200
}
