package adapters

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/download"
	"github.com/makearr/Solarr/internal/acquiring/poll"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
)

func downloading(clientID int64) poll.Entry {
	return poll.Entry{
		Acquisition: library.Acquisition{DownloaderID: clientID}, Reported: true, Download: download.Download{State: download.StateDownloading},
	}
}

// A client that names no speed per download shares its speed over Solarr's downloads only when it holds nothing else.
func TestShareClientSpeed_OnlyWhenTheClientHoldsNothingElse(t *testing.T) {
	entries := []poll.Entry{downloading(1), downloading(1)}
	only := []apiserver.QueueRow{{}, {}}
	shareClientSpeed(only, entries, []poll.ClientStatus{{ID: 1, Status: download.QueueStatus{SpeedBytesPerSec: 100, Items: 2}}})
	if got := []int64{only[0].SpeedBytesPerSec, only[1].SpeedBytesPerSec}; !reflect.DeepEqual(got, []int64{50, 50}) {
		t.Errorf("speeds with only Solarr's downloads = %v, want an even split", got)
	}

	shared := []apiserver.QueueRow{{}, {}}
	shareClientSpeed(shared, entries, []poll.ClientStatus{{ID: 1, Status: download.QueueStatus{SpeedBytesPerSec: 100, Items: 5}}})
	if got := []int64{shared[0].SpeedBytesPerSec, shared[1].SpeedBytesPerSec}; !reflect.DeepEqual(got, []int64{0, 0}) {
		t.Errorf("speeds beside another app's downloads = %v, want none claimed", got)
	}

	named := []apiserver.QueueRow{{SpeedBytesPerSec: 7}, {}}
	shareClientSpeed(named, entries, []poll.ClientStatus{{ID: 1, Status: download.QueueStatus{SpeedBytesPerSec: 100, Items: 2}}})
	if named[0].SpeedBytesPerSec != 7 || named[1].SpeedBytesPerSec != 0 {
		t.Errorf("speeds = %v, want the client's own per-download figures kept", named)
	}
}
