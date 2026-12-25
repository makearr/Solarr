package library_test

import (
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
)

func value(s string) *string { return &s }

func TestNewerFields(t *testing.T) {
	field := func(name, provider, v string, at int64) library.SharedField {
		return library.SharedField{Field: name, Provider: provider, Value: value(v), FetchedAt: at}
	}
	ours := []library.SharedField{field("title", "tmdb", "old", 10), field("status", "tmdb", "ended", 10), {Field: "tagline", Provider: "tmdb", FetchedAt: 10}}
	theirs := []library.SharedField{
		field("title", "tmdb", "new", 11), field("status", "tmdb", "ended", 99), field("title", "tvdb", "other", 1),
		field("tagline", "tmdb", "late", 9), field("title", "__manual__", "mine", 1),
	}
	want := []library.SharedField{field("title", "tmdb", "new", 11), field("title", "tvdb", "other", 1), field("title", "__manual__", "mine", 1)}
	if got := library.NewerFields(ours, theirs); !reflect.DeepEqual(got, want) {
		t.Fatalf("newer %+v", got)
	}
}

func TestPeersSync(t *testing.T) {
	opened, _ := newLibrary(t)
	for _, statement := range []string{
		`INSERT INTO work (id, media_type, canonical_title, sort_title, year, added_at, updated_at) VALUES (1, 'movie', 'Example', 'example', 1999, 1, 1), (2, 'movie', 'Elsewhere', 'elsewhere', NULL, 1, 1)`,
		`INSERT INTO work_external_id (provider, external_id, work_id, first_seen_at) VALUES ('tmdb', '10', 1, 1), ('imdb', 'tt1', 1, 1), ('tmdb', '20', 2, 1)`,
		`INSERT INTO desired_item (id, work_id, category_id, profile_id, state, monitored) VALUES (1, 1, 7, 1, 'MISSING', 0), (2, 2, 8, 1, 'MISSING', 1)`,
		`INSERT INTO work_field (work_id, field, provider, value, fetched_at) VALUES (1, 'title', 'tmdb', 'Example', 5)`,
	} {
		execute(t, opened, statement)
	}
	peers := library.NewPeers(opened)

	works, seqs, err := peers.Changed(t.Context(), 7, 0, 10)
	if err != nil || !reflect.DeepEqual(works, []int64{1}) || len(seqs) != 1 {
		t.Fatalf("changed %v %v %v", works, seqs, err)
	}
	if works, _, err := peers.Changed(t.Context(), 7, seqs[0], 10); err != nil || len(works) != 0 {
		t.Fatalf("changed after %v, %v", works, err)
	}
	shared, err := peers.SharedWorks(t.Context(), 7, []int64{1, 2})
	want := []library.SharedWork{{ID: 1, MediaType: "movie", Title: "Example", Year: 1999, ExternalIDs: map[string]string{"tmdb": "10", "imdb": "tt1"},
		Fields: []library.SharedField{{Field: "title", Provider: "tmdb", Value: value("Example"), FetchedAt: 5}}}}
	if err != nil || !reflect.DeepEqual(shared, want) {
		t.Fatalf("shared %+v, %v", shared, err)
	}

	all, held, err := peers.LocalWorks(t.Context(), "movie", map[string]string{"tmdb": "20"}, 7)
	if err != nil || !reflect.DeepEqual(all, []int64{2}) || len(held) != 0 {
		t.Fatalf("local %v %v %v", all, held, err)
	}

	if err := peers.Merge(t.Context(), 1, 7, []library.SharedField{{Field: "status", Provider: "tmdb", Value: value("released"), FetchedAt: 6}}, []string{"Favourite"}, true); err != nil {
		t.Fatal(err)
	}
	shared, err = peers.SharedWorks(t.Context(), 7, []int64{1})
	if err != nil || len(shared) != 1 || len(shared[0].Fields) != 2 || !shared[0].Monitored || !reflect.DeepEqual(shared[0].Tags, []string{"Favourite"}) {
		t.Fatalf("after merge %+v, %v", shared, err)
	}
	if works, _, err := peers.Changed(t.Context(), 7, seqs[0], 10); err != nil || !reflect.DeepEqual(works, []int64{1}) {
		t.Fatalf("the merge is a change: %v, %v", works, err)
	}

	if _, found, err := peers.PeerWork(t.Context(), 3, 40); err != nil || found {
		t.Fatalf("unknown: %v %v", found, err)
	}
	link := library.PeerWorkLink{WorkID: 1, TheirSeq: 12, TheirMonitored: true, TheirPartsOff: []string{}}
	if err := peers.SetPeerWork(t.Context(), 3, 40, link, 100); err != nil {
		t.Fatal(err)
	}
	if got, found, err := peers.PeerWork(t.Context(), 3, 40); err != nil || !found || !reflect.DeepEqual(got, link) {
		t.Fatalf("link %+v %v %v", got, found, err)
	}
}
