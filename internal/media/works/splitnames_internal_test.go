package works

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestSplitByName(t *testing.T) {
	// "Title 2001.mkv" reads as Title of 2001; a name without a year reads as nothing.
	split := NameSplit{Share: 0.3, Read: func(name string) (NameReading, bool) {
		words := strings.Fields(strings.TrimSuffix(name, ".mkv"))
		if len(words) < 2 {
			return NameReading{}, false
		}
		if _, err := strconv.Atoi(words[len(words)-1]); err != nil {
			return NameReading{}, false
		}
		return NameReading{Title: strings.Join(words[:len(words)-1], " "), Stamp: words[len(words)-1]}, true
	}}
	for name, tc := range map[string]struct {
		files []string
		sizes []int64
		want  [][]int
	}{
		"two films":            {[]string{"d/Harbour 2001.mkv", "d/Lantern 2005.mkv"}, []int64{100, 200}, [][]int{{0}, {1}}},
		"a remake":             {[]string{"d/Harbour 1970.mkv", "d/Harbour 2005.mkv"}, []int64{100, 100}, [][]int{{0}, {1}}},
		"a sequel of a year":   {[]string{"d/Harbour 2001.mkv", "d/Harbour 2 2001.mkv"}, []int64{100, 100}, [][]int{{0}, {1}}},
		"parts":                {[]string{"d/Harbour CD1 2001.mkv", "d/Harbour CD2 2001.mkv"}, []int64{100, 100}, nil},
		"editions":             {[]string{"d/Harbour 2001.mkv", "d/Harbour Extended 2001.mkv"}, []int64{100, 100}, nil},
		"a small extra":        {[]string{"d/Harbour 2001.mkv", "d/Making Of 2002.mkv"}, []int64{100, 10}, nil},
		"an unnamed clip":      {[]string{"d/Harbour 2001.mkv", "d/sample.mkv"}, []int64{100, 90}, nil},
		"a clip beside two":    {[]string{"d/Harbour 2001.mkv", "d/clip.mkv", "d/Lantern 2005.mkv"}, []int64{100, 5, 200}, [][]int{{0}, {1, 2}}},
		"an unnamed largest":   {[]string{"d/Harbour 2001.mkv", "d/Lantern 2005.mkv", "d/xk.mkv"}, []int64{100, 100, 300}, [][]int{{0, 2}, {1}}},
		"a second film's clip": {[]string{"d/Harbour 2001.mkv", "d/Lantern 2005.mkv", "d/Lantern 2005.mkv"}, []int64{100, 100, 5}, [][]int{{0}, {1, 2}}},
	} {
		got, ok := split.byWork(tc.files, tc.sizes)
		if ok != (tc.want != nil) || !reflect.DeepEqual(got.Groups, tc.want) {
			t.Errorf("%s: %v %v, want %v", name, got.Groups, ok, tc.want)
		}
	}
}
