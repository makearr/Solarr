package importjob

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/identify/model"
	importbatch "github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

func TestJudged_CarriesTheQualityOfTheLargestFileOfADownload(t *testing.T) {
	var asked string
	job := &Job{quality: func(_ context.Context, acquisitionID, categoryID int64, path string) int64 {
		asked = path
		return acquisitionID*10 + categoryID
	}}
	download := int64(4)
	request := importbatch.Request{
		AcquisitionID: &download, CategoryID: 2, SourcePath: "/in",
		Units: []inspect.Unit{{Media: []inspect.File{{RelPath: "a/sample", SizeBytes: 1}, {RelPath: "a/main", SizeBytes: 9}}}},
	}
	if got := model.QualityProfileFrom(job.judged(t.Context(), request)); got != 42 || asked != "/in/a/main" {
		t.Errorf("quality = %d of %q", got, asked)
	}
	for name, change := range map[string]func(*importbatch.Request){
		"a preview":            func(r *importbatch.Request) { r.Preview = true },
		"not a download":       func(r *importbatch.Request) { r.AcquisitionID = nil },
		"no library to judge":  func(r *importbatch.Request) { r.CategoryID = 0 },
		"nothing but leftover": func(r *importbatch.Request) { r.Units = nil },
	} {
		other := request
		change(&other)
		if got := model.QualityProfileFrom(job.judged(t.Context(), other)); got != 0 {
			t.Errorf("%s: quality = %d", name, got)
		}
	}
}
