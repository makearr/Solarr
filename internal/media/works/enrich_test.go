package works_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media/works"
)

func TestEnrichJobReadsTheWorkThroughItsTypesRefresh(t *testing.T) {
	var read []int64
	job := works.EnrichJob{Refresh: map[string]func(context.Context, int64) error{
		"movie": func(_ context.Context, id int64) error { read = append(read, id); return nil },
		"tv":    func(context.Context, int64) error { return errors.New("down") },
	}}
	run := func(payload string) error {
		return job.Run(t.Context(), jobs.Job{Type: works.EnrichJobType, Payload: []byte(payload)})
	}

	if err := run(`{"media_type":"movie","work_id":42}`); err != nil || !reflect.DeepEqual(read, []int64{42}) {
		t.Errorf("read = %v, err = %v", read, err)
	}
	var failure *jobs.Error
	if err := run(`{"media_type":"tv","work_id":1}`); !errors.As(err, &failure) || failure.Class != jobs.ClassRetryable {
		t.Errorf("a failing refresh is retried: %v", err)
	}
	if err := run(`{"media_type":"music","work_id":1}`); !errors.As(err, &failure) || failure.Class != jobs.ClassTerminal {
		t.Errorf("an unknown type is terminal: %v", err)
	}
	if err := run(`not json`); !errors.As(err, &failure) || failure.Class != jobs.ClassTerminal {
		t.Errorf("a bad payload is terminal: %v", err)
	}
}
