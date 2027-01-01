package judge_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/judge"
	"github.com/makearr/Solarr/internal/identify/blockrules"
	"github.com/makearr/Solarr/internal/identify/listfile"
)

func TestAWorksOwnWordsTakeWhatAListRefuses(t *testing.T) {
	entry := func(match, value string) blockrules.Entry {
		return blockrules.Entry{Block: listfile.Block{Match: match, Value: value, Category: listfile.CategoryJunk}, List: "Own entries"}
	}
	set := blockrules.Compile([]blockrules.Entry{entry(listfile.MatchWord, "zzbad"), entry(listfile.MatchGroup, "QRX")})
	release := blockrules.Release{Title: "The.Example.Film.1999.ZZBAD.1080p.WEB-QRX", Group: "QRX", Wanted: []string{"The Example Film"}}
	for _, test := range []struct {
		name    string
		filters []judge.ReleaseFilter
		ref     string
		want    []string
	}{
		{name: "no filters", want: []string{"group", "word"}},
		{name: "required word", filters: []judge.ReleaseFilter{{Kind: judge.FilterMustContain, Value: "zzbad"}}, want: []string{"group"}},
		{name: "allowed group", filters: []judge.ReleaseFilter{{Kind: judge.FilterGroupAllow, Value: "QRX"}}, want: []string{"word"}},
		{name: "for another part", filters: []judge.ReleaseFilter{{Prefix: "s03", Kind: judge.FilterMustContain, Value: "zzbad"}}, ref: "s01", want: []string{"group", "word"}},
		{name: "denied word takes nothing", filters: []judge.ReleaseFilter{{Kind: judge.FilterMustNotContain, Value: "zzbad"}}, want: []string{"group", "word"}},
	} {
		var got []string
		for _, block := range judge.Blocked(set, release, test.filters, test.ref) {
			got = append(got, block.Match)
		}
		slices.Sort(got)
		if !slices.Equal(got, test.want) {
			t.Errorf("%s: blocked by %v, want %v", test.name, got, test.want)
		}
	}
}
