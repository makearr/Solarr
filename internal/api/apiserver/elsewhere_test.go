package apiserver

import (
	"testing"
	"time"
)

func TestAlbumStatus_ATitleThePeerKeepsIsNeitherMissingNorComplete(t *testing.T) {
	missing := "MISSING"
	for _, c := range []struct {
		row  PersonWorkRow
		want AlbumStatus
	}{
		{PersonWorkRow{WantedState: &missing, Elsewhere: true}, AlbumElsewhere},
		{PersonWorkRow{Elsewhere: true, Downloading: true}, AlbumDownloading},
		{PersonWorkRow{WantedState: &missing}, AlbumIncomplete},
	} {
		if got := albumStatus(c.row, time.Unix(100, 0)); got != c.want {
			t.Errorf("%+v = %s, want %s", c.row, got, c.want)
		}
	}
}
