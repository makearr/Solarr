package metacache_test

import (
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/metadata/metacache"
)

func TestNothing_TellsAnEmptyAnswerFromARecord(t *testing.T) {
	for body, want := range map[string]bool{
		`[]`:                    true,
		`null`:                  true,
		`{}`:                    true,
		`{"data":[],"total":0}`: true,
		`{"page":1,"results":[],"total_results":0}`:                                                           true,
		`{"releases":[],"count":0,"offset":0,"created":"2026-01-01"}`:                                         true,
		`{"data":{"Page":{"media":[]}}}`:                                                                      true,
		`{"data":{"Media":null}}`:                                                                             true,
		`{"release-groups":[],"release-group-count":0,"release-group-offset":0}`:                              true,
		`{"result":"success","data":[],"message":"no mappings"}`:                                              true,
		`{"data":[],"status":"success","links":{"prev":null,"self":"https://api.example/x","total_items":0}}`: true,
		`{"numFound":0,"start":0,"numFoundExact":true,"q":"invented","docs":[]}`:                              true,
		`{"data":{"Page":{"pageInfo":{"total":0,"currentPage":1,"hasNextPage":false},"media":[]}}}`:           true,
		`{"id":4,"title":"Invented","genres":[]}`:                                                             false,
		`{"id":4,"genres":[],"aliases":[],"relations":[]}`:                                                    false,
		`{"mbid":"abc","tracks":[]}`:                                                                          false,
		`{"data":{"id":9,"name":"Invented","seasons":[]},"status":"success"}`:                                 false,
		`{"data":[{"id":1}],"total":1}`:                                                                       false,
		`{"id":7,"name":"Invented Lantern","died":null}`:                                                      false,
		`{"id":7,"genres":[],"seasons":[{"number":1}]}`:                                                       false,
		`<anime/>`: false,
		``:         false,
		`{"results":[],"pad":"` + strings.Repeat("x", 5000) + `"}`: false,
	} {
		if got := metacache.Nothing(body); got != want {
			t.Errorf("Nothing(%.60s) = %t, want %t", body, got, want)
		}
	}
}

func TestLifetime_AnEmptyAnswerLivesNoLongerThanANotFound(t *testing.T) {
	week := 7 * 24 * time.Hour
	for _, one := range []struct {
		body  string
		fresh time.Duration
		want  time.Duration
	}{
		{`[]`, week, metacache.NotFoundFresh},
		{`[]`, 0, metacache.NotFoundFresh},
		{`[]`, time.Hour, time.Hour},
		{`[1]`, week, week},
		{`[1]`, 0, 0},
	} {
		if got := metacache.Lifetime(one.body, one.fresh); got != one.want {
			t.Errorf("Lifetime(%s, %s) = %s, want %s", one.body, one.fresh, got, one.want)
		}
	}
}
