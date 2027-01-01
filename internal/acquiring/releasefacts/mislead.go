package releasefacts

import (
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/identify/score"
)

// leastKbps is the video bitrate under which a file of a source is unusually small for its size and codec, set below
// what genuine low-motion, animated and old material reaches. Size alone proves nothing, so it only notes.
var leastKbps = map[string]map[string]map[int]int64{
	"remux":  {"": {2160: 15000, 1080: 7000}},
	"bluray": {"": {2160: 3000, 1080: 800, 720: 500}, "new": {2160: 1000, 1080: 250, 720: 160}},
	"web":    {"": {2160: 2500, 1080: 600, 720: 350}, "new": {2160: 800, 1080: 200, 720: 130}},
}

// Contradictions is what a release name claims that the measured file does not bear out: fewer lines than named,
// another codec, or a video bitrate unusually small for the named source. videoKbps and measured values of 0 or "" are not known and not
// compared.
func Contradictions(releaseTitle, resolution, videoCodec string, videoKbps int64) []score.Contradiction {
	claims := parsetv.ParseClaims(releaseTitle)
	var found []score.Contradiction
	lines, _ := strconv.Atoi(strings.TrimRight(strings.ToLower(resolution), "pi"))
	// Below 720 the labels of one picture differ by cropping and region.
	if claims.Resolution >= 720 && lines > 0 && lines < claims.Resolution {
		found = append(found, score.Contradiction{Field: score.ClaimResolution, Claimed: strconv.Itoa(claims.Resolution) + "p", Measured: resolution})
	}
	// A codec other than the one named is another encode.
	if named, is := codecFamily(claims.VideoCodec), codecFamily(videoCodec); named != "" && is != "" && named != is {
		found = append(found, score.Contradiction{Field: score.ClaimCodec, Claimed: named, Measured: is})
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
	codecs := ""
	measured := codecFamily(videoCodec)
	if measured == "h265" || measured == "av1" {
		codecs = "new"
	}
	least, ok := leastKbps[kind][codecs][at]
	if !ok {
		least = leastKbps[kind][""][at]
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

// codecFamily is the codec as one spelling, empty for one that is not compared.
func codecFamily(codec string) string {
	switch strings.ToLower(codec) {
	case "h264", "x264", "avc":
		return "h264"
	case "h265", "x265", "hevc":
		return "h265"
	case "av1":
		return "av1"
	}
	return ""
}

// distrust takes back what only the name says of a file with other lines or another codec than named, so an upgrade is
// never won by it.
func distrust(facts *score.Facts) {
	if !slices.ContainsFunc(facts.Release.Contradicted, score.Contradiction.Disproves) {
		return
	}
	facts.File.Source, facts.File.ProperRepack, facts.File.Revision = "", false, 0
}
