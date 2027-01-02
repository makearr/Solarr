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
		{"other people", film, picture, with(picture, func(f *samework.Facts) { f.Cast, f.CastNames = []int64{8, 9}, nil }), samework.Other},
		{"run times far apart", film, picture, with(picture, func(f *samework.Facts) { f.RuntimeMs = 1_200_000 }), samework.Other},
		{"nothing but a short title", film,
			samework.Facts{Title: "Bang It", Year: 1990}, samework.Facts{Title: "Bang It", Year: 1990}, samework.Other},
		{"nothing but a long title, years unknown", film,
			samework.Facts{Title: picture.Title}, samework.Facts{Title: picture.Title}, samework.Other},
		{"years apart, one person shared, no run time", film, picture,
			with(picture, func(f *samework.Facts) { f.Year, f.RuntimeMs, f.Cast, f.CastNames = 1993, 0, []int64{1}, nil }), samework.Other},
		{"one shop lists a cast differently", scene,
			with(clip, func(f *samework.Facts) { f.Cast = []int64{1, 2, 3} }), with(clip, func(f *samework.Facts) { f.Cast = []int64{1, 2, 4} }), samework.Same},
		{"casts, studios and release dates differ", scene,
			with(clip, func(f *samework.Facts) { f.Cast = []int64{1, 2, 3} }),
			with(clip, func(f *samework.Facts) {
				f.Cast, f.Orgs, f.Date = []int64{1, 2, 4}, []int64{8}, "2020-11-20"
			}), samework.Same},
		{"casts differ, one run time unknown", scene,
			with(clip, func(f *samework.Facts) { f.Cast = []int64{1, 2, 3} }),
			with(clip, func(f *samework.Facts) { f.Cast, f.RuntimeMs = []int64{1, 2, 4}, 0 }), samework.Same},
		{"a few people of many, one run time unknown", scene,
			with(clip, func(f *samework.Facts) { f.Cast, f.CastNames = []int64{1, 2, 9}, nil }),
			with(clip, func(f *samework.Facts) { f.Cast, f.CastNames, f.RuntimeMs = []int64{1, 2, 3, 4, 5, 6}, nil, 0 }), samework.Weak},
		{"casts differ, run times 4 % apart", scene,
			with(clip, func(f *samework.Facts) { f.Cast = []int64{1, 2, 3} }),
			with(clip, func(f *samework.Facts) { f.Cast, f.RuntimeMs = []int64{1, 2, 4}, 1_875_000 }), samework.Same},
		{"casts differ, run times 20 % apart", scene,
			with(clip, func(f *samework.Facts) { f.Cast = []int64{1, 2, 3} }),
			with(clip, func(f *samework.Facts) { f.Cast, f.RuntimeMs = []int64{1, 2, 4}, 2_250_000 }), samework.Weak},
		{"a numbered part stated years apart", scene,
			with(clip, func(f *samework.Facts) { f.Title += " 4" }),
			with(clip, func(f *samework.Facts) { f.Title, f.Year, f.Date = f.Title+" 4", 2017, "2017-05-05" }), samework.Same},
		{"an unnumbered title years apart", scene, clip,
			with(clip, func(f *samework.Facts) { f.Year, f.Date = 2017, "2017-05-05" }), samework.Weak},
		{"one record opens with the maker's name", scene,
			with(clip, func(f *samework.Facts) {
				f.Title, f.MakerNames, f.RuntimeMs = "Ida Invented's "+f.Title, []string{"Ida Invented"}, 1_875_000
			}),
			with(clip, func(f *samework.Facts) { f.Date = "2020-04-05" }), samework.Same},
		{"two makers' works of one series title", scene,
			with(clip, func(f *samework.Facts) { f.Title, f.MakerNames = "Ida Invented's "+f.Title, []string{"Ida Invented"} }),
			with(clip, func(f *samework.Facts) { f.Title, f.MakerNames = "Mae Madeup's "+f.Title, []string{"Mae Madeup"} }), samework.Weak},
		{"two spellings of one performer", scene,
			with(clip, func(f *samework.Facts) { f.Cast, f.CastNames = []int64{1, 2}, []string{"Rosalinda Vale", "Ben Birch"} }),
			with(clip, func(f *samework.Facts) {
				f.Cast, f.CastNames, f.Date = []int64{11, 12}, []string{"Rosalinde Vale", "Ben Birch"}, "2020-12-01"
			}), samework.Same},
		{"two short first names a letter apart", scene,
			with(clip, func(f *samework.Facts) { f.Cast, f.CastNames = []int64{1, 2}, []string{"Anna Vale", "Ben Birch"} }),
			with(clip, func(f *samework.Facts) { f.Cast, f.CastNames = []int64{11, 12}, []string{"Anne Vale", "Ben Birch"} }), samework.Weak},
		{"one title, no year, one artist", album,
			with(record, func(f *samework.Facts) { f.Year = 0 }), with(record, func(f *samework.Facts) { f.Year = 0 }), samework.Same},
		{"a self-titled album, no year", album,
			with(record, func(f *samework.Facts) { f.Year, f.Title = 0, f.MakerName }),
			with(record, func(f *samework.Facts) { f.Year, f.Title = 0, f.MakerName }), samework.Other},
		{"a live version", album, record, with(record, func(f *samework.Facts) { f.Title += " (Live)" }), samework.Other},
		{"scenes of a generic title", scene,
			samework.Facts{Title: "Scene 1", Year: 2020, Cast: []int64{1, 2}}, samework.Facts{Title: "Scene 1", Year: 2020, Cast: []int64{3, 4}}, samework.Other},
		{"two spellings of the performers", scene,
			with(clip, func(f *samework.Facts) { f.Cast, f.CastKeys = []int64{1, 2}, [][]string{{"anaash"}, {"benbirch"}} }),
			with(clip, func(f *samework.Facts) {
				f.Cast, f.CastKeys = []int64{11, 12}, [][]string{{"anaash"}, {"bennybirch", "benbirch"}}
			}), samework.Same},
		{"single and album of a title", album, record, with(record, func(f *samework.Facts) { f.Kind = "" }), samework.Other},
		{"one artist's title in two years", album, record, with(record, func(f *samework.Facts) { f.Year = 2002 }), samework.Other},
		{"run times some way apart", film, picture, with(picture, func(f *samework.Facts) { f.RuntimeMs = 5_000_000 }), samework.Weak},
		{"a year apart", film, picture, with(picture, func(f *samework.Facts) { f.Year = 1991 }), samework.Weak},
		{"nothing but title and year", film,
			samework.Facts{Title: picture.Title, Year: 1990}, samework.Facts{Title: picture.Title, Year: 1990}, samework.Weak},
		{"a director's cut is a version", film, picture, with(picture, func(f *samework.Facts) { f.Title += " (Director's Cut)" }), samework.Version},
		{"series listed twice", series, picture, picture, samework.Same},
		{"series remade", series, picture, with(picture, func(f *samework.Facts) { f.Year = 2015 }), samework.Other},

		{"scene listed by two shops", scene, clip, with(clip, func(f *samework.Facts) { f.Date = "2020-03-03"; f.Cast = []int64{1} }), samework.Same},
		{"one shared performer of two casts", scene, clip, with(clip, func(f *samework.Facts) { f.Cast, f.CastNames = []int64{1, 9}, nil }), samework.Weak},
		{"scene and the film it is part of", scene, clip, with(clip, func(f *samework.Facts) { f.RuntimeMs = 9_000_000 }), samework.Other},
		{"two shops' dates, one cast, a run time unknown", scene, clip, with(clip, func(f *samework.Facts) { f.Date = "2020-03-20"; f.RuntimeMs = 0 }), samework.Same},
		{"dates apart, one cast, another length", scene, clip, with(clip, func(f *samework.Facts) { f.Date = "2020-03-20"; f.RuntimeMs = 1_700_000 }), samework.Same},
		{"two shops' dates, one run time", scene, clip, with(clip, func(f *samework.Facts) { f.Date = "2020-03-20"; f.Cast = []int64{1} }), samework.Same},
		{"released weeks apart, neither agrees", scene, clip,
			with(clip, func(f *samework.Facts) { f.Date = "2020-03-20"; f.Cast = []int64{1}; f.RuntimeMs = 1_700_000 }), samework.Weak},
		{"titled by the performer", scene,
			with(clip, func(f *samework.Facts) { f.Title = "Ana Ash & Ben" }),
			with(clip, func(f *samework.Facts) { f.Title, f.Date, f.RuntimeMs = "Ana Ash & Ben", "2020-06-01", 1_700_000 }), samework.Other},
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
