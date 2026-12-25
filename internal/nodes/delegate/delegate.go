// Package delegate puts the broker behind the interfaces jobs already take: a read of a library file becomes an errand,
// a file under no root folder (downloads, staging, temporary files) is read here as before.
package delegate

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/makearr/Solarr/internal/identify/subtitlesync"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/nodes/runner"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/platform/transcode"
	"github.com/makearr/Solarr/internal/service/transcoder"
)

// Seam is where errands go; both are asked on every call, so it may be built before the settings are read.
type Seam struct {
	// Broker is nil until there is one, and then everything runs here.
	Broker func() *nodes.Broker
	// Roots are the root folders by id.
	Roots func() map[int64]string
	// Sweeping holds which node walks which root, so that node reads the tags of what it finds; nil keeps none.
	Sweeping *sync.Map
	// Hardware is what a node can encode with; the built-in node's is this machine's.
	Hardware func(node int64) transcoder.Hardware
}

// operation is one errand to be: what it is and which call does it.
type operation struct {
	group nodes.Group
	write bool
	call  runner.Call
	deps  runner.Deps
}

func (s Seam) mapping() (nodes.Mapping, *nodes.Broker) {
	if s.Broker == nil || s.Roots == nil {
		return nodes.Mapping{}, nil
	}
	broker := s.Broker()
	if broker == nil {
		return nodes.Mapping{}, nil
	}
	return nodes.Mapping{Roots: s.Roots()}, broker
}

func (s Seam) errand(ctx context.Context, broker *nodes.Broker, root int64, first string, count int, op operation) error {
	one := nodes.Errand{
		ID:   fmt.Sprintf("%s:%d:%d:%s", op.call.Kind(), root, count, first),
		Kind: op.call.Kind(), Group: op.group, Root: root, NeedsWrite: op.write,
		// Only reading can be done on a copy of the file.
		Transferable: !op.write && op.group != nodes.GroupFiles,
		Run:          func(ctx context.Context) error { return op.call.Run(ctx, op.deps) },
		Work:         op.call,
	}
	if s.Sweeping != nil && op.group == nodes.GroupScan {
		if node, found := s.Sweeping.Load(root); found {
			one.PreferNode, _ = node.(int64)
		}
	}
	return broker.Do(ctx, one)
}

// single delegates work on one file; handled is false for a file under no root folder.
func (s Seam) single(ctx context.Context, name string, build func(nodes.Ref) operation) (handled bool, err error) {
	mapping, broker := s.mapping()
	if broker == nil {
		return false, nil
	}
	ref, found := mapping.Ref(name)
	if !found {
		return false, nil
	}
	op := build(ref)
	op.deps.Mapping = mapping
	return true, s.errand(ctx, broker, ref.Root, ref.Rel, 1, op)
}

// batch delegates a list of files, one errand per root, and hands the answers back in the order asked; files under no
// root are read here. A failing part fails the batch, as the tool itself would.
func batch[T any](ctx context.Context, s Seam, names []string, local func(context.Context, []string) ([]T, error),
	build func([]nodes.Ref, []int) (operation, func() []T),
) ([]T, error) {
	mapping, broker := s.mapping()
	if broker == nil {
		return local(ctx, names)
	}
	var here []int
	var roots []int64
	refs := map[int64][]nodes.Ref{}
	at := map[int64][]int{}
	for index, name := range names {
		ref, found := mapping.Ref(name)
		if !found {
			here = append(here, index)
			continue
		}
		if _, known := refs[ref.Root]; !known {
			roots = append(roots, ref.Root)
		}
		refs[ref.Root], at[ref.Root] = append(refs[ref.Root], ref), append(at[ref.Root], index)
	}
	if len(roots) == 0 {
		return local(ctx, names)
	}

	out := make([]T, len(names))
	var failures []error
	var mu sync.Mutex
	var running sync.WaitGroup
	part := func(indexes []int, answer func() ([]T, error)) {
		running.Go(func() {
			got, err := answer()
			mu.Lock()
			defer mu.Unlock()
			if err == nil && len(got) != len(indexes) {
				err = fmt.Errorf("delegate: %d answers for %d files", len(got), len(indexes))
			}
			if err != nil {
				failures = append(failures, err)
				return
			}
			for position, index := range indexes {
				out[index] = got[position]
			}
		})
	}
	for _, root := range roots {
		op, answers := build(refs[root], at[root])
		op.deps.Mapping = mapping
		part(at[root], func() ([]T, error) {
			err := s.errand(ctx, broker, root, refs[root][0].Rel, len(refs[root]), op)
			return answers(), err
		})
	}
	if len(here) > 0 {
		rest := make([]string, len(here))
		for position, index := range here {
			rest[position] = names[index]
		}
		part(here, func() ([]T, error) { return local(ctx, rest) })
	}
	running.Wait()
	if len(failures) > 0 {
		return nil, errors.Join(failures...)
	}
	return out, nil
}

// Tool is the media tool with every read of a library file going through the broker.
type Tool struct {
	*mediatool.Subprocess
	seam Seam
	// reading is the group a tag read counts as.
	reading nodes.Group
}

// Tool wraps the local tool, which the built-in node runs the errands with.
func (s Seam) Tool(local *mediatool.Subprocess) *Tool {
	return &Tool{Subprocess: local, seam: s, reading: nodes.GroupProbe}
}

// Scanning is the tool as a library scan uses it.
func (t *Tool) Scanning() *Tool {
	scanning := *t
	scanning.reading = nodes.GroupScan
	return &scanning
}

func (t *Tool) deps() runner.Deps { return runner.Deps{Tool: t.Subprocess} }

// ReadTags implements mediatool.Tool.
func (t *Tool) ReadTags(ctx context.Context, names []string) ([]mediatool.Probe, error) {
	probes, err := batch(ctx, t.seam, names, t.Subprocess.ReadTags, func(refs []nodes.Ref, _ []int) (operation, func() []mediatool.Probe) {
		call := &runner.ReadTags{Refs: refs}
		return operation{group: t.reading, call: call, deps: t.deps()}, func() []mediatool.Probe { return call.Out }
	})
	// Results are matched to what was asked, whichever way the path is spelled where it ran.
	for index := range probes {
		probes[index].Path = names[index]
	}
	return probes, err
}

// Fingerprint implements mediatool.Tool.
func (t *Tool) Fingerprint(ctx context.Context, names []string) ([]mediatool.Fingerprint, error) {
	prints, err := batch(ctx, t.seam, names, t.Subprocess.Fingerprint, func(refs []nodes.Ref, _ []int) (operation, func() []mediatool.Fingerprint) {
		call := &runner.Fingerprint{Refs: refs}
		return operation{group: nodes.GroupFingerprint, call: call, deps: t.deps()}, func() []mediatool.Fingerprint { return call.Out }
	})
	for index := range prints {
		prints[index].Path = names[index]
	}
	return prints, err
}

// WriteTags implements mediatool.Tool.
func (t *Tool) WriteTags(ctx context.Context, edits []mediatool.TagEdit) ([]mediatool.TagResult, error) {
	names := make([]string, len(edits))
	for index, edit := range edits {
		names[index] = edit.Path
	}
	// The files under no root keep their edits by path.
	byPath := map[string][]mediatool.TagEdit{}
	for _, edit := range edits {
		byPath[edit.Path] = append(byPath[edit.Path], edit)
	}
	local := func(ctx context.Context, rest []string) ([]mediatool.TagResult, error) {
		if len(rest) == len(edits) {
			return t.Subprocess.WriteTags(ctx, edits)
		}
		taken := map[string]int{}
		picked := make([]mediatool.TagEdit, len(rest))
		for index, name := range rest {
			picked[index] = byPath[name][taken[name]]
			taken[name]++
		}
		return t.Subprocess.WriteTags(ctx, picked)
	}
	if len(edits) == 0 {
		return t.Subprocess.WriteTags(ctx, edits)
	}
	return batch(ctx, t.seam, names, local, func(refs []nodes.Ref, at []int) (operation, func() []mediatool.TagResult) {
		picked := make([]mediatool.TagEdit, len(at))
		write := false
		for position, index := range at {
			picked[position], write = edits[index], write || !edits[index].Dry
		}
		call := &runner.WriteTags{Refs: refs, Edits: picked}
		return operation{group: nodes.GroupFiles, write: write, call: call, deps: t.deps()}, func() []mediatool.TagResult { return call.Out }
	})
}

// AudioStreamMD5 implements mediatool.Tool.
func (t *Tool) AudioStreamMD5(ctx context.Context, name string) (string, error) {
	var call *runner.AudioStreamMD5
	handled, err := t.seam.single(ctx, name, func(ref nodes.Ref) operation {
		call = &runner.AudioStreamMD5{Ref: ref}
		return operation{group: nodes.GroupFiles, call: call, deps: t.deps()}
	})
	if !handled {
		return t.Subprocess.AudioStreamMD5(ctx, name)
	}
	return call.Out, err
}

// PCMMD5 hashes a file's decoded audio.
func (t *Tool) PCMMD5(ctx context.Context, name string, bitDepth int) (string, error) {
	var call *runner.PCMMD5
	handled, err := t.seam.single(ctx, name, func(ref nodes.Ref) operation {
		call = &runner.PCMMD5{Ref: ref, BitDepth: bitDepth}
		return operation{group: nodes.GroupProbe, call: call, deps: t.deps()}
	})
	if !handled {
		return t.Subprocess.PCMMD5(ctx, name, bitDepth)
	}
	return call.Out, err
}

// DecodeAudio decodes a whole audio file.
func (t *Tool) DecodeAudio(ctx context.Context, name string) (mediatool.DecodeReport, error) {
	var call *runner.DecodeAudio
	handled, err := t.seam.single(ctx, name, func(ref nodes.Ref) operation {
		call = &runner.DecodeAudio{Ref: ref}
		return operation{group: nodes.GroupProbe, call: call, deps: t.deps()}
	})
	if !handled {
		return t.Subprocess.DecodeAudio(ctx, name)
	}
	return call.Out, err
}

// MeanVolume measures a stretch of audio.
func (t *Tool) MeanVolume(ctx context.Context, name string, start, seconds float64, band mediatool.Band, downsample bool) (float64, error) {
	var call *runner.MeanVolume
	handled, err := t.seam.single(ctx, name, func(ref nodes.Ref) operation {
		call = &runner.MeanVolume{Ref: ref, Start: start, Seconds: seconds, Band: band, Downsample: downsample}
		return operation{group: nodes.GroupProbe, call: call, deps: t.deps()}
	})
	if !handled {
		return t.Subprocess.MeanVolume(ctx, name, start, seconds, band, downsample)
	}
	return call.Out, err
}

// AudioFingerprint takes a file's raw fingerprint.
func (t *Tool) AudioFingerprint(ctx context.Context, name string) (mediatool.AudioFingerprint, error) {
	var call *runner.AudioFingerprint
	handled, err := t.seam.single(ctx, name, func(ref nodes.Ref) operation {
		call = &runner.AudioFingerprint{Ref: ref}
		return operation{group: nodes.GroupFingerprint, call: call, deps: t.deps()}
	})
	if !handled {
		return t.Subprocess.AudioFingerprint(ctx, name)
	}
	return call.Out, err
}

// PerceptualHash hashes a video's pictures.
func (t *Tool) PerceptualHash(ctx context.Context, name string) (mediatool.VideoHash, error) {
	var call *runner.PerceptualHash
	handled, err := t.seam.single(ctx, name, func(ref nodes.Ref) operation {
		call = &runner.PerceptualHash{Ref: ref}
		return operation{group: nodes.GroupPictures, call: call, deps: t.deps()}
	})
	if !handled {
		return t.Subprocess.PerceptualHash(ctx, name)
	}
	return call.Out, err
}

// HashAndPreview hashes a video and makes its previews.
func (t *Tool) HashAndPreview(ctx context.Context, name string, previews bool) (mediatool.VideoHash, mediatool.Preview, error) {
	var call *runner.HashAndPreview
	handled, err := t.seam.single(ctx, name, func(ref nodes.Ref) operation {
		call = &runner.HashAndPreview{Ref: ref, Previews: previews}
		return operation{group: nodes.GroupPictures, call: call, deps: t.deps()}
	})
	if !handled {
		return t.Subprocess.HashAndPreview(ctx, name, previews)
	}
	return call.Hash, call.Preview, err
}

// StashPhash takes a video's Stash phash.
func (t *Tool) StashPhash(ctx context.Context, name string) (uint64, error) {
	var call *runner.StashPhash
	handled, err := t.seam.single(ctx, name, func(ref nodes.Ref) operation {
		call = &runner.StashPhash{Ref: ref}
		return operation{group: nodes.GroupPictures, call: call, deps: t.deps()}
	})
	if !handled {
		return t.Subprocess.StashPhash(ctx, name)
	}
	return call.Out, err
}

// DecodeTail checks that the end of a file decodes; with nobody to check, nothing is decided about the file.
func (t *Tool) DecodeTail(ctx context.Context, name string, duration time.Duration) error {
	handled, err := t.seam.single(ctx, name, func(ref nodes.Ref) operation {
		return operation{group: nodes.GroupProbe, call: &runner.DecodeTail{Ref: ref, Duration: duration}, deps: t.deps()}
	})
	if !handled {
		return t.Subprocess.DecodeTail(ctx, name, duration)
	}
	if errors.Is(err, nodes.ErrNoRunner) {
		return fmt.Errorf("%w: %w", mediatool.ErrTailUndecided, err)
	}
	return err
}

// EmbeddedPicture extracts the picture a file carries.
func (t *Tool) EmbeddedPicture(ctx context.Context, name string) ([]byte, error) {
	var call *runner.EmbeddedPicture
	handled, err := t.seam.single(ctx, name, func(ref nodes.Ref) operation {
		call = &runner.EmbeddedPicture{Ref: ref}
		return operation{group: nodes.GroupPictures, call: call, deps: t.deps()}
	})
	if !handled {
		return t.Subprocess.EmbeddedPicture(ctx, name)
	}
	return call.Out, err
}

// OSHash takes a file's OpenSubtitles hash through the broker; local does it here.
func (s Seam) OSHash(local func(ctx context.Context, name string) (string, error)) func(context.Context, string) (string, error) {
	return func(ctx context.Context, name string) (string, error) {
		var call *runner.OSHash
		handled, err := s.single(ctx, name, func(ref nodes.Ref) operation {
			call = &runner.OSHash{Ref: ref}
			return operation{group: nodes.GroupProbe, call: call, deps: runner.Deps{OSHash: local}}
		})
		if !handled {
			return local(ctx, name)
		}
		return call.Out, err
	}
}

// Syncer is the subtitle timing check through the broker.
type Syncer struct {
	Seam  Seam
	Local runner.Syncer
}

// Measure implements the subtitle service's Syncer.
func (s Syncer) Measure(ctx context.Context, videoPath string, subtitle []byte) (subtitlesync.Result, bool) {
	var call *runner.SubtitleTiming
	handled, err := s.Seam.single(ctx, videoPath, func(ref nodes.Ref) operation {
		call = &runner.SubtitleTiming{Ref: ref, Subtitle: subtitle}
		return operation{group: nodes.GroupProbe, call: call, deps: runner.Deps{Syncer: s.Local}}
	})
	if !handled {
		return s.Local.Measure(ctx, videoPath, subtitle)
	}
	return call.Out, call.OK && err == nil
}

// Place runs a copy step through the broker when both files are under root folders; local does it here.
func Place[M ~string](s Seam, local func(ctx context.Context, sourcePath, destPath string, sizeBytes int64, ladder []M) (M, error),
) func(context.Context, string, string, int64, []M) (M, error) {
	return func(ctx context.Context, sourcePath, destPath string, sizeBytes int64, ladder []M) (M, error) {
		mapping, broker := s.mapping()
		if broker == nil {
			return local(ctx, sourcePath, destPath, sizeBytes, ladder)
		}
		from, fromKnown := mapping.Ref(sourcePath)
		to, toKnown := mapping.Ref(destPath)
		if !fromKnown || !toKnown {
			return local(ctx, sourcePath, destPath, sizeBytes, ladder)
		}
		call := &runner.Copy{From: from, To: to, Size: sizeBytes, Ladder: make([]string, len(ladder))}
		for index, method := range ladder {
			call.Ladder[index] = string(method)
		}
		deps := runner.Deps{Mapping: mapping, Place: func(ctx context.Context, sourcePath, destPath string, sizeBytes int64, names []string) (string, error) {
			methods := make([]M, len(names))
			for index, name := range names {
				methods[index] = M(name)
			}
			used, err := local(ctx, sourcePath, destPath, sizeBytes, methods)
			return string(used), err
		}}
		err := broker.Do(ctx, nodes.Errand{
			ID:   fmt.Sprintf("%s:%d:1:%s", call.Kind(), to.Root, to.Rel),
			Kind: call.Kind(), Group: nodes.GroupFiles, Root: to.Root, Also: from.Root, NeedsWrite: true, SizeBytes: sizeBytes,
			Run: func(ctx context.Context) error { return call.Run(ctx, deps) }, Work: call,
		})
		return M(call.Out), err
	}
}

// Convert has a conversion made where a node takes it; a source or work folder under no root is converted here.
// A lost node is not tried again: the file is dispatched anew. assigned is told which node has it.
func (s Seam) Convert(ctx context.Context, id int64, conversion transcoder.Conversion, assigned func(node int64),
	local func(context.Context, transcoder.Order, []transcode.Accel, transcoder.Hooks) (transcoder.Product, error),
) (transcoder.Product, error) {
	mapping, broker := s.mapping()
	order := conversion.Order
	var from nodes.Ref
	var work int64
	known := false
	if broker != nil {
		from, known = mapping.Ref(order.Source)
		var found bool
		work, found = rootID(mapping, order.WorkDir)
		known = known && found
	}
	if !known {
		if assigned != nil {
			assigned(0)
		}
		return local(ctx, order, conversion.Engines, conversion.Hooks)
	}
	call := &runner.Transcode{Source: from, Work: work, Order: order, Engines: conversion.Engines, Hooks: conversion.Hooks}
	// The node names its own paths; the instance's stay here.
	call.Order.Source, call.Order.WorkDir = "", ""
	deps := runner.Deps{Mapping: mapping, Convert: local}
	err := broker.Do(ctx, nodes.Errand{
		ID:   fmt.Sprintf("%s:%d", nodes.KindTranscodeProduce, id),
		Kind: nodes.KindTranscodeProduce, Group: nodes.GroupTranscode, Root: work, Also: from.Root,
		LanesOn: func(node int64) []string {
			lanes := conversion.Lanes(s.Hardware(node))
			names := make([]string, len(lanes))
			for index, lane := range lanes {
				names[index] = string(lane)
			}
			return names
		},
		NeedsWrite: true, Transferable: true, SizeBytes: order.SourceBytes, Once: true,
		Run: func(ctx context.Context) error { return call.Run(ctx, deps) }, Work: call,
		Assigned: func(node int64, lane string) {
			call.Order.Lane = transcoder.Lane(lane)
			if assigned != nil {
				assigned(node)
			}
		},
	})
	if err != nil {
		return transcoder.Product{}, err
	}
	product := call.Out
	product.Output = ""
	if call.Result.Rel != "" {
		if product.Output, err = mapping.Path(call.Result); err != nil {
			return transcoder.Product{}, err
		}
	}
	return product, nil
}

// Comics is the comic page reader with library files read through the broker.
type Comics struct {
	Seam  Seam
	Local transcoder.ComicProber
}

// ProbeComic implements transcoder.ComicProber.
func (c Comics) ProbeComic(ctx context.Context, name string) (transcoder.ComicFacts, error) {
	var call *runner.ComicPages
	handled, err := c.Seam.single(ctx, name, func(ref nodes.Ref) operation {
		call = &runner.ComicPages{Ref: ref}
		return operation{group: nodes.GroupProbe, call: call, deps: runner.Deps{Comics: c.Local}}
	})
	if !handled {
		return c.Local.ProbeComic(ctx, name)
	}
	return call.Out, err
}
