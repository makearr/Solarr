package lastfm_test

import (
	"context"
	"errors"
	"testing"

	"github.com/makearr/Solarr/internal/metadata/lastfm"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

type failing struct{ err error }

func (f failing) GetJSON(context.Context, string, int64, any) error { return f.err }

func TestARefusedKeyIsToldFromAnOutage(t *testing.T) {
	cases := []struct {
		name                 string
		err                  error
		refused, unavailable bool
	}{
		{"403", &httpx.StatusError{Status: 403}, true, true},
		{"code 33 with another status", &httpx.StatusError{Status: 400, Body: []byte(`{"error":33,"message":"Pro Required"}`)}, true, true},
		{"breaker open", &httpx.OpenError{Provider: "lastfm"}, false, true},
		{"outage", &httpx.StatusError{Status: 500, Body: []byte(`{"error":8}`)}, false, false},
	}
	for _, c := range cases {
		_, err := lastfm.New(failing{c.err}, key("k")).AlbumInfo(t.Context(), "A", "B")
		if errors.Is(err, lastfm.ErrKeyRefused) != c.refused || errors.Is(err, lastfm.ErrUnavailable) != c.unavailable {
			t.Errorf("%s: err = %v", c.name, err)
		}
	}
}

func TestProRequiredInsideA200RefusesTheKey(t *testing.T) {
	var asked string
	client := lastfm.New(answer{asked: &asked, body: `{"error":33,"message":"Pro Required"}`}, key("k"))
	if _, err := client.AlbumInfo(t.Context(), "A", "B"); !errors.Is(err, lastfm.ErrKeyRefused) {
		t.Errorf("err = %v", err)
	}
}
