package audiofacts_test

import (
	"bytes"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/scanning/audiofacts"
)

func read(t *testing.T, path string) []byte {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func write(t *testing.T, path string, parts ...[]byte) {
	t.Helper()
	if err := os.WriteFile(path, bytes.Join(parts, nil), 0o644); err != nil {
		t.Fatal(err)
	}
}

// pictureBlock is a FLAC PICTURE block around data.
func pictureBlock(mime string, data []byte) []byte {
	field := func(value []byte) []byte {
		return append(binary.BigEndian.AppendUint32(nil, uint32(len(value))), value...)
	}
	return bytes.Join([][]byte{binary.BigEndian.AppendUint32(nil, 3), field([]byte(mime)), field(nil), make([]byte, 16), field(data)}, nil)
}

// withBlock puts a PICTURE block right after STREAMINFO, which ends at byte 42.
func withBlock(t *testing.T, flac, body []byte) []byte {
	t.Helper()
	if flac[4]&0x80 != 0 {
		t.Fatal("STREAMINFO is the last block")
	}
	head := []byte{6, byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}
	return bytes.Join([][]byte{flac[:42], head, body, flac[42:]}, nil)
}

// id3Picture is an ID3v2.3 tag holding one front cover.
func id3Picture(data []byte) []byte {
	body := append([]byte("\x00image/jpeg\x00\x03\x00"), data...)
	frame := bytes.Join([][]byte{[]byte("APIC"), binary.BigEndian.AppendUint32(nil, uint32(len(body))), {0, 0}, body}, nil)
	size := len(frame)
	return append([]byte{'I', 'D', '3', 3, 0, 0, byte(size >> 21 & 127), byte(size >> 14 & 127), byte(size >> 7 & 127), byte(size & 127)}, frame...)
}

// withChunk appends the tag to a RIFF or AIFF file and grows the outer length.
func withChunk(file []byte, order binary.ByteOrder, name string, tag []byte) []byte {
	out := bytes.Clone(file)
	length := make([]byte, 4)
	order.PutUint32(length, uint32(len(tag)))
	out = append(append(append(out, name...), length...), tag...)
	if len(tag)%2 != 0 {
		out = append(out, 0)
	}
	order.PutUint32(out[4:8], uint32(len(out)-8))
	return out
}

// zeroed overwrites length bytes from at.
func zeroed(file []byte, at, length int, with byte) []byte {
	out := bytes.Clone(file)
	for index := range length {
		out[at+index] = with
	}
	return out
}

// A broken cover or a tag after the audio is no damage to it; a damaged frame is, wherever it sits.
func TestMeasure_OnlyDamagedAudioIsCorrupt(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not on PATH: make test-media has it")
	}
	directory := t.TempDir()
	at := func(name string) string { return filepath.Join(directory, name) }
	ffmpeg(t, "-f", "lavfi", "-i", "anoisesrc=amplitude=0.3:duration=10:sample_rate=44100", "-ac", "2", "-c:a", "flac", at("clean.flac"))
	ffmpeg(t, "-f", "lavfi", "-i", "color=red:s=64x64", "-frames:v", "1", at("cover.png"))
	ffmpeg(t, "-f", "lavfi", "-i", "color=red:s=64x64", "-frames:v", "1", at("cover.jpg"))
	ffmpeg(t, "-i", at("clean.flac"), "-i", at("cover.jpg"), "-map", "0:a", "-map", "1:v", "-c:a", "alac", "-c:v", "copy",
		"-disposition:v", "attached_pic", at("good.m4a"))
	ffmpeg(t, "-i", at("clean.flac"), at("clean.wav"))
	ffmpeg(t, "-i", at("clean.flac"), at("clean.aiff"))
	flac, png, jpg := read(t, at("clean.flac")), read(t, at("cover.png")), read(t, at("cover.jpg"))
	m4a, wav, aiff := read(t, at("good.m4a")), read(t, at("clean.wav")), read(t, at("clean.aiff"))

	covers := map[string][]byte{
		"good": pictureBlock("image/png", png), "truncated": pictureBlock("image/png", png[:len(png)/2]),
		"junk": pictureBlock("image/jpeg", bytes.Repeat([]byte("junk"), 60)), "empty": nil,
	}
	for name, block := range covers {
		write(t, at(name+"-cover.flac"), withBlock(t, flac, block))
	}
	for name, picture := range map[string][]byte{"good": jpg, "truncated": jpg[:60], "junk": bytes.Repeat([]byte("junk"), 60), "empty": nil} {
		tag := id3Picture(picture)
		write(t, at(name+"-cover.wav"), withChunk(wav, binary.LittleEndian, "id3 ", tag))
		write(t, at(name+"-cover.aiff"), withChunk(aiff, binary.BigEndian, "ID3 ", tag))
	}
	stored := bytes.Index(m4a, jpg)
	if stored < 0 {
		t.Fatal("the cover is not stored as it was given")
	}
	for name, picture := range map[string][]byte{"good": jpg, "truncated": jpg[:len(jpg)/2], "junk": bytes.Repeat([]byte("junk"), len(jpg)/4), "empty": nil} {
		changed := bytes.Clone(m4a)
		clear(changed[stored : stored+len(jpg)])
		copy(changed[stored:], picture)
		write(t, at(name+"-cover.m4a"), changed)
	}
	write(t, at("id3v1.flac"), flac, append([]byte("TAG"), make([]byte, 125)...))
	// The same without the checksum some encoders leave unset: only the sample count clears it.
	write(t, at("id3v1-no-md5.flac"), zeroed(flac, 26, 16, 0), append([]byte("TAG"), make([]byte, 125)...))
	firstFrame := bytes.Index(flac[42:], []byte{0xff, 0xf8}) + 42
	audio := bytes.Index(m4a, []byte("mdat")) + 4
	damaged := map[string][]byte{
		"middle.flac": zeroed(flac, len(flac)/2, 3000, 0), "head.flac": zeroed(flac, firstFrame+100, 2900, 0),
		"middle-no-md5.flac": zeroed(zeroed(flac, len(flac)/2, 3000, 0), 26, 16, 0),
		"middle.m4a":         zeroed(m4a, audio+len(flac)/2, 3000, 0x55),
	}
	damaged["damaged-and-junk-cover.flac"] = withBlock(t, damaged["middle.flac"], covers["junk"])
	for name, content := range damaged {
		write(t, at(name), content)
	}

	tool := mediatool.New(nil, 1)
	measurer := audiofacts.Measurer{Meter: tool, FS: fsx.NewOS()}
	corrupt := func(name string) bool {
		probes, err := tool.ReadTags(t.Context(), []string{at(name)})
		if err != nil || probes[0].Err != nil {
			t.Fatalf("%s: probe: %v %v", name, err, probes[0].Err)
		}
		facts, err := measurer.Measure(t.Context(), at(name), probes[0].Measured)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if facts.Truncated() || !facts.Decoded {
			t.Errorf("%s: decoded %d of %d ms", name, facts.DecodedMs, facts.ContainerMs)
		}
		t.Logf("%s: %d of %d ms, errors %d, md5 %s", name, facts.DecodedMs, facts.ContainerMs, facts.DecodeErrors, facts.FlacMD5)
		// A complaint about the cover must not even be counted: beside a lost sample it would pass for damage.
		if strings.Contains(name, "-cover.") && !strings.HasPrefix(name, "damaged") && facts.DecodeErrors != 0 {
			t.Errorf("%s: %d decode errors counted", name, facts.DecodeErrors)
		}
		return facts.Corrupt()
	}
	clean := []string{"id3v1.flac", "id3v1-no-md5.flac"}
	for name := range covers {
		for _, extension := range []string{"flac", "m4a", "wav", "aiff"} {
			clean = append(clean, name+"-cover."+extension)
		}
	}
	for _, name := range clean {
		if corrupt(name) {
			t.Errorf("%s: called corrupt, its audio is whole", name)
		}
	}
	for name := range damaged {
		if !corrupt(name) {
			t.Errorf("%s: damaged frames are not called corrupt", name)
		}
	}
}
