package scan_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/scanning/scan"
)

func observedAt(paths ...string) []scan.Observed {
	batch := make([]scan.Observed, len(paths))
	for i, one := range paths {
		batch[i].File.RelPath = one
	}
	return batch
}

func relPaths(batch []scan.Observed) []string {
	var out []string
	for _, one := range batch {
		out = append(out, one.File.RelPath)
	}
	return out
}

func TestSplitByClaim_EpisodesGoToTheStrongClaimantAndTheRestToTheWeakOneAndSpecialsFollowTheirSeries(t *testing.T) {
	series := func(rel string) scan.Claim {
		if strings.Contains(rel, "S01E") {
			return scan.ClaimStrong
		}
		return scan.ClaimNone
	}
	films := func(string) scan.Claim { return scan.ClaimWeak }
	batch := observedAt("Show/S01E01.mkv", "Show/Specials/Making of.mkv", "Film (2019)/Film (2019).mkv", "Loose.mkv")
	got := scan.SplitByClaim(batch, []func(string) scan.Claim{series, films})
	want := [][]string{{"Show/S01E01.mkv", "Show/Specials/Making of.mkv"}, {"Film (2019)/Film (2019).mkv", "Loose.mkv"}}
	if !reflect.DeepEqual([][]string{relPaths(got[0]), relPaths(got[1])}, want) {
		t.Errorf("split = %v, %v; want %v", relPaths(got[0]), relPaths(got[1]), want)
	}
}

func TestSplitByClaim_AFileNoOneClaimsGoesToNobodyAndATieGoesToTheEarlierClaimant(t *testing.T) {
	none := func(string) scan.Claim { return scan.ClaimNone }
	weak := func(string) scan.Claim { return scan.ClaimWeak }
	got := scan.SplitByClaim(observedAt("a.mkv"), []func(string) scan.Claim{none, weak, weak})
	if len(got[0]) != 0 || len(got[1]) != 1 || len(got[2]) != 0 {
		t.Errorf("split = %v; want the one file with claimant 1", got)
	}
	if got = scan.SplitByClaim(observedAt("a.mkv"), []func(string) scan.Claim{none, none}); len(got[0])+len(got[1]) != 0 {
		t.Errorf("split = %v; want nothing", got)
	}
}
