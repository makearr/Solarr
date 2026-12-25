// Package runner does errands, the same code on the instance and on a worker node: a call names files by ref, Run
// resolves them on this machine, does the work and keeps the answer in the call.
package runner

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/makearr/Solarr/internal/identify/subtitlesync"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/platform/transcode"
	"github.com/makearr/Solarr/internal/scanning/scan"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

// Tool is every read and write of a library file the media tools make.
type Tool interface {
	ReadTags(ctx context.Context, paths []string) ([]mediatool.Probe, error)
	Fingerprint(ctx context.Context, paths []string) ([]mediatool.Fingerprint, error)
	WriteTags(ctx context.Context, edits []mediatool.TagEdit) ([]mediatool.TagResult, error)
	AudioStreamMD5(ctx context.Context, path string) (string, error)
	PCMMD5(ctx context.Context, path string, bitDepth int) (string, error)
	DecodeAudio(ctx context.Context, path string) (mediatool.DecodeReport, error)
	MeanVolume(ctx context.Context, path string, start, seconds float64, band mediatool.Band, downsample bool) (float64, error)
	AudioFingerprint(ctx context.Context, path string) (mediatool.AudioFingerprint, error)
	PerceptualHash(ctx context.Context, path string) (mediatool.VideoHash, error)
	HashAndPreview(ctx context.Context, path string, previews bool) (mediatool.VideoHash, mediatool.Preview, error)
	StashPhash(ctx context.Context, path string) (uint64, error)
	DecodeTail(ctx context.Context, path string, duration time.Duration) error
	EmbeddedPicture(ctx context.Context, path string) ([]byte, error)
}

// Syncer compares a subtitle's cues with a video's speech.
type Syncer interface {
	Measure(ctx context.Context, videoPath string, subtitle []byte) (subtitlesync.Result, bool)
}

// Deps is what the machine running a call brings.
type Deps struct {
	Mapping nodes.Mapping
	Tool    Tool
	// OSHash takes a file's OpenSubtitles hash.
	OSHash func(ctx context.Context, path string) (string, error)
	Syncer Syncer
	Walker scan.Walker
	// Place puts a copy of a file at a new path by the first rung of the ladder that works.
	Place func(ctx context.Context, sourcePath, destPath string, sizeBytes int64, ladder []string) (string, error)
	// Writable says a root folder may be changed here; nil is every one.
	Writable func(root int64) bool
	// Comics reads a comic archive's page facts.
	Comics transcoder.ComicProber
	// Convert makes a conversion's checked result, choosing this machine's engines when none are named.
	Convert func(ctx context.Context, order transcoder.Order, engines []transcode.Accel, hooks transcoder.Hooks) (transcoder.Product, error)
}

var errNotHere = errors.New("runner: this machine cannot do that kind of work")

// Call is one operation on files named by ref.
type Call interface {
	Kind() nodes.Kind
	Run(ctx context.Context, deps Deps) error
	// answer points at everything Run fills in.
	answer() []any
}

func paths(mapping nodes.Mapping, refs []nodes.Ref) ([]string, error) {
	out := make([]string, len(refs))
	for index, ref := range refs {
		name, err := mapping.Path(ref)
		if err != nil {
			return nil, err
		}
		out[index] = name
	}
	return out, nil
}

// one runs work on the single file a ref names.
func one(mapping nodes.Mapping, ref nodes.Ref, work func(name string) error) error {
	name, err := mapping.Path(ref)
	if err != nil {
		return err
	}
	return work(name)
}

// ReadTags probes files.
type ReadTags struct {
	Refs []nodes.Ref
	Out  []mediatool.Probe
}

// Kind is tags.read.
func (*ReadTags) Kind() nodes.Kind { return nodes.KindTagsRead }

func (c *ReadTags) answer() []any {
	return []any{&faulty[mediatool.Probe]{&c.Out, func(p *mediatool.Probe) *error { return &p.Err }}}
}

// Inputs implements Referring.
func (c *ReadTags) Inputs() []nodes.Ref { return c.Refs }

// Run probes them in the order asked.
func (c *ReadTags) Run(ctx context.Context, deps Deps) error {
	names, err := paths(deps.Mapping, c.Refs)
	if err != nil {
		return err
	}
	c.Out, err = deps.Tool.ReadTags(ctx, names)
	return err
}

// Fingerprint takes the acoustic fingerprints of files for identification.
type Fingerprint struct {
	Refs []nodes.Ref
	Out  []mediatool.Fingerprint
}

// Kind is audio.fingerprint.
func (*Fingerprint) Kind() nodes.Kind { return nodes.KindAudioFingerprint }

func (c *Fingerprint) answer() []any {
	return []any{&faulty[mediatool.Fingerprint]{&c.Out, func(p *mediatool.Fingerprint) *error { return &p.Err }}}
}

// Inputs implements Referring.
func (c *Fingerprint) Inputs() []nodes.Ref { return c.Refs }

// Run fingerprints them in the order asked.
func (c *Fingerprint) Run(ctx context.Context, deps Deps) error {
	names, err := paths(deps.Mapping, c.Refs)
	if err != nil {
		return err
	}
	c.Out, err = deps.Tool.Fingerprint(ctx, names)
	return err
}

// WriteTags edits files' tags; Edits[i].Path is filled from Refs[i] here. A cover path is a file of the asking machine.
type WriteTags struct {
	Refs  []nodes.Ref
	Edits []mediatool.TagEdit
	Out   []mediatool.TagResult
}

// Kind is tags.write.
func (*WriteTags) Kind() nodes.Kind { return nodes.KindTagsWrite }

func (c *WriteTags) answer() []any {
	return []any{&faulty[mediatool.TagResult]{&c.Out, func(p *mediatool.TagResult) *error { return &p.Err }}}
}

// Inputs implements Referring.
func (c *WriteTags) Inputs() []nodes.Ref { return c.Refs }

// Attachments implements Attaching: a cover is a file of the asking machine.
func (c *WriteTags) Attachments() []Attachment {
	var out []Attachment
	for index := range c.Edits {
		if c.Edits[index].Cover != "" {
			out = append(out, Attachment{Name: fmt.Sprintf("cover-%d", index), Path: &c.Edits[index].Cover})
		}
	}
	return out
}

// Run writes them, one result per edit.
func (c *WriteTags) Run(ctx context.Context, deps Deps) error {
	names, err := paths(deps.Mapping, c.Refs)
	if err != nil {
		return err
	}
	edits := make([]mediatool.TagEdit, len(c.Edits))
	for index, edit := range c.Edits {
		edit.Path = names[index]
		edits[index] = edit
	}
	c.Out, err = deps.Tool.WriteTags(ctx, edits)
	return err
}

// AudioStreamMD5 hashes a file's audio packets.
type AudioStreamMD5 struct {
	Ref nodes.Ref
	Out string
}

// Kind is audio.stream_md5.
func (*AudioStreamMD5) Kind() nodes.Kind { return nodes.KindAudioStreamMD5 }

func (c *AudioStreamMD5) answer() []any { return []any{&c.Out} }

// Inputs implements Referring.
func (c *AudioStreamMD5) Inputs() []nodes.Ref { return []nodes.Ref{c.Ref} }

// Run hashes it.
func (c *AudioStreamMD5) Run(ctx context.Context, deps Deps) error {
	return one(deps.Mapping, c.Ref, func(name string) (err error) {
		c.Out, err = deps.Tool.AudioStreamMD5(ctx, name)
		return err
	})
}

// PCMMD5 hashes a file's decoded audio.
type PCMMD5 struct {
	Ref      nodes.Ref
	BitDepth int
	Out      string
}

// Kind is audio.pcm_md5.
func (*PCMMD5) Kind() nodes.Kind { return nodes.KindPCMMD5 }

func (c *PCMMD5) answer() []any { return []any{&c.Out} }

// Inputs implements Referring.
func (c *PCMMD5) Inputs() []nodes.Ref { return []nodes.Ref{c.Ref} }

// Run decodes and hashes it.
func (c *PCMMD5) Run(ctx context.Context, deps Deps) error {
	return one(deps.Mapping, c.Ref, func(name string) (err error) {
		c.Out, err = deps.Tool.PCMMD5(ctx, name, c.BitDepth)
		return err
	})
}

// DecodeAudio decodes a whole audio file.
type DecodeAudio struct {
	Ref nodes.Ref
	Out mediatool.DecodeReport
}

// Kind is audio.decode.
func (*DecodeAudio) Kind() nodes.Kind { return nodes.KindAudioDecode }

func (c *DecodeAudio) answer() []any { return []any{&c.Out} }

// Inputs implements Referring.
func (c *DecodeAudio) Inputs() []nodes.Ref { return []nodes.Ref{c.Ref} }

// Run decodes it.
func (c *DecodeAudio) Run(ctx context.Context, deps Deps) error {
	return one(deps.Mapping, c.Ref, func(name string) (err error) {
		c.Out, err = deps.Tool.DecodeAudio(ctx, name)
		return err
	})
}

// MeanVolume measures a stretch of audio in one band.
type MeanVolume struct {
	Ref            nodes.Ref
	Start, Seconds float64
	Band           mediatool.Band
	Downsample     bool
	Out            float64
}

// Kind is audio.mean_volume.
func (*MeanVolume) Kind() nodes.Kind { return nodes.KindAudioMeanVolume }

func (c *MeanVolume) answer() []any { return []any{&c.Out} }

// Inputs implements Referring.
func (c *MeanVolume) Inputs() []nodes.Ref { return []nodes.Ref{c.Ref} }

// Run measures it.
func (c *MeanVolume) Run(ctx context.Context, deps Deps) error {
	return one(deps.Mapping, c.Ref, func(name string) (err error) {
		c.Out, err = deps.Tool.MeanVolume(ctx, name, c.Start, c.Seconds, c.Band, c.Downsample)
		return err
	})
}

// AudioFingerprint takes a file's raw fingerprint for the duplicate finder.
type AudioFingerprint struct {
	Ref nodes.Ref
	Out mediatool.AudioFingerprint
}

// Kind is audio.acoustic_print.
func (*AudioFingerprint) Kind() nodes.Kind { return nodes.KindAcousticPrint }

func (c *AudioFingerprint) answer() []any { return []any{&c.Out} }

// Inputs implements Referring.
func (c *AudioFingerprint) Inputs() []nodes.Ref { return []nodes.Ref{c.Ref} }

// Run fingerprints it.
func (c *AudioFingerprint) Run(ctx context.Context, deps Deps) error {
	return one(deps.Mapping, c.Ref, func(name string) (err error) {
		c.Out, err = deps.Tool.AudioFingerprint(ctx, name)
		return err
	})
}

// PerceptualHash hashes a video's pictures.
type PerceptualHash struct {
	Ref nodes.Ref
	Out mediatool.VideoHash
}

// Kind is video.hash.
func (*PerceptualHash) Kind() nodes.Kind { return nodes.KindPictureHash }

func (c *PerceptualHash) answer() []any { return []any{&c.Out} }

// Inputs implements Referring.
func (c *PerceptualHash) Inputs() []nodes.Ref { return []nodes.Ref{c.Ref} }

// Run hashes it.
func (c *PerceptualHash) Run(ctx context.Context, deps Deps) error {
	return one(deps.Mapping, c.Ref, func(name string) (err error) {
		c.Out, err = deps.Tool.PerceptualHash(ctx, name)
		return err
	})
}

// HashAndPreview hashes a video and, when asked, makes its preview pictures.
type HashAndPreview struct {
	Ref      nodes.Ref
	Previews bool
	Hash     mediatool.VideoHash
	Preview  mediatool.Preview `json:"-"`
}

// Blobs implements Blobbing.
func (c *HashAndPreview) Blobs() []Blob {
	return []Blob{{Name: "frame", Data: &c.Preview.Frame}, {Name: "sheet", Data: &c.Preview.Sheet}}
}

// Kind is video.pictures.
func (*HashAndPreview) Kind() nodes.Kind { return nodes.KindVideoPictures }

func (c *HashAndPreview) answer() []any { return []any{&c.Hash} }

// Inputs implements Referring.
func (c *HashAndPreview) Inputs() []nodes.Ref { return []nodes.Ref{c.Ref} }

// Run reads the video once for both.
func (c *HashAndPreview) Run(ctx context.Context, deps Deps) error {
	return one(deps.Mapping, c.Ref, func(name string) (err error) {
		c.Hash, c.Preview, err = deps.Tool.HashAndPreview(ctx, name, c.Previews)
		return err
	})
}

// StashPhash takes a video's Stash phash.
type StashPhash struct {
	Ref nodes.Ref
	Out uint64
}

// Kind is video.stash_phash.
func (*StashPhash) Kind() nodes.Kind { return nodes.KindStashPhash }

func (c *StashPhash) answer() []any { return []any{&c.Out} }

// Inputs implements Referring.
func (c *StashPhash) Inputs() []nodes.Ref { return []nodes.Ref{c.Ref} }

// Run hashes it.
func (c *StashPhash) Run(ctx context.Context, deps Deps) error {
	return one(deps.Mapping, c.Ref, func(name string) (err error) {
		c.Out, err = deps.Tool.StashPhash(ctx, name)
		return err
	})
}

// DecodeTail checks that the end of a file decodes.
type DecodeTail struct {
	Ref      nodes.Ref
	Duration time.Duration
}

// Kind is video.decode_tail.
func (*DecodeTail) Kind() nodes.Kind { return nodes.KindDecodeTail }

func (c *DecodeTail) answer() []any { return nil }

// Inputs implements Referring.
func (c *DecodeTail) Inputs() []nodes.Ref { return []nodes.Ref{c.Ref} }

// Run decodes the end.
func (c *DecodeTail) Run(ctx context.Context, deps Deps) error {
	return one(deps.Mapping, c.Ref, func(name string) error { return deps.Tool.DecodeTail(ctx, name, c.Duration) })
}

// EmbeddedPicture extracts the picture a file carries.
type EmbeddedPicture struct {
	Ref nodes.Ref
	Out []byte
}

// Kind is picture.embedded.
func (*EmbeddedPicture) Kind() nodes.Kind { return nodes.KindEmbeddedPicture }

func (c *EmbeddedPicture) answer() []any { return []any{&c.Out} }

// Inputs implements Referring.
func (c *EmbeddedPicture) Inputs() []nodes.Ref { return []nodes.Ref{c.Ref} }

// Run extracts it.
func (c *EmbeddedPicture) Run(ctx context.Context, deps Deps) error {
	return one(deps.Mapping, c.Ref, func(name string) (err error) {
		c.Out, err = deps.Tool.EmbeddedPicture(ctx, name)
		return err
	})
}

// OSHash takes a file's OpenSubtitles hash.
type OSHash struct {
	Ref nodes.Ref
	Out string
}

// Kind is file.hash.
func (*OSHash) Kind() nodes.Kind { return nodes.KindFileHash }

func (c *OSHash) answer() []any { return []any{&c.Out} }

// Inputs implements Referring.
func (c *OSHash) Inputs() []nodes.Ref { return []nodes.Ref{c.Ref} }

// Run hashes it.
func (c *OSHash) Run(ctx context.Context, deps Deps) error {
	if deps.OSHash == nil {
		return errNotHere
	}
	return one(deps.Mapping, c.Ref, func(name string) (err error) {
		c.Out, err = deps.OSHash(ctx, name)
		return err
	})
}

// SubtitleTiming measures how far a subtitle is off a video's speech.
type SubtitleTiming struct {
	Ref      nodes.Ref
	Subtitle []byte
	Out      subtitlesync.Result
	OK       bool
}

// Kind is subtitle.timing.
func (*SubtitleTiming) Kind() nodes.Kind { return nodes.KindSubtitleTiming }

func (c *SubtitleTiming) answer() []any { return []any{&c.Out, &c.OK} }

// Inputs implements Referring.
func (c *SubtitleTiming) Inputs() []nodes.Ref { return []nodes.Ref{c.Ref} }

// Run decodes the audio and compares.
func (c *SubtitleTiming) Run(ctx context.Context, deps Deps) error {
	if deps.Syncer == nil {
		return errNotHere
	}
	return one(deps.Mapping, c.Ref, func(name string) error {
		c.Out, c.OK = deps.Syncer.Measure(ctx, name, c.Subtitle)
		return ctx.Err()
	})
}

// Copy places a file at a second path, verifying a byte copy; Out names the rung that did it.
type Copy struct {
	From, To nodes.Ref
	Size     int64
	Ladder   []string
	Out      string
}

// Kind is file.copy.
func (*Copy) Kind() nodes.Kind { return nodes.KindFileCopy }

func (c *Copy) answer() []any { return []any{&c.Out} }

// Run places it.
func (c *Copy) Run(ctx context.Context, deps Deps) error {
	if deps.Place == nil {
		return errNotHere
	}
	names, err := paths(deps.Mapping, []nodes.Ref{c.From, c.To})
	if err != nil {
		return err
	}
	c.Out, err = deps.Place(ctx, names[0], names[1], c.Size, c.Ladder)
	return err
}

func rootPath(mapping nodes.Mapping, root int64) (string, error) {
	name, found := mapping.Roots[root]
	if !found {
		return "", fmt.Errorf("%w: %d", nodes.ErrUnmapped, root)
	}
	return name, nil
}
