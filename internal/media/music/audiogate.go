package music

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"time"

	"github.com/makearr/Solarr/internal/identify/audiotruth"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// AudioGates is which of the import gates a library has on; Checks off measures nothing at import.
type AudioGates struct {
	Checks, Truncated, Silence, Corrupt bool
}

// AudioMeasurer measures one probed audio file; audiofacts.Measurer is it.
type AudioMeasurer interface {
	Measure(ctx context.Context, filePath string, probed mediatool.Measured) (audiotruth.Facts, error)
}

// AudioGate holds an arriving unit to its samples. Both fields are required.
type AudioGate struct {
	Measurer AudioMeasurer
	Gates    func(categoryID int64) AudioGates
}

// gateTimeout bounds one file's measurement at import; a file it runs out on passes as unknown.
const gateTimeout = 3 * time.Minute

// inspect measures a unit's audio files. It fails open: no tool, a timeout or an unreadable file refuses nothing.
func (g AudioGate) inspect(
	ctx context.Context, categoryID int64, unit inspect.Unit, tags Resolved, logger *slog.Logger,
) ([]model.Rejection, map[string][]model.BandLevel) {
	gates := g.Gates(categoryID)
	if !gates.Checks {
		return nil, nil
	}
	var rejections []model.Rejection
	lossy := map[string][]model.BandLevel{}
	for _, media := range unit.Media {
		file := model.FileRef{RelPath: media.RelPath}
		filePath, found := tags.Path(file)
		probed, measured := tags.MeasuredFor(file)
		if !found || !measured || IsVideoFile(media.RelPath) {
			continue
		}
		bounded, cancel := context.WithTimeout(ctx, gateTimeout)
		facts, err := g.Measurer.Measure(bounded, filePath, probed)
		cancel()
		if err != nil {
			logger.WarnContext(ctx, "the audio check could not measure a file", slog.String("file", media.RelPath), slog.Any("error", err))
			continue
		}
		if facts.LossyOrigin == audiotruth.OriginSuspect {
			lossy[media.RelPath] = facts.Slices
		}
		name := path.Base(media.RelPath)
		refuse := func(rule, got string) {
			rejections = append(rejections, model.Rejection{Rule: rule, Field: "audio", Got: got})
		}
		if gates.Truncated && facts.Truncated() {
			refuse(model.RuleAudioTruncated, fmt.Sprintf("%s: decodes %s of %s", name, minutes(facts.DecodedMs), minutes(facts.ContainerMs)))
		}
		if gates.Silence && facts.SilencePadded() {
			refuse(model.RuleAudioSilencePadded, fmt.Sprintf("%s: %s of %s is silent", name, minutes(facts.SilenceMs), minutes(facts.DecodedMs)))
		}
		if gates.Corrupt && facts.Corrupt() {
			refuse(model.RuleAudioCorrupt, fmt.Sprintf("%s: %d decode errors", name, facts.DecodeErrors))
		}
	}
	return rejections, lossy
}

func minutes(ms int64) string {
	seconds := (ms + 500) / 1000
	return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
}
