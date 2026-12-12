package library_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// Every picture of a work is listed, the poster first, and the photo of everyone credited on it.
func TestPictureAddressesOf_ListsEveryImageAndEveryCreditedPerson(t *testing.T) {
	opened, _ := newLibrary(t)
	var credits []library.SeriesCreditWrite
	for order := 0; order < 17; order++ {
		credits = append(credits, library.SeriesCreditWrite{
			Provider: "tmdb", ExternalID: fmt.Sprint(order), Name: fmt.Sprintf("Person %d", order), Role: "cast", Ord: order,
			ImageURL: fmt.Sprintf("https://img.example/p%d.jpg", order),
		})
	}
	write := library.SeriesWrite{
		Work: library.WorkIdentity{MediaType: "tv", CanonicalTitle: "Show", SortTitle: "show"},
		IDs:  []library.ExternalIDWrite{{Provider: "tvdb", ExternalID: "1"}},
		Fields: []library.SeriesFieldWrite{{Field: "images", Provider: "tvmaze",
			Value: `[{"Kind":"poster","URL":"https://img.example/poster.jpg"},{"Kind":"backdrop","URL":"https://img.example/back.jpg"}]`}},
		Credits: credits,
	}
	if _, err := library.NewSeries(opened).Upsert(t.Context(), clock.NewFakeAtEpoch().Now(), write); err != nil {
		t.Fatal(err)
	}

	set, err := library.NewSeriesReader(opened).PictureAddressesOf(t.Context(), "tv", "network", 100)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(set.Posters, []string{"https://img.example/poster.jpg"}) || !reflect.DeepEqual(set.Backdrops, []string{"https://img.example/back.jpg"}) {
		t.Errorf("posters %v backdrops %v, want the poster and the backdrop", set.Posters, set.Backdrops)
	}
	if len(set.Photos) != 17 {
		t.Errorf("%d photos, want all 17 credited people's", len(set.Photos))
	}
	if limited, err := library.NewSeriesReader(opened).PictureAddressesOf(t.Context(), "tv", "network", 5); err != nil || len(limited.Photos) != 5 {
		t.Errorf("photos with a limit of 5 = %d, %v; want 5", len(limited.Photos), err)
	}
}

func TestPictureAddressesOf_IncludesTheCoverOfEachShowOfTheType(t *testing.T) {
	opened, _ := newLibrary(t)
	for _, entry := range []struct{ mediaType, name, poster string }{
		{"audiobook", "Show A", "https://cdn.show.example/a.jpg"}, {"audiobook", "Show B", ""}, {"music", "Mix", "https://cdn.show.example/m.jpg"},
	} {
		if _, err := opened.WriteDB().ExecContext(t.Context(), `INSERT INTO collection (media_type, name, kind, source, added_at, poster_url) VALUES (?, ?, 'franchise', 'test', 0, ?)`, entry.mediaType, entry.name, entry.poster); err != nil {
			t.Fatal(err)
		}
	}
	set, err := library.NewSeriesReader(opened).PictureAddressesOf(t.Context(), "audiobook", "network", 100)
	if err != nil || !reflect.DeepEqual(set.Posters, []string{"https://cdn.show.example/a.jpg"}) {
		t.Errorf("posters = %v, %v; want the one show cover of the type", set.Posters, err)
	}
}

// Posters of many works come from one read per chunk, the same posters as asking each work on its own.
func TestPosters_AnswersEveryWorksPosterAndLeavesOutThoseWithNone(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	var ids []int64
	for index, images := range []string{`[{"kind":"poster","url":"https://img.example/a.jpg"},{"kind":"poster","url":"https://img.example/a2.jpg"}]`, ``, `[{"kind":"backdrop","url":"https://img.example/b.jpg"}]`, `[{"kind":"poster","url":"https://img.example/c.jpg"}]`} {
		write := library.SeriesWrite{
			Work: library.WorkIdentity{MediaType: "tv", CanonicalTitle: fmt.Sprintf("Show %d", index), SortTitle: fmt.Sprintf("show %d", index)},
			IDs:  []library.ExternalIDWrite{{Provider: "tvdb", ExternalID: fmt.Sprint(index + 1)}},
		}
		if images != "" {
			write.Fields = []library.SeriesFieldWrite{{Field: "images", Provider: "tvmaze", Value: images}}
		}
		result, err := series.Upsert(t.Context(), clock.NewFakeAtEpoch().Now(), write)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, result.WorkID)
	}
	posters, err := library.NewWorks(opened).Posters(t.Context(), append(ids, ids[0]))
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]string{ids[0]: "https://img.example/a.jpg", ids[3]: "https://img.example/c.jpg"}
	if !reflect.DeepEqual(posters, want) {
		t.Errorf("posters = %v, want %v", posters, want)
	}
}

func TestWorksByProviderIDs_AnswersTheHeldOnesOfOneTypeByTheirIDs(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	var held int64
	for index, mediaType := range []string{"tv", "movie"} {
		result, err := series.Upsert(t.Context(), clock.NewFakeAtEpoch().Now(), library.SeriesWrite{
			Work: library.WorkIdentity{MediaType: mediaType, CanonicalTitle: "Work", SortTitle: "work"},
			IDs:  []library.ExternalIDWrite{{Provider: "tmdb", ExternalID: fmt.Sprint(10 + index)}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if index == 0 {
			held = result.WorkID
		}
	}
	got, err := series.WorksByProviderIDs(t.Context(), "tv", "tmdb", []string{"10", "11", "12"})
	if err != nil || !reflect.DeepEqual(got, map[string]int64{"10": held}) {
		t.Errorf("held = %v, %v; want only the tv work 10 as %d", got, err, held)
	}
}

func TestIdentityWorksByExternalIDsAndDesiredWantedAmong(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	var ids []int64
	for index := 0; index < 3; index++ {
		result, err := series.Upsert(t.Context(), clock.NewFakeAtEpoch().Now(), library.SeriesWrite{
			Work: library.WorkIdentity{MediaType: "tv", CanonicalTitle: fmt.Sprintf("W%d", index), SortTitle: fmt.Sprintf("w%d", index)},
			IDs:  []library.ExternalIDWrite{{Provider: "musicbrainz:rg", ExternalID: fmt.Sprint("mb-", index)}},
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, result.WorkID)
	}
	createDesiredInCategory(t, opened, ids[0], 3)
	found, err := library.NewIdentity(opened).WorksByExternalIDs(t.Context(), "musicbrainz:rg", []string{"mb-0", "mb-2", "mb-9"})
	if err != nil || !reflect.DeepEqual(found, map[string]int64{"mb-0": ids[0], "mb-2": ids[2]}) {
		t.Errorf("found = %v, %v", found, err)
	}
	wanted, err := library.NewDesired(opened).WantedAmong(t.Context(), ids, 3)
	if err != nil || !reflect.DeepEqual(wanted, map[int64]bool{ids[0]: true}) {
		t.Errorf("wanted = %v, %v; want only the work with an item in library 3", wanted, err)
	}
}

func TestPostersOf_ListsTheSuggestionPicturesOfTheGivenLibrariesMostPopularFirstWithoutRepeats(t *testing.T) {
	opened, _ := newLibrary(t)
	for _, row := range []struct {
		category   int64
		id, poster string
		popularity float64
	}{
		{1, "a", "https://img.example/a.jpg", 5}, {1, "b", "https://img.example/b.jpg", 9}, {2, "c", "https://img.example/b.jpg", 1},
		{2, "d", "https://img.example/d.jpg", 7}, {3, "e", "https://img.example/other-library.jpg", 99}, {1, "f", "", 50},
	} {
		if _, err := opened.WriteDB().ExecContext(t.Context(),
			`INSERT INTO recommendation (category_id, kind, provider, external_id, title, poster_url, popularity, fetched_at) VALUES (?, 'movie', 'tmdb', ?, 't', ?, ?, 0)`,
			row.category, row.id, row.poster, row.popularity); err != nil {
			t.Fatal(err)
		}
	}
	got, err := library.NewRecommendations(opened).PostersOf(t.Context(), []int64{1, 2}, 10)
	want := []string{"https://img.example/b.jpg", "https://img.example/d.jpg", "https://img.example/a.jpg"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("posters = %v, %v; want %v", got, err, want)
	}
	if limited, _ := library.NewRecommendations(opened).PostersOf(t.Context(), []int64{1, 2}, 2); len(limited) != 2 {
		t.Errorf("limit ignored: %v", limited)
	}
}

func TestImageCrops_AreKeptPerAddressAndReplacedAndRemoved(t *testing.T) {
	opened, _ := newLibrary(t)
	crops := library.NewImageCrops(opened)
	if _, found, err := crops.Get(t.Context(), "https://img.example/a.jpg"); err != nil || found {
		t.Fatalf("a new address has a crop: %v, %v", found, err)
	}
	first := library.ImageCrop{X: 0.1, Y: 0.2, Width: 0.5, Height: 0.6}
	second := library.ImageCrop{X: 0.3, Y: 0, Width: 0.4, Height: 1}
	for _, set := range []struct {
		address string
		crop    library.ImageCrop
	}{{"https://img.example/a.jpg", first}, {"https://img.example/b.jpg", second}, {"https://img.example/a.jpg", second}} {
		if err := crops.Set(t.Context(), set.address, set.crop, 5); err != nil {
			t.Fatal(err)
		}
	}
	a, _, _ := crops.Get(t.Context(), "https://img.example/a.jpg")
	b, _, _ := crops.Get(t.Context(), "https://img.example/b.jpg")
	if a != second || b != second {
		t.Errorf("a = %+v b = %+v; want the later choice for a and b's own", a, b)
	}
	if err := crops.Delete(t.Context(), "https://img.example/a.jpg", 9); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := crops.Get(t.Context(), "https://img.example/a.jpg"); found {
		t.Error("a deleted crop is still there")
	}
	if _, found, _ := crops.Get(t.Context(), "https://img.example/b.jpg"); !found {
		t.Error("deleting one address removed another's crop")
	}
}

// A picture's version must move on with every crop and with the crop's removal, and reach the copies made from it.
func TestImageCrops_VersionsMoveOnWithEveryCropAndRemovalAndNameTheCopiesMadeFromThem(t *testing.T) {
	opened, _ := newLibrary(t)
	if _, err := opened.WriteDB().ExecContext(t.Context(), `INSERT INTO artwork (subject_type, subject_id, kind, source_url, cache_key) VALUES ('work', 4, 'cover', 'https://img.example/a.jpg', 'k'), ('person', 8, 'cover', 'https://img.example/a.jpg', 'k2')`); err != nil {
		t.Fatal(err)
	}
	crops := library.NewImageCrops(opened)
	crop := library.ImageCrop{X: 0.1, Y: 0.1, Width: 0.5, Height: 0.5}
	if err := crops.Set(t.Context(), "https://img.example/a.jpg", crop, 100); err != nil {
		t.Fatal(err)
	}
	first, err := crops.Versions(t.Context())
	if err != nil || first.Addresses["https://img.example/a.jpg"] != 100 || first.Works[4] != 100 || first.People[8] != 100 {
		t.Fatalf("versions = %+v, %v; want 100 for the address and the work and person copies", first, err)
	}
	if err := crops.Delete(t.Context(), "https://img.example/a.jpg", 200); err != nil {
		t.Fatal(err)
	}
	removed, _ := crops.Versions(t.Context())
	if removed.Addresses["https://img.example/a.jpg"] != 200 || removed.Works[4] != 200 {
		t.Errorf("after the removal = %+v; want the version moved to 200, not dropped", removed)
	}
	if _, found, _ := crops.Get(t.Context(), "https://img.example/a.jpg"); found {
		t.Error("a removed crop still crops")
	}
}

func TestArtworks_SourceOfAnswersTheAddressAPictureCameFromAndNothingWhenNoneIsRecorded(t *testing.T) {
	opened, _ := newLibrary(t)
	for _, row := range []struct {
		subject string
		id      int64
		source  any
	}{{"work", 1, "https://img.example/cover.jpg"}, {"person", 1, nil}} {
		if _, err := opened.WriteDB().ExecContext(t.Context(),
			`INSERT INTO artwork (subject_type, subject_id, kind, source_url, cache_key) VALUES (?, ?, 'cover', ?, 'k')`, row.subject, row.id, row.source); err != nil {
			t.Fatal(err)
		}
	}
	artworks := library.NewArtworks(opened)
	if got, err := artworks.SourceOf(t.Context(), "work", 1); err != nil || got != "https://img.example/cover.jpg" {
		t.Errorf("work source = %q, %v", got, err)
	}
	for _, none := range []struct {
		subject string
		id      int64
	}{{"person", 1}, {"work", 2}} {
		if got, err := artworks.SourceOf(t.Context(), none.subject, none.id); err != nil || got != "" {
			t.Errorf("%s %d source = %q, %v; want none", none.subject, none.id, got, err)
		}
	}
}

// An adult performer's portrait, a film's poster and a music artist's picture are all found by their one stored address.
func TestArtworks_CurrentSourceFindsEveryKindOfPictureAndMusicPeopleWithoutOneAreListed(t *testing.T) {
	opened, _ := newLibrary(t)
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := opened.WriteDB().ExecContext(t.Context(), statement, args...); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	exec(`INSERT INTO work (id, media_type, canonical_title, sort_title, added_at, updated_at) VALUES (1, 'adult', 'Scene', 'scene', 0, 0), (2, 'music', 'Album', 'album', 0, 0)`)
	exec(`INSERT INTO person (id, name, sort_name, fields_json, added_at) VALUES
	  (1, 'Performer', 'performer', '{"image_url":"https://img.example/performer.jpg"}', 0),
	  (2, 'Artist A', 'artist a', '{"image_url":"https://img.example/a.jpg"}', 0),
	  (3, 'Artist B', 'artist b', '{"image_url":"https://img.example/b.jpg"}', 0),
	  (4, 'Artist C', 'artist c', NULL, 0),
	  (5, 'Performer of music', 'x', '{"image_url":"https://img.example/x.jpg"}', 0)`)
	exec(`INSERT INTO credit (person_id, work_id, role) VALUES (1, 1, 'cast'), (2, 2, 'artist'), (3, 2, 'artist'), (4, 2, 'artist')`)
	exec(`INSERT INTO work_field (work_id, field, provider, value, fetched_at) VALUES
	  (1, 'images', 'tmdb', '[{"Kind":"backdrop","URL":"https://img.example/back.jpg"},{"Kind":"poster","URL":"https://img.example/provider.jpg"}]', 0),
	  (1, 'images', '__manual__', '[{"Kind":"poster","URL":"https://img.example/chosen.jpg"}]', 0)`)
	exec(`INSERT INTO artwork (subject_type, subject_id, kind, source_url, cache_key) VALUES ('person', 2, 'cover', 'https://img.example/a.jpg', 'k')`)

	artworks := library.NewArtworks(opened)
	for _, want := range []struct {
		subject string
		id      int64
		source  string
	}{
		{"person", 1, "https://img.example/performer.jpg"}, {"work", 1, "https://img.example/chosen.jpg"},
		{"person", 2, "https://img.example/a.jpg"}, {"person", 4, ""}, {"work", 2, ""},
	} {
		if got, err := artworks.CurrentSource(t.Context(), want.subject, want.id); err != nil || got != want.source {
			t.Errorf("%s %d: current source = %q, %v; want %q", want.subject, want.id, got, err, want.source)
		}
	}
	people, err := artworks.MusicPeopleWithUnfetchedImage(t.Context(), 0, 10)
	if err != nil || !reflect.DeepEqual(people, []library.PersonWithUnfetchedImage{{PersonID: 3, ImageURL: "https://img.example/b.jpg"}}) {
		t.Errorf("people without a picture = %+v, %v; want only music artist B (A has one, C has no address, the performer is not music)", people, err)
	}
	if err := artworks.KeepPersonImageAddress(t.Context(), 4, "https://img.example/c.jpg"); err != nil {
		t.Fatal(err)
	}
	if err := artworks.KeepPersonImageAddress(t.Context(), 3, "https://img.example/other.jpg"); err != nil {
		t.Fatal(err)
	}
	people, _ = artworks.MusicPeopleWithUnfetchedImage(t.Context(), 0, 10)
	if len(people) != 2 || people[0].ImageURL != "https://img.example/b.jpg" || people[1].ImageURL != "https://img.example/c.jpg" {
		t.Errorf("after keeping addresses: %+v; want C's added and B's kept", people)
	}
}

// A person's pictures to choose from are the provider's portrait and every listed one, each once.
func TestArtworks_PersonImagesListsThePortraitThenTheListedPicturesOnce(t *testing.T) {
	opened, _ := newLibrary(t)
	if _, err := opened.WriteDB().ExecContext(t.Context(), `INSERT INTO person (id, name, sort_name, fields_json, added_at) VALUES
	  (1, 'Performer', 'performer', '{"image_url":"https://img.example/a.jpg","images":["https://img.example/a.jpg","https://img.example/b.jpg",""]}', 0),
	  (2, 'Nobody', 'nobody', NULL, 0)`); err != nil {
		t.Fatal(err)
	}
	artworks := library.NewArtworks(opened)
	if got, err := artworks.PersonImages(t.Context(), 1); err != nil || !reflect.DeepEqual(got, []string{"https://img.example/a.jpg", "https://img.example/b.jpg"}) {
		t.Errorf("images = %v, %v", got, err)
	}
	if got, err := artworks.PersonImages(t.Context(), 2); err != nil || len(got) != 0 {
		t.Errorf("no pictures: %v, %v", got, err)
	}
}

func TestProviderIDsOfAnswersEveryWorkInOneRead(t *testing.T) {
	opened, _ := newLibrary(t)
	series := library.NewSeries(opened)
	var works []int64
	for index := 0; index < 2; index++ {
		result, err := series.Upsert(t.Context(), clock.NewFakeAtEpoch().Now(), library.SeriesWrite{
			Work: library.WorkIdentity{MediaType: "tv", CanonicalTitle: fmt.Sprint("W", index), SortTitle: fmt.Sprint("w", index)},
			IDs:  []library.ExternalIDWrite{{Provider: "tmdb", ExternalID: fmt.Sprint(20 + index)}, {Provider: "tvdb", ExternalID: fmt.Sprint(30 + index)}},
		})
		if err != nil {
			t.Fatal(err)
		}
		works = append(works, result.WorkID)
	}
	got, err := library.NewSeriesReader(opened).ProviderIDsOf(t.Context(), append(works, 9999))
	want := map[int64]map[string]string{
		works[0]: {"tmdb": "20", "tvdb": "30"},
		works[1]: {"tmdb": "21", "tvdb": "31"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("ids = %v, %v; want %v", got, err, want)
	}
}
