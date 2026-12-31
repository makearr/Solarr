package works

import (
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/identify/releasename"
	"github.com/makearr/Solarr/internal/media"
)

// RecogniseVideoRelease lists what a video release name claims of its picture and sound; a dimension it does not state is left out.
func RecogniseVideoRelease(title string, release releasename.Release) []media.ReleaseClaim {
	claims := parsetv.ParseClaims(title)
	var out []media.ReleaseClaim
	add := func(key, value string) {
		if value != "" {
			out = append(out, media.ReleaseClaim{Key: key, Value: value})
		}
	}
	if claims.Resolution != 0 {
		add("resolution", strconv.Itoa(claims.Resolution)+"p")
	}
	add("source", claims.Source)
	if claims.Remux {
		add("remux", "yes")
	}
	add("video_codec", claims.VideoCodec)
	add("hdr", claims.HDR)
	add("audio_codec", claims.AudioCodec)
	add("channels", claims.AudioChannels)
	add("service", claims.Service)
	add("languages", strings.Join(claims.Languages, ", "))
	return append(out, RecogniseReleased(release)...)
}

// RecogniseReleased lists how a release name says it was released.
func RecogniseReleased(release releasename.Release) []media.ReleaseClaim {
	var out []media.ReleaseClaim
	add := func(key, value string) {
		if value != "" {
			out = append(out, media.ReleaseClaim{Key: key, Value: value})
		}
	}
	add("convention", string(release.Convention))
	add("group", release.Group)
	var revised []string
	for _, said := range []struct {
		is   bool
		word string
	}{{release.Revision.Real > 0, "REAL"}, {release.Revision.Proper, "PROPER"}, {release.Revision.Repack, "REPACK"}, {release.Revision.Rerip, "RERIP"}} {
		if said.is {
			revised = append(revised, said.word)
		}
	}
	if release.Revision.Version > 0 {
		revised = append(revised, "v"+strconv.Itoa(release.Revision.Version))
	}
	add("revision", strings.Join(revised, " "))
	if release.LastEpisode > 0 {
		add("episodes", strconv.Itoa(release.FirstEpisode)+"-"+strconv.Itoa(release.LastEpisode))
	}
	add("edition", release.Edition)
	add("cut", release.Cut)
	return out
}
