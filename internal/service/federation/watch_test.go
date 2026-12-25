package federation

import (
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/platform/instancelink"
)

func TestMapAccounts(t *testing.T) {
	theirs := []instancelink.Account{{ID: 1, Name: "Alex"}, {ID: 2, Name: "kim"}, {ID: 3, Name: "stranger"}}
	stored := []settings.PeerUser{{PeerID: 9, PeerUserID: 1, PeerUsername: "Alex", UserID: 0}}
	ours := []settings.User{{ID: 11, Username: "alex"}, {ID: 12, Username: "Kim"}}
	want := []settings.PeerUser{
		{PeerID: 9, PeerUserID: 1, PeerUsername: "Alex"},
		{PeerID: 9, PeerUserID: 2, PeerUsername: "kim", UserID: 12},
		{PeerID: 9, PeerUserID: 3, PeerUsername: "stranger"},
	}
	if got := MapAccounts(9, theirs, stored, ours); !reflect.DeepEqual(got, want) {
		t.Fatalf("mapped %+v", got)
	}
}

func TestTroubles(t *testing.T) {
	for name, one := range map[string]struct {
		online, incompatible bool
		silent               time.Duration
		want                 bool
	}{
		"answering":        {true, false, 0, false},
		"away briefly":     {false, false, longOffline, false},
		"away for a day":   {false, false, longOffline + time.Second, true},
		"another protocol": {false, true, 0, true},
	} {
		if got := troubles(one.online, one.incompatible, one.silent); got != one.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
