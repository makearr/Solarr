package subtitlefile_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/identify/subtitlefile"
)

// srt is a subtitle of count cues spread over 40 minutes, every every-th one with extra before its words.
func srt(count, every int, extra, words string) []byte {
	var out strings.Builder
	step := 40 * time.Minute / time.Duration(count)
	stamp := func(at time.Duration) string {
		return fmt.Sprintf("%02d:%02d:%02d,000", int(at.Hours()), int(at.Minutes())%60, int(at.Seconds())%60)
	}
	for index := range count {
		text := words
		if every > 0 && index%every == 0 {
			text = extra + " " + words
		}
		fmt.Fprintf(&out, "%d\r\n%s --> %s\r\n%s\r\n\r\n", index+1, stamp(time.Duration(index)*step), stamp(time.Duration(index+1)*step), text)
	}
	return []byte(out.String())
}

func TestRead(t *testing.T) {
	ass := "[Events]\nDialogue: 0,0:00:01.00,0:00:02.50,Default,,0,0,0,,{\\i1}(door slams){\\i0}\\Nhello\nDialogue: 0,0:01:00.00,0:01:02.00,Default,,0,0,0,,Fine, thanks\n"
	for name, test := range map[string]struct {
		data []byte
		want subtitlefile.Content
	}{
		"srt with descriptions": {srt(100, 10, "[phone rings]", "Hello."), subtitlefile.Content{Cues: 100, Described: 10, End: 40 * time.Minute}},
		"speaker labels":        {srt(100, 4, "ANNA:", "Hello."), subtitlefile.Content{Cues: 100, Described: 25, End: 40 * time.Minute}},
		"ass":                   {[]byte(ass), subtitlefile.Content{Cues: 2, Described: 1, End: 62 * time.Second}},
		"a picture subtitle":    {[]byte("\x00\x01binary"), subtitlefile.Content{}},
	} {
		if got := subtitlefile.Read(test.data); got != test.want {
			t.Errorf("%s: Read = %+v, want %+v", name, got, test.want)
		}
	}
}

func TestChoose(t *testing.T) {
	en := subtitlefile.Track{Language: "en", Format: "srt"}
	forced := subtitlefile.Track{Language: "en", Format: "srt", Forced: true}
	hearing := subtitlefile.Track{Language: "en", Format: "srt", HearingImpaired: true}
	full := srt(500, 0, "", "Hello.")
	sdh := srt(520, 5, "[music]", "Hello.")
	few := srt(40, 0, "", "Bonjour.")
	other := srt(480, 0, "", "Hi there.")
	kept := func(track subtitlefile.Track) subtitlefile.Choice { return subtitlefile.Choice{Track: track} }
	left := func(track subtitlefile.Track, why subtitlefile.Reason) subtitlefile.Choice {
		return subtitlefile.Choice{Track: track, Left: why}
	}
	for name, test := range map[string]struct {
		policy subtitlefile.Policy
		files  []subtitlefile.File
		want   []subtitlefile.Choice
	}{
		"content tells three of one language apart": {
			files: []subtitlefile.File{{Track: en, Data: full}, {Track: en, Data: sdh}, {Track: en, Data: few}},
			want:  []subtitlefile.Choice{kept(en), left(hearing, subtitlefile.HearingUnused), kept(forced)},
		},
		"identical content once": {
			files: []subtitlefile.File{{Track: en, Data: full}, {Track: en, Data: full}},
			want:  []subtitlefile.Choice{kept(en), left(en, subtitlefile.Identical)},
		},
		"two nothing tells apart are numbered": {
			files: []subtitlefile.File{{Track: en, Data: full}, {Track: en, Data: other}},
			want:  []subtitlefile.Choice{kept(en), {Track: en, Number: 2}},
		},
		"the only one for the hearing impaired is kept": {
			files: []subtitlefile.File{{Track: hearing, Data: sdh}},
			want:  []subtitlefile.Choice{kept(hearing)},
		},
		"name first: a marked file is not read": {
			files: []subtitlefile.File{{Track: en, Data: few}, {Track: hearing, Data: full}},
			want:  []subtitlefile.Choice{kept(en), left(hearing, subtitlefile.HearingUnused)},
		},
		"prefer": {
			policy: subtitlefile.Policy{HearingImpaired: subtitlefile.Prefer},
			files:  []subtitlefile.File{{Track: en, Data: full}, {Track: hearing, Data: sdh}},
			want:   []subtitlefile.Choice{left(en, subtitlefile.NormalUnused), kept(hearing)},
		},
		"keep": {
			policy: subtitlefile.Policy{HearingImpaired: subtitlefile.Keep},
			files:  []subtitlefile.File{{Track: en, Data: full}, {Track: hearing, Data: sdh}},
			want:   []subtitlefile.Choice{kept(en), kept(hearing)},
		},
		"drop both kinds": {
			policy: subtitlefile.Policy{DropForced: true, HearingImpaired: subtitlefile.Drop},
			files:  []subtitlefile.File{{Track: forced, Data: few}, {Track: hearing, Data: sdh}},
			want:   []subtitlefile.Choice{left(forced, subtitlefile.ForcedDropped), left(hearing, subtitlefile.HearingDropped)},
		},
	} {
		if got := subtitlefile.Choose(test.policy, test.files); !slices.Equal(got, test.want) {
			t.Errorf("%s: Choose = %+v, want %+v", name, got, test.want)
		}
	}
}
