package comic

import "testing"

func TestEvidence_ALoneSortingFolderNamesNoSeries(t *testing.T) {
	for rel, want := range map[string]string{"a/001.cbz": "", "downloads/001.cbz": "", "Saltwind Atlas/001.cbz": "Saltwind Atlas"} {
		if got := evidenceOfPath(rel, Facts{}).Series; got != want {
			t.Errorf("series of %q = %q, want %q", rel, got, want)
		}
	}
}
