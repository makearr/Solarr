package duplicates_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/samework"
	"github.com/makearr/Solarr/internal/media/adult"
	"github.com/makearr/Solarr/internal/media/book"
	"github.com/makearr/Solarr/internal/media/comic"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/media/tv"
	"github.com/makearr/Solarr/internal/service/duplicates"
)

var (
	film   = movie.Module{}.DuplicatePolicy()
	series = tv.Module{}.DuplicatePolicy()
	scene  = adult.Module{}.DuplicatePolicy()
	album  = music.Module{}.DuplicatePolicy()
	novel  = book.Module{}.DuplicatePolicy()
	volume = comic.Module{}.DuplicatePolicy()
)

// with answers facts changed by edit, so a case states only what differs.
func with(facts samework.Facts, edit func(*samework.Facts)) samework.Facts {
	facts.Cast = append([]int64(nil), facts.Cast...)
	facts.Orgs = append([]int64(nil), facts.Orgs...)
	edit(&facts)
	return facts
}

func TestJudge_EveryTypesOwnPolicy(t *testing.T) {
	picture := samework.Facts{Title: "The Invented Harbour", Year: 1990, RuntimeMs: 6_000_000, Cast: []int64{1, 2, 3}, CastNames: []string{"Ana Ash", "Ben Birch"}, Orgs: []int64{7}}
	clip := samework.Facts{Title: "Quiet Morning Visit", Year: 2020, Date: "2020-03-01", RuntimeMs: 1_800_000, Cast: []int64{1, 2}, CastNames: []string{"Ana Ash", "Ben Birch"}, Orgs: []int64{7}}
	record := samework.Facts{Title: "Paper Lanterns", Year: 2001, Maker: 5, MakerName: "The Invented Band", MakerNames: []string{"The Invented Band"}, Cast: []int64{5}, Kind: "Album", Tracks: 10}
	story := samework.Facts{Title: "The Glass Orchard", Year: 1984, Maker: 5, MakerName: "Ida Invented", MakerNames: []string{"Ida Invented"}, Cast: []int64{5}}

	cases := []struct {
		name   string
		policy samework.Policy
		a, b   samework.Facts
		want   samework.Level
	}{
		{"film listed twice", film, picture, picture, samework.Same},
		{"punctuation, ampersand and a trailing first part", film,
			with(picture, func(f *samework.Facts) { f.Title = "Salt & Stone: #1" }),
			with(picture, func(f *samework.Facts) { f.Title = "Salt and Stone" }), samework.Same},
		{"remake", film, picture, with(picture, func(f *samework.Facts) { f.Year = 2019 }), samework.Other},
		{"numbered sequel", film, picture, with(picture, func(f *samework.Facts) { f.Title += " 2" }), samework.Other},
		{"sequels of two numbers", film,
			with(picture, func(f *samework.Facts) { f.Title += " 2" }), with(picture, func(f *samework.Facts) { f.Title += " 3" }), samework.Other},
		{"other people", film, picture, with(picture, func(f *samework.Facts) { f.Cast = []int64{8, 9} }), samework.Other},
		{"run times far apart", film, picture, with(picture, func(f *samework.Facts) { f.RuntimeMs = 1_200_000 }), samework.Weak},
		{"a year apart", film, picture, with(picture, func(f *samework.Facts) { f.Year = 1991 }), samework.Weak},
		{"nothing but title and year", film,
			samework.Facts{Title: picture.Title, Year: 1990}, samework.Facts{Title: picture.Title, Year: 1990}, samework.Weak},
		{"a director's cut is a version", film, picture, with(picture, func(f *samework.Facts) { f.Title += " (Director's Cut)" }), samework.Version},
		{"series listed twice", series, picture, picture, samework.Same},
		{"series remade", series, picture, with(picture, func(f *samework.Facts) { f.Year = 2015 }), samework.Other},

		{"scene listed by two shops", scene, clip, with(clip, func(f *samework.Facts) { f.Date = "2020-03-03"; f.Cast = []int64{1} }), samework.Same},
		{"one shared performer of two casts", scene, clip, with(clip, func(f *samework.Facts) { f.Cast = []int64{1, 9} }), samework.Weak},
		{"scene and the film it is part of", scene, clip, with(clip, func(f *samework.Facts) { f.RuntimeMs = 9_000_000 }), samework.Weak},
		{"two shops' dates, one cast, a run time unknown", scene, clip, with(clip, func(f *samework.Facts) { f.Date = "2020-03-20"; f.RuntimeMs = 0 }), samework.Same},
		{"dates apart, one cast, another length", scene, clip, with(clip, func(f *samework.Facts) { f.Date = "2020-03-20"; f.RuntimeMs = 1_700_000 }), samework.Weak},
		{"two shops' dates, one run time", scene, clip, with(clip, func(f *samework.Facts) { f.Date = "2020-03-20"; f.Cast = []int64{1} }), samework.Same},
		{"released weeks apart, neither agrees", scene, clip,
			with(clip, func(f *samework.Facts) { f.Date = "2020-03-20"; f.Cast = []int64{1}; f.RuntimeMs = 1_700_000 }), samework.Weak},
		{"titled by the performer", scene,
			with(clip, func(f *samework.Facts) { f.Title = "Ana Ash & Ben" }), with(clip, func(f *samework.Facts) { f.Title = "Ana Ash & Ben" }), samework.Weak},
		{"a studio alone, run time unknown", scene,
			with(clip, func(f *samework.Facts) { f.Cast = nil; f.RuntimeMs = 0 }), with(clip, func(f *samework.Facts) { f.Cast = nil }), samework.Weak},

		{"album listed twice", album, record, record, samework.Same},
		{"another artist", album, record, with(record, func(f *samework.Facts) { f.Maker, f.Cast = 6, []int64{6} }), samework.Other},
		{"single and its album", album, record, with(record, func(f *samework.Facts) { f.Kind = "Single" }), samework.Other},
		{"two mixes of a single", album,
			with(record, func(f *samework.Facts) { f.Title += " (Morning mix)" }),
			with(record, func(f *samework.Facts) { f.Title += " (Evening Mix)" }), samework.Version},
		{"a mix and the single", album, record, with(record, func(f *samework.Facts) { f.Title += " [Club Mix]" }), samework.Version},
		{"a remix is another recording", album, record, with(record, func(f *samework.Facts) { f.Title += " (Club Remix)" }), samework.Other},
		{"live recording", album, record, with(record, func(f *samework.Facts) { f.Title += " (Live)" }), samework.Other},
		{"live album of the title", album, record, with(record, func(f *samework.Facts) { f.Kind = "Album+Live" }), samework.Other},
		{"self-titled of another year", album,
			with(record, func(f *samework.Facts) { f.Title = "The Invented Band" }),
			with(record, func(f *samework.Facts) { f.Title = "The Invented Band"; f.Year = 2003 }), samework.Other},
		{"another featured artist", album,
			with(record, func(f *samework.Facts) { f.Cast = []int64{5, 8} }), with(record, func(f *samework.Facts) { f.Cast = []int64{5, 9} }), samework.Weak},
		{"one credit more", album, record, with(record, func(f *samework.Facts) { f.Cast = []int64{5, 9} }), samework.Weak},
		{"two labels", album,
			with(record, func(f *samework.Facts) { f.Orgs = []int64{1} }), with(record, func(f *samework.Facts) { f.Orgs = []int64{2} }), samework.Weak},
		{"other tracklists", album, record, with(record, func(f *samework.Facts) { f.Tracks = 30 }), samework.Weak},
		{"compilations of one name", album,
			with(record, func(f *samework.Facts) { f.Title, f.Tracks = "Greatest Hits", 0 }),
			with(record, func(f *samework.Facts) { f.Title, f.Tracks = "Greatest Hits", 0 }), samework.Weak},
		{"various artists", album,
			with(record, func(f *samework.Facts) { f.MakerName = "Various Artists" }),
			with(record, func(f *samework.Facts) { f.MakerName = "Various Artists" }), samework.Weak},
		{"told apart by the source", album, record, with(record, func(f *samework.Facts) { f.Disambiguation = "second pressing" }), samework.Weak},

		{"book listed twice", novel, story, story, samework.Same},
		{"another author", novel, story, with(story, func(f *samework.Facts) { f.Maker, f.Cast = 6, []int64{6} }), samework.Other},
		{"next in its series", novel, story, with(story, func(f *samework.Facts) { f.Title += " 2" }), samework.Other},
		{"comics are for a person", volume, picture, picture, samework.Weak},
	}
	for _, c := range cases {
		c.a.ID, c.b.ID = 1, 2
		for _, pair := range [][2]samework.Facts{{c.a, c.b}, {c.b, c.a}} {
			if got := samework.Judge(c.policy, pair[0], pair[1], 2); got.Level != c.want {
				t.Errorf("%s: %+v, want level %d", c.name, got, c.want)
			}
		}
	}
}

func TestJudge_ACommonTitleNeitherMergesNorIsSuggested(t *testing.T) {
	picture := samework.Facts{Title: "Intro", Year: 1990, Cast: []int64{1}}
	if got := samework.Judge(film, picture, picture, 7); got.Level != samework.Other {
		t.Errorf("seven works of one title: %+v", got)
	}
}

// A leading maker's name is a weak form: suggested, never folded.
func TestJudge_MakersNameInTheTitle(t *testing.T) {
	plain := samework.Facts{Title: "Harbour Nights 2", Year: 2010, Cast: []int64{1}, MakerNames: []string{"Jo Invented"}}
	named := plain
	named.Title = "Jo Invented's Harbour Nights 2"
	for _, pair := range [][2]samework.Facts{{plain, named}, {named, plain}} {
		if got := samework.Judge(film, pair[0], pair[1], 1); got.Level != samework.Weak {
			t.Errorf("%+v, want weak", got)
		}
	}
}

func TestOrder_KeepsTheOneWithFilesThenMonitoredThenRicher(t *testing.T) {
	work := func(id, files int64, monitored bool, richness int64) library.DuplicateWork {
		return library.DuplicateWork{Facts: samework.Facts{ID: id}, Files: files, Monitored: monitored, Richness: richness}
	}
	cases := []struct {
		name string
		a, b library.DuplicateWork
		keep int64
	}{
		{"files beat monitored", work(1, 0, true, 9), work(2, 1, false, 0), 2},
		{"monitored beats richer", work(1, 0, false, 9), work(2, 0, true, 0), 2},
		{"richer beats older", work(1, 0, false, 1), work(2, 0, false, 2), 2},
		{"older otherwise", work(1, 3, true, 2), work(2, 1, true, 2), 1},
	}
	for _, c := range cases {
		for _, pair := range [][2]library.DuplicateWork{{c.a, c.b}, {c.b, c.a}} {
			drop, keep := duplicates.Order(pair[0], pair[1])
			if keep.ID != c.keep || drop.ID != 3-c.keep {
				t.Errorf("%s: kept %d, dropped %d", c.name, keep.ID, drop.ID)
			}
		}
	}
}
