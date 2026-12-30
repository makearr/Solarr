package importjob

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	importbatch "github.com/makearr/Solarr/internal/importing/batch"
)

type addPolicy struct {
	openPolicy
	add bool
}

func (p addPolicy) ImportAddUnknown() bool { return p.add }

// Only what arrives by itself follows the switch, its own folder's answer first, and is added unmonitored unless the
// folder says otherwise.
func TestUnknownFor(t *testing.T) {
	yes, no := true, false
	for _, c := range []struct {
		name    string
		global  bool
		payload Payload
		want    importbatch.Unknown
	}{
		{"watched, on", true, Payload{Origin: library.ImportOriginWatched}, importbatch.Unknown{Monitor: importbatch.MonitorNone}},
		{"watched, off", false, Payload{Origin: library.ImportOriginWatched}, importbatch.Unknown{Hold: true, Monitor: importbatch.MonitorNone}},
		{"folder over the switch", false, Payload{Origin: library.ImportOriginWatched, AddUnknown: &yes, Monitor: "all"}, importbatch.Unknown{Monitor: "all"}},
		{"folder off", true, Payload{Origin: library.ImportOriginWatched, AddUnknown: &no}, importbatch.Unknown{Hold: true, Monitor: importbatch.MonitorNone}},
		{"library's own", true, Payload{Origin: library.ImportOriginClient, Monitor: MonitorLibrary}, importbatch.Unknown{}},
		{"a person's import", false, Payload{Origin: library.ImportOriginManual}, importbatch.Unknown{}},
		{"Solarr's download", false, Payload{Origin: library.ImportOriginAcquisition}, importbatch.Unknown{}},
	} {
		job := &Job{policy: addPolicy{add: c.global}}
		if got := job.unknownFor(c.payload); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}
