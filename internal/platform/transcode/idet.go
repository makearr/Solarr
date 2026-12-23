package transcode

import (
	"context"
	"strconv"
	"strings"
)

// idetFrames is how many frames the interlace check looks at: enough for idet to be sure, few enough to take seconds.
const idetFrames = 250

// IdetCounts reads the per-frame verdicts of ffmpeg's idet filter, printed by the metadata filter, and answers how many
// frames it called interlaced (top or bottom field first) and how many progressive.
func IdetCounts(output string) (interlaced, progressive int) {
	for _, line := range strings.Split(output, "\n") {
		name, value, found := strings.Cut(strings.TrimSpace(line), "=")
		if !found || name != "lavfi.idet.multiple.current_frame" {
			continue
		}
		switch value {
		case "tff", "bff":
			interlaced++
		case "progressive":
			progressive++
		}
	}
	return interlaced, progressive
}

// IdetVerdict says a video is interlaced when a tenth of the frames idet could decide, and at least ten, are.
func IdetVerdict(interlaced, progressive int) bool {
	return interlaced >= 10 && interlaced*10 >= interlaced+progressive
}

// DetectInterlaced runs idet over a short sample from the middle of the file and says whether its frames are interlaced.
func (s *Service) DetectInterlaced(ctx context.Context, path string, durationSeconds float64) (bool, error) {
	args := []string{"-hide_banner", "-nostdin", "-loglevel", "error"}
	if durationSeconds > 120 {
		args = append(args, "-ss", strconv.FormatFloat(durationSeconds/2, 'f', 0, 64))
	}
	args = append(args, "-protocol_whitelist", "file", "-i", path, "-an", "-sn", "-dn", "-frames:v", strconv.Itoa(idetFrames), "-vf", "idet,metadata=mode=print:file=-", "-f", "null", "-")
	output, err := s.runner.Run(ctx, ffmpeg, args...)
	if err != nil {
		return false, err
	}
	interlaced, progressive := IdetCounts(string(output))
	return IdetVerdict(interlaced, progressive), nil
}
