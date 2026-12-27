package transcoder

import (
	"context"
	"path"
	"strconv"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/transcode"
)

// The samples: how many, how long each at least and at most, and how many times their length a video must have to be worth sampling.
const (
	sampleCount       = 3
	sampleSeconds     = 15
	sampleMaxSeconds  = 60
	sampleWorthwhile  = 10
	sampleLowersAt    = 0.9
	sampleGivesUpAt   = 0.8
	hardlySmallerFrom = 0.95
)

// SourceDecoder decodes a stream in full and counts what is wrong with it.
type SourceDecoder interface {
	DecodeErrors(ctx context.Context, path string, stream int) (int, error)
}

// sourceDamage decodes the original's sound when the setup asks: a damaged file would be converted into a clean-looking one.
func (s *Service) sourceDamage(ctx context.Context, run *fileRun) ([]Reason, error) {
	decoder, able := s.Prober.(SourceDecoder)
	if !able || !run.setup().Check.DecodeSource || !run.plan.EncodesAudio || run.override.Force {
		return nil, nil
	}
	var damaged []Reason
	for _, stream := range run.plan.Audio {
		if stream.Action != ActionEncode {
			continue
		}
		complaints, err := decoder.DecodeErrors(ctx, run.abs, stream.Index)
		if err != nil {
			return nil, err
		}
		if complaints > 0 {
			damaged = append(damaged, Reason{Code: ReasonSourceDamaged, Stream: stream.Index, Have: strconv.Itoa(complaints)})
		}
	}
	return damaged, nil
}

// sampleLength is how long one sample is, 0 when the conversion is not worth sampling or its size is known beforehand.
func sampleLength(run *fileRun) float64 {
	encode := run.setup().Encode
	if !encode.SampleFirst || !run.plan.EncodesVideo || encode.RateMode != "quality" {
		return 0
	}
	// A sample opens with a keyframe, so it must be as long as the distance between two to weigh them right.
	length := float64(min(max(sampleSeconds, encode.KeyframeSeconds), sampleMaxSeconds))
	if run.source.Duration.Seconds() < length*sampleCount*sampleWorthwhile {
		return 0
	}
	return length
}

// fittingPass encodes samples and goes down the ladder until the size they promise passes the checks; failures say that
// even the last pass would not. Samples that cannot be made leave the pass as it was.
func (s *Service) fittingPass(ctx context.Context, run *fileRun, engines []transcode.Accel, pass PassSettings, hooks Hooks) (PassSettings, []Reason, error) {
	length := sampleLength(run)
	if length == 0 || len(engines) == 0 {
		return pass, nil, nil
	}
	for {
		bytes, sampled, err := s.promisedSize(ctx, run, engines[0], pass, length)
		if err != nil || !sampled {
			return pass, nil, err
		}
		failures := s.promisedFailures(run, bytes, sampleLowersAt)
		s.Logger.Info("transcode: samples encoded", "id", run.item.MediaObjectID, "file", run.relPath, "pass", pass.Pass, "engine", engines[0],
			"original_bytes", run.info.Size, "promised_bytes", bytes, "failures", failures)
		if len(failures) == 0 {
			return pass, nil, nil
		}
		next, laddered := NextPass(run.setup(), run.plan, pass, failures)
		if !laddered {
			if run.override.Force {
				return pass, nil, nil
			}
			return pass, s.promisedFailures(run, bytes, sampleGivesUpAt), nil
		}
		pass = next
		state := AfterRefused(itemStateOf(run.item), failures, next, true)
		run.item.Pass = int64(state.Pass)
		if err := hooks.Laddered(ctx, state); err != nil {
			return pass, nil, err
		}
	}
}

// promisedFailures applies the size checks to a promised size, scaled down by how far samples may be off.
func (s *Service) promisedFailures(run *fileRun, bytes int64, certainty float64) []Reason {
	original := run.source
	original.SizeBytes = run.info.Size
	promised := transcode.File{Duration: original.Duration, SizeBytes: int64(float64(bytes) * certainty)}
	var out Outcome
	checkSize(&out, original, promised, run.target, run.setup(), run.plan)
	if len(out.Failures) == 0 && run.setup().Check.Smaller && float64(bytes) > float64(original.SizeBytes)*hardlySmallerFrom {
		out.Failures = []Reason{{Code: ReasonHardlySmaller, Stream: -1, Have: percent(float64(bytes) / float64(original.SizeBytes))}}
	}
	return out.Failures
}

// promisedSize encodes the samples with the pass's settings and answers the size the whole result would have.
func (s *Service) promisedSize(ctx context.Context, run *fileRun, engine transcode.Accel, pass PassSettings, length float64) (bytes int64, sampled bool, err error) {
	output := path.Join(run.workRoot().Path, library.RecycleBinDirectory, WorkDirectory, strconv.FormatInt(run.item.MediaObjectID, 10)+".sample.mkv")
	if err := s.FS.MkdirAll(path.Dir(output), 0o755); err != nil {
		return 0, false, err
	}
	defer s.discard(output)
	lane := run.plan.Lane(engine)
	release, err := s.acquireLane(ctx, lane, run.progress)
	if err != nil {
		return 0, false, err
	}
	defer release()
	build := func(fullGPU bool) transcode.ConvertSpec {
		return DropAbsentFilters(sampleSpec(BuildSpec(BuildInput{
			File: run.source, Plan: run.plan, Target: run.target, Setup: run.setup(), Pass: pass, Encoder: s.supportOf(run, engine),
			Device: s.device(engine), FullGPU: fullGPU, Tolerant: run.item.Attempts > 0, Input: run.abs, Output: output,
		})), s.availableFilters())
	}
	steps := specSteps(run, engine, build)
	var video int64
	duration := run.source.Duration.Seconds()
	for sample := 1; sample <= sampleCount; sample++ {
		start := duration*float64(sample)/(sampleCount+1) - length/2
		size, ok := int64(0), false
		for len(steps) > 0 && !ok {
			spec := steps[0]
			spec.Start, spec.Length = start, length
			if size, ok = s.encodeSample(ctx, spec, lane, output); !ok {
				steps = steps[1:]
			}
			if ctx.Err() != nil {
				return 0, false, ctx.Err()
			}
		}
		if !ok {
			// The full conversion finds out what is wrong and records it.
			return 0, false, nil
		}
		video += size
		run.progress.Beat()
	}
	var sound float64
	for _, stream := range run.plan.Audio {
		sound += float64(stream.BitrateKbps) * pass.BitrateScale() * 1000 / 8 * duration
	}
	return int64(float64(video)/(sampleCount*length)*duration + sound), true, nil
}

// sampleSpec leaves only the encoded picture of a conversion.
func sampleSpec(spec transcode.ConvertSpec) transcode.ConvertSpec {
	spec.Container, spec.Audio, spec.Subtitles, spec.Covers, spec.KeepFonts, spec.Tags = "mkv", nil, nil, nil, nil, nil
	return spec
}

// encodeSample runs one sample and answers its size; false when this way of encoding does not work.
func (s *Service) encodeSample(ctx context.Context, spec transcode.ConvertSpec, lane Lane, output string) (int64, bool) {
	args, err := transcode.ConvertArgs(spec)
	if err != nil {
		return 0, false
	}
	process, err := s.Starter.Start(ctx, args, func(transcode.Progress) {}, s.ScratchDir)
	if err != nil {
		return 0, false
	}
	untrack := s.Slots.Track(lane, process)
	err = process.Wait()
	untrack()
	if err != nil {
		return 0, false
	}
	info, err := s.FS.Stat(output)
	return info.Size, err == nil && info.Size > 0
}
