package parsemovie_test

import (
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/identify/parsemovie"
)

func TestParse(t *testing.T) {
	cases := []struct {
		name    string
		title   string
		year    int
		edition string
		group   string
	}{
		{"www.Example.org    -    Gadi 8 2011 1080p BluRay H 265-iVy", "Gadi 8", 2011, "", ""},
		{"[Example.to] Vorp.Sisters.2018.1080P-Dual", "Vorp Sisters", 2018, "", ""},
		{"The Plimbers [1977, BDRip-AVC] MVO + Original (Eng)", "The Plimbers", 1977, "", ""},
		{"The.Example.Film.1999.1080p.BluRay.x264-GROUP", "The Example Film", 1999, "", "GROUP"},
		{"The Example Film (1999)", "The Example Film", 1999, "", ""},
		{"The Example Film (1999).mkv", "The Example Film", 1999, "", ""},
		{"Example.Film.The.Movie.FRENCH.DVDRip.XviD-GRP.avi", "Example Film The Movie", 0, "", "GRP"},
		{"Example Film The Movie FRENCH DVDRip XviD-GRP", "Example Film The Movie", 0, "", "GRP"},
		{"The French Connection 1971 1080p BluRay x264-GRP", "The French Connection", 1971, "", "GRP"},
		{"Example &amp; Co 2017 1080p WEB-DL H264-GRP", "Example & Co", 2017, "", "GRP"},
		{"Sample.Runner.2049.2017.2160p.UHD.BluRay.x265-TERMINAL", "Sample Runner 2049", 2017, "", "TERMINAL"},
		{"2001.A.Cfago.Utenkoa.1968.1080p.BluRay.x264-AMIABLE", "2001 A Cfago Utenkoa", 1968, "", "AMIABLE"},
		{"1917.2019.1080p.BluRay.x264-SPARKS", "1917", 2019, "", "SPARKS"},
		{"1917 (2019)", "1917", 2019, "", ""},
		{"2012.2009.720p.BluRay.x264", "2012", 2009, "", ""},
		{"10,000 XS (2008).mp4", "10,000 XS", 2008, "", ""},
		{"Xio Afgumm! The Koffbi Dotuo (2018).mkv", "Xio Afgumm! The Koffbi Dotuo", 2018, "", ""},
		{"Sample.Runner.1982.Final.Cut.1080p.BluRay.x264-GRP", "Sample Runner", 1982, "Final Cut", "GRP"},
		{"Utiokm.1986.Directors.Cut.1080p.BluRay.x264-GRP", "Utiokm", 1986, "Director's Cut", "GRP"},
		{"Alibaxuwgi Sed (1979) {edition-Redux}", "Alibaxuwgi Sed", 1979, "Redux", ""},
		{"Cige.2021.IMAX.2160p.WEB-DL.DDP5.1.Atmos.HDR.H.265-FLUX", "Cige", 2021, "IMAX", "FLUX"},
		{"The.Fozb.of.the.Sewcd.The.Davinn.of.the.Kosl.2003.EXTENDED.1080p.BluRay.x264-GRP", "The Fozb of the Sewcd The Davinn of the Kosl", 2003, "Extended", "GRP"},
		{"Movie Title (2010) [1080p] [BluRay] [YTS.MX]", "Movie Title", 2010, "", ""},
		{"Some.Movie.2015.MULTi.1080p.WEB.H264-NOGRP", "Some Movie", 2015, "", ""},
		{"Pazegamu.2019.KOREAN.1080p.BluRay.x264-GRP", "Pazegamu", 2019, "", "GRP"},
		{"Fhuhetur.Ojue.2001.720p.BluRay.x264-GRP", "Fhuhetur Ojue", 2001, "", "GRP"},
		{"Ewadui (2001)", "Ewadui", 2001, "", ""},
		{"Wjibxajmu's Leb (2006)", "Wjibxajmu's Leb", 2006, "", ""},
		{"Tixihu Leb (2024)", "Tixihu Leb", 2024, "", ""},
		{"Nusjbin or (The Izuxmatnov Tecmeu of Omnesaxho) (2014)", "Nusjbin or (The Izuxmatnov Tecmeu of Omnesaxho)", 2014, "", ""},
		{"Ebulo Hugtel 3 ()", "Ebulo Hugtel 3", 0, "", ""},
		{"No Year Movie 1080p BluRay x264-GRP", "No Year Movie", 0, "", "GRP"},
		{"Uvvurwaih", "Uvvurwaih", 0, "", ""},
		{"Uncut Example (2019) 1080p BluRay", "Uncut Example", 2019, "", ""},
		{"The.Solut.Tah.Example.2004.1080p.BluRay.x264-GRP", "The Solut Tah Example", 2004, "", "GRP"},
	}
	for _, c := range cases {
		info, ok := parsemovie.Parse(c.name)
		if !ok {
			t.Errorf("%q: not parsed", c.name)
			continue
		}
		if info.Title != c.title || info.Year != c.year || info.Edition != c.edition {
			t.Errorf("%q: title %q year %d edition %q, want %q %d %q", c.name, info.Title, info.Year, info.Edition, c.title, c.year, c.edition)
		}
		if c.group != "" && info.ReleaseGroup != c.group {
			t.Errorf("%q: group %q, want %q", c.name, info.ReleaseGroup, c.group)
		}
	}
}

func TestParseIDsAndClaims(t *testing.T) {
	info, _ := parsemovie.Parse("The Example Film (1999) {imdb-tt0000001} {tmdb-603} [1080p]")
	if info.IMDb != "tt0000001" || info.TMDB != 603 || info.Title != "The Example Film" || info.Year != 1999 {
		t.Errorf("ids: %+v", info)
	}
	claims, _ := parsemovie.Parse("Cige.2021.2160p.WEB-DL.DDP5.1.HDR.H.265-FLUX")
	if claims.Claims.Resolution != 2160 || claims.Claims.Source != "webdl" || claims.Claims.VideoCodec != "h265" {
		t.Errorf("claims: %+v", claims.Claims)
	}
}

func TestParseAlternativeTitles(t *testing.T) {
	info, _ := parsemovie.Parse("La.Vita.e.Bella.AKA.Misu.Is.Kieolimet.1997.1080p.BluRay.x264-GRP")
	if info.Year != 1997 || len(info.AllTitles) != 2 || info.AllTitles[1] != "Misu Is Kieolimet" {
		t.Errorf("alternatives: %+v", info)
	}
}

func TestParsePathTakesTheFolderWhenTheFileHasNoYear(t *testing.T) {
	info, ok := parsemovie.ParsePath("Heat (1995)/movie.1080p.mkv")
	if !ok || info.Title != "Heat" || info.Year != 1995 || info.Claims.Resolution != 1080 {
		t.Errorf("folder: %+v ok=%v", info, ok)
	}
	info, ok = parsemovie.ParsePath("Heat (1995)/Heat (1995).en.srt")
	if !ok || info.Title != "Heat" || info.Year != 1995 {
		t.Errorf("file: %+v ok=%v", info, ok)
	}
}

func TestParsePathReadsIDsFromTheFilmFolder(t *testing.T) {
	cases := []struct {
		rel  string
		imdb string
		tmdb int64
	}{
		{"Example Film (2010) {tmdb-27205}/Example Film (2010) Bluray-1080p.mkv", "", 27205},
		{"Example Film (2010) [imdbid-tt1375666]/Example.Film.2010.1080p.mkv", "tt1375666", 0},
		{"Example Film (2010) {tmdb-27205}/Disc 1/Example Film (2010).mkv", "", 27205},
		{"Example Film (2010) {tmdb-27205}/BDMV/STREAM/00001.m2ts", "", 27205},
		{"Example Film (2010) {tmdb-27205}/Extras/Example Film (2010) trailer.mkv", "", 0},
		{"Example Film (2010) {tmdb-1}/Example Film (2010) {tmdb-2}.mkv", "", 2},
		{"Example Film (2010) tt1375666.mkv", "tt1375666", 0},
	}
	for _, c := range cases {
		info, ok := parsemovie.ParsePath(c.rel)
		if !ok || info.IMDb != c.imdb || info.TMDB != c.tmdb {
			t.Errorf("%q: imdb %q tmdb %d ok=%v, want %q %d", c.rel, info.IMDb, info.TMDB, ok, c.imdb, c.tmdb)
		}
	}
}

func TestParseAtDoesNotTakeAFutureNumberForTheYear(t *testing.T) {
	info, _ := parsemovie.ParseAt("Sample.Runner.2049.1080p.BluRay", 2026)
	if info.Title != "Sample Runner 2049" || info.Year != 0 {
		t.Errorf("future: %+v", info)
	}
	info, _ = parsemovie.ParseAt("Sample.Runner.2049.2017.1080p.BluRay", 2026)
	if info.Title != "Sample Runner 2049" || info.Year != 2017 {
		t.Errorf("with year: %+v", info)
	}
	info, _ = parsemovie.Parse("Sample.Runner.2049.1080p.BluRay")
	if info.Year != 2049 {
		t.Errorf("no clock: %+v", info)
	}
}

func TestParsePathAtReadsFileFolderAndDiscParentWithTheYearItKnows(t *testing.T) {
	info, _ := parsemovie.ParsePathAt("Sample Runner 2049 {tmdb-9}/Sample.Runner.2049.1080p.mkv", 2026)
	if info.Title != "Sample Runner 2049" || info.Year != 0 || info.TMDB != 9 {
		t.Errorf("file and folder: %+v", info)
	}
	info, _ = parsemovie.ParsePathAt("Sample Runner 2049 {tmdb-9}/Disc 1/Sample.Runner.2049.1080p.mkv", 2026)
	if info.Year != 0 || info.TMDB != 9 {
		t.Errorf("disc parent: %+v", info)
	}
	if folder, _ := parsemovie.ParseFolderAt("Sample Runner 2049/x.mkv", 2026); folder.Year != 0 {
		t.Errorf("folder: %+v", folder)
	}
	if info, _ := parsemovie.ParsePath("Sample Runner 2049/Sample.Runner.2049.1080p.mkv"); info.Year != 2049 {
		t.Errorf("no clock: %+v", info)
	}
}

func TestTitlesEndingInEditionWords(t *testing.T) {
	for name, want := range map[string]parsemovie.Info{
		"Copper.Lantern.Q.EXTENDED.CUT.2013.German.DL.1080p.BluRay.x264-GRP":   {Title: "Copper Lantern Q EXTENDED CUT", AllTitles: []string{"Copper Lantern Q EXTENDED CUT", "Copper Lantern Q"}, Year: 2013, Edition: "Extended"},
		"Copper.Lantern.Imax.2018.1080p.WEB-DL.H.264-GRP":                      {Title: "Copper Lantern Imax", AllTitles: []string{"Copper Lantern Imax", "Copper Lantern"}, Year: 2018, Edition: "IMAX"},
		"The.Final.Cut.2004.1080p.BluRay.x264-GRP":                             {Title: "The Final Cut", Year: 2004},
		"Copper.Lantern.German.DL.AC3.Dubbed..BluRay.x264-GRP":                 {Title: "Copper Lantern"},
		"[grp] Toward the Lantern (1980) [BD 1080p TrueHD].mkv":                {Title: "Toward the Lantern", Year: 1980},
		"[Grp] Copper Lantern v2 (1080p BD HEVC FLAC) [BF42B1C8].mkv":          {Title: "Copper Lantern"},
		"[grp] Copper Lantern - Goblin's Crown [BD 1080p FLAC] [CD298D48].mkv": {Title: "Copper Lantern - Goblin's Crown"},
	} {
		got, _ := parsemovie.Parse(name)
		if got.Title != want.Title || !slices.Equal(got.AllTitles, want.AllTitles) || got.Year != want.Year || got.Edition != want.Edition {
			t.Errorf("%q: %q %q %d %q, want %q %q %d %q", name, got.Title, got.AllTitles, got.Year, got.Edition, want.Title, want.AllTitles, want.Year, want.Edition)
		}
	}
}
