package listing

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	tests := map[string]struct {
		text string
		want Sheet
	}{
		"rip.cue": {"PERFORMER \"Invented Band\"\r\nTITLE \"Some Record\"\r\nFILE \"aaa.flac\" WAVE\r\n  TRACK 01 AUDIO\r\n    TITLE \"First\"\r\nFILE \"bbb.flac\" WAVE\r\n  TRACK 02 AUDIO\r\n    TITLE \"Second\"\r\n",
			Sheet{Album: "Some Record", Performer: "Invented Band", Entries: []Entry{{File: "aaa.flac", Track: 1, Title: "First"}, {File: "bbb.flac", Track: 2, Title: "Second"}}}},
		"image.cue": {"TITLE \"Some Record\"\nFILE \"all.flac\" WAVE\n TRACK 01 AUDIO\n TRACK 02 AUDIO\n", Sheet{Album: "Some Record"}},
		"list.m3u": {"#EXTM3U\n#EXTINF:200,Invented Band - First\nC:\\rips\\Zed.mp3\n#EXTINF:100,Second\nabc.mp3\nhttp://example.invalid/x.mp3\n",
			Sheet{Entries: []Entry{{File: "zed.mp3", Track: 1, Title: "First", Performer: "Invented Band"}, {File: "abc.mp3", Track: 2, Title: "Second"}}}},
		"set.sfv":   {"; made by hand\nA B.mp3 0A1B2C3D\nnot a line\n", Sheet{Entries: []Entry{{File: "a b.mp3"}}}},
		"latin.m3u": {"Gr\xfc\xdfe.mp3\n", Sheet{Entries: []Entry{{File: "gr\u00fc\u00dfe.mp3", Track: 1}}}},
		"notes.txt": {"abc.mp3\n", Sheet{}},
	}
	for name, test := range tests {
		if got := Parse(name, []byte(test.text)); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s = %+v, want %+v", name, got, test.want)
		}
	}
}
