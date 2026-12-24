// Package audiofacts measures the facts internal/identify/audiotruth judges, one file at a time.
package audiofacts

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/identify/audiotruth"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/iogate"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// Measurer runs the audio measurements; both fields are required.
type Measurer struct {
	Meter mediatool.AudioMeter
	FS    fsx.FS
}

// Measure reads one audio file the probe has already described. An error means nothing about the file is known; a
// single measurement that fails leaves its own fact unknown. Each pass over the file takes its own turn on the disk.
func (m Measurer) Measure(ctx context.Context, filePath string, probed mediatool.Measured) (audiotruth.Facts, error) {
	facts := audiotruth.Facts{
		ContainerMs: probed.Duration.Milliseconds(), Lossless: mediatool.LosslessCodec(probed.AudioCodec),
		DSD: strings.HasPrefix(probed.AudioCodec, "dsd"), LossyOrigin: audiotruth.OriginUnknown, FlacMD5: audiotruth.MD5Unknown,
	}
	var report mediatool.DecodeReport
	err := onDisk(ctx, filePath, func() (decodeErr error) {
		report, decodeErr = m.Meter.DecodeAudio(ctx, filePath)
		return decodeErr
	})
	if err != nil {
		return facts, fmt.Errorf("audiofacts: %w", err)
	}
	if probed.SampleRate > 0 {
		facts.Decoded = true
		facts.DecodedMs = int64(float64(report.Samples) / float64(probed.SampleRate) * 1000)
		facts.SilenceMs, facts.DecodeErrors = report.Silence.Milliseconds(), report.Errors
	}
	// A short or complaining decode may be the share ending a read: only a file that reads to its end is judged.
	if facts.Truncated() || (facts.Lossless && facts.DecodeErrors > 0) {
		if err := m.readThrough(ctx, filePath); err != nil {
			return facts, fmt.Errorf("audiofacts: %w", err)
		}
	}
	if facts.Lossless {
		facts.LossyOrigin, facts.Slices = m.lossyOrigin(ctx, filePath, probed)
	} else {
		facts.LossyOrigin = audiotruth.OriginNone
	}
	if probed.AudioCodec == "flac" {
		facts.FlacMD5 = m.flacMD5(ctx, filePath, probed.BitDepth)
	}
	if err := ctx.Err(); err != nil {
		return facts, err
	}
	return facts, nil
}

func onDisk(ctx context.Context, filePath string, fn func() error) error {
	return iogate.OnDisk(ctx, "", []string{filePath}, fn)
}

func (m Measurer) readThrough(ctx context.Context, filePath string) error {
	return onDisk(ctx, filePath, func() error {
		file, err := m.FS.Open(filePath)
		if err != nil {
			return err
		}
		_, err = io.Copy(io.Discard, file)
		return errors.Join(err, file.Close())
	})
}

// lossyOrigin measures the slices in turn and stops at the first with real top end.
func (m Measurer) lossyOrigin(ctx context.Context, filePath string, probed mediatool.Measured) (audiotruth.Origin, []model.BandLevel) {
	length := probed.Duration.Seconds()
	if probed.SampleRate < audiotruth.MinSampleRate || length < audiotruth.MinLengthSeconds || strings.HasPrefix(probed.AudioCodec, "dsd") {
		return audiotruth.OriginUnknown, nil
	}
	downsample := probed.SampleRate > 48000
	var slices []model.BandLevel
	starts := audiotruth.SliceStarts(length)
	for _, start := range starts {
		one := model.BandLevel{Offset: start}
		mid, err := m.volume(ctx, filePath, start, mediatool.BandMid, downsample)
		if err != nil {
			return audiotruth.OriginUnknown, nil
		}
		one.MidDB = &mid
		if audiotruth.Readable(mid) {
			top, err := m.volume(ctx, filePath, start, mediatool.BandTop, downsample)
			if err != nil {
				return audiotruth.OriginUnknown, nil
			}
			one.TopDB = &top
		}
		slices = append(slices, one)
		if one.TopDB != nil && !audiotruth.SliceSuspect(mid, *one.TopDB) {
			break
		}
	}
	return audiotruth.JudgeSlices(slices), slices
}

func (m Measurer) volume(ctx context.Context, filePath string, start float64, band mediatool.Band, downsample bool) (float64, error) {
	var level float64
	err := onDisk(ctx, filePath, func() (volumeErr error) {
		level, volumeErr = m.Meter.MeanVolume(ctx, filePath, start, audiotruth.SliceSeconds, band, downsample)
		return volumeErr
	})
	return level, err
}

// measureTimeout bounds the checksum decode.
const measureTimeout = 15 * time.Minute

func (m Measurer) flacMD5(ctx context.Context, filePath string, bitDepth int) audiotruth.MD5State {
	stored, err := m.streamInfoMD5(filePath)
	if err != nil {
		return audiotruth.MD5Unknown
	}
	if stored == "" {
		return audiotruth.MD5Unset
	}
	bounded, cancel := context.WithTimeout(ctx, measureTimeout)
	defer cancel()
	var decoded string
	if err := onDisk(bounded, filePath, func() (hashErr error) {
		decoded, hashErr = m.Meter.PCMMD5(bounded, filePath, bitDepth)
		return hashErr
	}); err != nil {
		return audiotruth.MD5Unknown
	}
	if decoded != stored {
		return audiotruth.MD5Mismatch
	}
	return audiotruth.MD5OK
}

// streamInfoMD5 reads the checksum of a FLAC's STREAMINFO block, empty when the encoder wrote none. An ID3 tag some
// writers put in front is skipped.
func (m Measurer) streamInfoMD5(filePath string) (string, error) {
	if !strings.EqualFold(path.Ext(filePath), ".flac") {
		return "", errors.New("not a flac file")
	}
	file, err := m.FS.Open(filePath)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	head := make([]byte, 10)
	if _, err := io.ReadFull(file, head); err != nil {
		return "", err
	}
	if string(head[:3]) == "ID3" {
		size := int64(head[6]&0x7f)<<21 | int64(head[7]&0x7f)<<14 | int64(head[8]&0x7f)<<7 | int64(head[9]&0x7f)
		if _, err := io.CopyN(io.Discard, file, size); err != nil {
			return "", err
		}
		if _, err := io.ReadFull(file, head); err != nil {
			return "", err
		}
	}
	if string(head[:4]) != "fLaC" || head[4]&0x7f != 0 {
		return "", errors.New("no STREAMINFO block")
	}
	// Six bytes of the block are already in head; its checksum is the last 16 of its 34.
	rest := make([]byte, 34-2)
	if _, err := io.ReadFull(file, rest); err != nil {
		return "", err
	}
	sum := rest[len(rest)-16:]
	if strings.Trim(hex.EncodeToString(sum), "0") == "" {
		return "", nil
	}
	return hex.EncodeToString(sum), nil
}
