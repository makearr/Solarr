package score

import "testing"

// The rule the profile editor's "Rank x265 below HD" pick writes (web/src/lib/qualityRules.ts).
func TestTheEditorsX265RuleMatchesHDWithoutHDROnly(t *testing.T) {
	document := `{"scoring":[{"name":"x","score":-10,"specs":[{"field":"video_codec","eq":"h265","required":true},
		{"field":"resolution","eq":"2160p","negate":true,"required":true},{"field":"hdr","matches":".","negate":true,"required":true}]}]}`
	profile, err := Parse([]byte(document))
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range []struct {
		codec, resolution, hdr string
		want                   bool
	}{
		{"h265", "1080p", "", true}, {"h265", "720p", "", true}, {"h264", "1080p", "", false},
		{"h265", "2160p", "", false}, {"h265", "1080p", "dolby-vision", false}, {"h265", "1080p", "hdr10", false},
	} {
		facts := Facts{File: FileFacts{VideoCodec: run.codec, Resolution: run.resolution, HDR: run.hdr}}
		if got := scoringRuleMatches(profile.Scoring[0], facts, nil); got != run.want {
			t.Errorf("%s %s %q: %v, want %v", run.codec, run.resolution, run.hdr, got, run.want)
		}
	}
}
