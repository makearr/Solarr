package listfile

import (
	"os"
	"testing"
)

func TestTheDocumentedBlockSampleReadsInFull(t *testing.T) {
	file, err := os.Open("../../../documentation/reference/block-lists-sample.json")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	taken := 0
	report, err := ReadBlocksJSON(file, func(Block) { taken++ })
	if err != nil || taken != 6 || report.Skipped != 0 {
		t.Errorf("read %d, skipped %d, %v", taken, report.Skipped, err)
	}
}
