package app

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/nodes"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// versionWait bounds asking a tool which it is.
const versionWait = 10 * time.Second

// toolVersions is what answers each group of work on this machine; a node whose differs is given none of that group.
func toolVersions(ctx context.Context, runner mediatool.Runner) map[string]string {
	first := func(tool string, args ...string) string {
		ctx, cancel := context.WithTimeout(ctx, versionWait)
		defer cancel()
		out, err := runner.Run(ctx, tool, args...)
		if err != nil {
			return ""
		}
		line, _, _ := strings.Cut(string(out), "\n")
		return strings.TrimSpace(line)
	}
	probe := strconv.FormatInt(library.ProbeVersionCurrent, 10)
	return map[string]string{
		string(nodes.GroupScan):        probe,
		string(nodes.GroupProbe):       probe,
		string(nodes.GroupPictures):    strconv.Itoa(mediatool.PerceptualVersion) + "." + strconv.Itoa(library.PreviewVersion),
		string(nodes.GroupFingerprint): first("fpcalc", "-version"),
		string(nodes.GroupTranscode):   first("ffmpeg", "-version"),
		string(nodes.GroupFiles):       "1",
	}
}
