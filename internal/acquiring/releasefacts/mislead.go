package releasefacts

import (
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/identify/score"
)

// leastKbps is the least video bitrate (h264) a source can have at a resolution; under it the name's source is not
// borne out, the file being an upscale or a transcode of something smaller. h265 and AV1 need less.
var leastKbps = map[string]map[int]int64{
	"remux":  {2160: 15000, 1080: 7000},
	"bluray": {2160: 3500, 1080: 1200, 720: 700},
	"web":    {2160: 3000, 1080: 800, 720: 450},
}

// efficientCodecShare is how much of h264's floor a newer codec needs.
const efficientCodecShare = 0.6

// Contradictions is what a release name claims that the measured file does not bear out: fewer lines than named, or a
// video bitrate no file of the named source holds. videoKbps and measured values of 0 or "" are not known and not
// compared.
func Contradictions(releaseTitle, resolution, videoCodec string, videoKbps int64) []score.Contradiction {
	claims := parsetv.ParseClaims(releaseTitle)
	var found []score.Contradiction
	lines, _ := strconv.Atoi(strings.TrimRight(strings.ToLower(resolution), "pi"))
	// Below 720 the labels of one picture differ by cropping and region.
	if claims.Resolution >= 720 && lines > 0 && lines < claims.Resolution {
		found = append(found, score.Contradiction{Field: score.ClaimResolution, Claimed: strconv.Itoa(claims.Resolution) + "p", Measured: resolution})
	}
	kind := ""
	switch {
	case claims.Remux:
		kind = "remux"
	case claims.Source == "bluray" || claims.Source == "bdrip" || claims.Source == "brrip":
		kind = "bluray"
	case claims.Source == "webdl" || claims.Source == "webrip" || claims.Source == "hdtv":
		kind = "web"
	}
	// The floor is the measured picture's: a file with fewer lines than named is already listed for that.
	at := claims.Resolution
	if lines > 0 && lines < at {
		at = lines
	}
	least := leastKbps[kind][at]
	switch strings.ToLower(videoCodec) {
	case "hevc", "h265", "x265", "av1":
		if kind != "remux" {
			least = int64(float64(least) * efficientCodecShare)
		}
	}
	if videoKbps > 0 && videoKbps < least {
		source := claims.Source
		if claims.Remux {
			source = "remux"
		}
		found = append(found, score.Contradiction{
			Field: score.ClaimBitrate, Claimed: source + " " + strconv.Itoa(at) + "p, at least " + strconv.FormatInt(least, 10) + " kbps",
			Measured: strconv.FormatInt(videoKbps, 10) + " kbps",
		})
	}
	return found
}

// distrust takes back what only the name says of a file whose name is contradicted, so an upgrade is never won by it.
func distrust(facts *score.Facts) {
	if len(facts.Release.Contradicted) == 0 {
		return
	}
	facts.File.Source, facts.File.ProperRepack, facts.File.Revision = "", false, 0
}
