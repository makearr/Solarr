package mediatool

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// audioHashTimeout bounds one pass over a whole file: a long hi-res file on a busy share takes minutes.
const audioHashTimeout = 10 * time.Minute

// AudioStreamMD5 hashes the compressed audio packets of a file, stream copy and no decode, so tags and pictures do not count.
func (s *Subprocess) AudioStreamMD5(ctx context.Context, path string) (string, error) {
	if err := s.runner.Lookup(ffmpegBinary); err != nil {
		return "", err
	}
	select {
	case s.slots <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-s.slots }()
	bounded, cancel := context.WithTimeout(ctx, audioHashTimeout)
	defer cancel()
	output, err := s.runner.Run(bounded, ffmpegBinary,
		"-v", "error", "-protocol_whitelist", "file", "-i", path, "-map", "0:a", "-c", "copy", "-f", "md5", "-")
	if err != nil {
		return "", fmt.Errorf("mediatool: audio hash %s: %w", path, err)
	}
	sum, found := strings.CutPrefix(strings.TrimSpace(string(output)), "MD5=")
	if !found || sum == "" {
		return "", fmt.Errorf("mediatool: audio hash %s: unexpected output", path)
	}
	return sum, nil
}
