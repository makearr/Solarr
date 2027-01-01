package adult

import (
	"context"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/platform/fsx"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/parseadult"

	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/metadata/stashbox"
	"github.com/makearr/Solarr/internal/platform/clock"
)

func TestImporter_Fit(t *testing.T) {
	importer := NewImporter(ImporterConfig{})
	for name, tc := range map[string]struct {
		file string
		want float64
	}{
		"a release saying XXX": {"Studio.20.05.14.Title.XXX.1080p.mp4", batch.FitDecisive},
		"a scene named by day": {"[Studio] Title (2020-05-14).mp4", batch.FitCertain},
		"a film named by year": {"Film (2001).mkv", 0},
		"sound":                {"01.flac", 0},
	} {
		if got := importer.Fit(inspect.Unit{Media: []inspect.File{{RelPath: tc.file, SizeBytes: 900}}}); got != tc.want {
			t.Errorf("%s: fit %v, want %v", name, got, tc.want)
		}
	}
}

// "HD" is a quality tag in most names and part of the title in some: the title as written still names the scene.
func TestPickCandidate_AWordTheParserTakesForQualityMayBeTheTitles(t *testing.T) {
	info, ok := parseadult.ParsePath("Some Studio/Mara HD #003 Part A (2008-02-12)/[Some Studio] Mara HD #003 Part A (2008-02-12) - Mara.mp4")
	if !ok || info.Title == info.Raw {
		t.Fatalf("parsed %+v, want the quality word taken out of the title", info)
	}
	listed := []Candidate{{Title: "Mara HD #003 Part A", Date: "2008-02-12"}, {Title: "Mara HD #003 Part B", Date: "2008-02-12", Rank: 1}}
	pick, confidence, picked := pickCandidate(listed, info)
	if !picked || pick.Title != "Mara HD #003 Part A" || confidence != model.FolderExactMatch {
		t.Errorf("picked %v %q %v, want part A", picked, pick.Title, confidence)
	}
}

// A file name cannot hold the colon of "2:14h" and drops it without a space.
func TestPickCandidate_ANumbersColonIsDroppedFromTheFileName(t *testing.T) {
	info := parseadult.Info{Title: "Mara - Night Shift 214h of it", Date: "2024-03-20"}
	listed := []Candidate{{Title: "Mara - Night Shift 2:14h of it", Date: "2024-03-20"}, {Title: "Mara - Night Shift 2:26h of it", Date: "2024-03-20", Rank: 1}}
	pick, confidence, picked := pickCandidate(listed, info)
	if !picked || pick.Title != listed[0].Title || confidence != model.FolderExactMatch {
		t.Errorf("picked %v %q %v, want the 2:14h one", picked, pick.Title, confidence)
	}
}

// A day listing fetched ahead that names the file exactly settles it; anything less goes on to the providers' search.
func TestADayListingAloneSettlesAFileItNamesExactly(t *testing.T) {
	night := stashbox.Scene{ID: "sb-1", Title: "Class Two", ReleaseDate: "2020-05-14", Studio: &stashbox.Studio{Name: "Night Studio"}}
	server := &fakeServer{scenes: []stashbox.Scene{night}}
	service := Service{Servers: map[string]Server{ProviderStashDB: server}, Sources: []string{sourceWhisparr, ProviderStashDB}, Memo: NewSearchMemo(clock.NewFakeAtEpoch())}
	resolver := Resolver{Service: service}
	settled := func(found []Candidate) bool {
		_, confidence, ok := pickCandidate(found, parseadult.Info{Title: "Class Two", Date: "2020-05-14"})
		return ok && confidence == model.FolderExactMatch
	}
	info := parseadult.Info{Title: "Class Two", Date: "2020-05-14"}
	if found, ok := resolver.settledByDay(0, info, settled); ok {
		t.Fatalf("settled by %+v before anything was fetched", found)
	}
	service.PrefetchDays(t.Context(), 0, []Hint{{Title: info.Title, Date: info.Date}})
	asked := len(server.asked)
	found, ok := resolver.settledByDay(0, info, settled)
	if !ok || len(found) != 1 || found[0].IDs.StashDB != "sb-1" || len(server.asked) != asked {
		t.Errorf("found %+v (%v) after %d more requests, want the listed scene and none", found, ok, len(server.asked)-asked)
	}
	if found, ok := resolver.settledByDay(0, info, nil); ok {
		t.Errorf("a library that asks every provider took %+v", found)
	}
}

// One source pads a scene's numbers where a file does not, and scene 1 is not scene 10.
func TestPickCandidate_ANumbersLeadingZeroIsNoDifference(t *testing.T) {
	info := parseadult.Info{Title: "Night Shift #04 - Scene 1", Date: "2013-04-06"}
	listed := []Candidate{{Title: "Night Shift #04, Scene #10", Date: "2013-04-06"}, {Title: "Night Shift #04, Scene #01", Date: "2013-04-06", Rank: 1}}
	pick, confidence, picked := pickCandidate(listed, info)
	if !picked || pick.Title != listed[1].Title || confidence != model.FolderExactMatch {
		t.Errorf("picked %v %q %v, want scene #01", picked, pick.Title, confidence)
	}
	if pick, _, picked := pickCandidate(listed[:1], info); picked {
		t.Errorf("scene 1 was taken for %q", pick.Title)
	}
}

// A behind-the-scenes extra of the day is not the scene a file names without that prefix, and the other way round.
func TestPickCandidate_AnExtraIsNotTheSceneBesideIt(t *testing.T) {
	listed := []Candidate{{Title: "BTS-Night Shift #02", Date: "2012-02-01"}, {Title: "Night Shift #02, Scene #02", Date: "2012-02-01", Rank: 1}}
	for file, want := range map[string]string{"Night Shift #02": listed[1].Title, "BTS-Night Shift #02": listed[0].Title} {
		pick, _, picked := pickCandidate(listed, parseadult.Info{Title: file, Date: "2012-02-01"})
		if !picked || pick.Title != want {
			t.Errorf("%s: picked %v %q, want %q", file, picked, pick.Title, want)
		}
	}
}

// The parser drops the ellipsis of a name cut mid-word, and a file's long dash is the listing's hyphen.
func TestPickCandidate_ACutNameAndALongDashStillNameTheScene(t *testing.T) {
	for file, listed := range map[string]string{
		"Night Rules The Guests Can Us":  "Night Rules: The Guests Can Use Me Too",
		"A Day With Mara \u2013 Scene 3": "A Day With: Mara - Scene 3",
		"Mara\u2019s Sweet Night":        "Mara's Sweet Night",
		"Part 1 of the 2010 Night Shift": "Extras: Part 1 of the 2010 Night Shift",
	} {
		pick, _, picked := pickCandidate([]Candidate{{Title: listed, Date: "2020-05-14"}}, parseadult.Info{Title: file, Date: "2020-05-14"})
		if !picked {
			t.Errorf("%q did not take %q (%q)", file, listed, pick.Title)
		}
	}
	for file, listed := range map[string]string{"Night Shift 1": "Night Shift 12", "2 Night Shifts": "12 Night Shifts"} {
		if pick, _, picked := pickCandidate([]Candidate{{Title: listed, Date: "2020-05-14"}}, parseadult.Info{Title: file, Date: "2020-05-14"}); picked {
			t.Errorf("%q was taken for %q", file, pick.Title)
		}
	}
}

// An extra listed alone is taken only loosely: an exact answer would end the search before the scene is listed.
func TestPickCandidate_AnExtraAloneIsNeverExact(t *testing.T) {
	pick, confidence, picked := pickCandidate([]Candidate{{Title: "BTS-Night Shift #02", Date: "2012-02-01"}}, parseadult.Info{Title: "Night Shift #02", Date: "2012-02-01"})
	if !picked || confidence != model.FolderLooseMatch || pick.Title != "BTS-Night Shift #02" {
		t.Errorf("picked %v %q %v, want the extra, loosely", picked, pick.Title, confidence)
	}
}

// A release named only by studio, day and performers is the studio's one scene of that day with one of those performers.
func TestPickCandidate_AStudioDayAndPerformerNameTheScene(t *testing.T) {
	info := parseadult.Info{Studio: "Night Studio", Date: "2020-05-08", Title: "Ada Vale Series", Words: "Ada Vale Series"}
	listed := []Candidate{
		{Title: "Lathering Ada", Studio: "Night Studio - Series", Date: "2020-05-08", Performers: []string{"Ada Vale"}},
		{Title: "Other Day", Studio: "Night Studio", Date: "2020-07-01", Performers: []string{"Ada Vale"}, Rank: 1},
		{Title: "Other Studio", Studio: "Day Studio", Date: "2020-05-08", Performers: []string{"Ada Vale"}, Rank: 2},
	}
	pick, confidence, picked := pickCandidate(listed, info)
	if !picked || pick.Title != "Lathering Ada" || confidence != model.FolderLooseMatch {
		t.Errorf("picked %v %q %v, want the scene of that studio on that day", picked, pick.Title, confidence)
	}
	listed = append(listed, Candidate{Title: "Second Scene", Studio: "Night Studio", Date: "2020-05-08", Performers: []string{"Ada Vale"}, Rank: 3})
	if _, _, picked := pickCandidate(listed, info); picked {
		t.Error("two scenes of the day with the performer: a person decides")
	}
	// No scene of the named studio that day: the one scene of the day with the performer is it.
	listed = []Candidate{
		{Title: "Public Pool", Studio: "Other Site", Date: "2020-05-08", Performers: []string{"Ada Vale"}},
		{Title: "Someone Else", Studio: "Other Site", Date: "2020-05-08", Performers: []string{"Bo Mann"}, Rank: 1},
	}
	if pick, _, picked := pickCandidate(listed, info); !picked || pick.Title != "Public Pool" {
		t.Errorf("picked %v %q, want the day's one scene with the performer", picked, pick.Title)
	}
	listed = append(listed, Candidate{Title: "Public Pool 2", Studio: "Third Site", Date: "2020-05-08", Performers: []string{"Ada Vale"}, Rank: 2})
	if _, _, picked := pickCandidate(listed, info); picked {
		t.Error("two scenes of the day with the performer at other studios: a person decides")
	}
}

// A release dated by its group's upload, whose words are performers and then the scene's title, names the studio's scene listed weeks earlier.
func TestPickCandidate_TheTitleAtTheEndOfAReleaseNamesTheStudiosScene(t *testing.T) {
	info := parseadult.Info{Studio: "Night Studio", Date: "2023-07-01", Title: "Ada Vale And Bo Mann Fun In The Sun", Words: "Ada Vale And Bo Mann Fun In The Sun"}
	listed := []Candidate{
		{Title: "Fun In The Sun", Studio: "Night Studio", Date: "2023-06-07"},
		{Title: "Fun Day By The Sea", Studio: "Night Studio", Date: "2023-05-06", Rank: 1},
	}
	if pick, confidence, picked := pickCandidate(listed, info); !picked || pick.Title != "Fun In The Sun" || confidence != model.FolderLooseMatch {
		t.Errorf("picked %v %q %v, want the title at the end", picked, pick.Title, confidence)
	}
	listed[0].Date = "2022-01-01"
	if _, _, picked := pickCandidate(listed, info); picked {
		t.Error("a scene listed a year earlier is not this release")
	}
}

func TestImporter_ScreenClaimsAMarkedAFolderNamedOrAFingerprintedVideoAndNoOther(t *testing.T) {
	fsys := fsx.NewMem(clock.NewFakeAtEpoch())
	if err := fsys.MkdirAll("/in/Film (2001)", 0o755); err != nil {
		t.Fatal(err)
	}
	body := make([]byte, 300<<10)
	for i := range body {
		body[i] = byte(i % 251)
	}
	file, err := fsys.Create("/in/Film (2001)/Film (2001).mkv")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = file.Write(body)
	_ = file.Close()
	hash, err := library.OSHash(fsys, "/in/Film (2001)/Film (2001).mkv", int64(len(body)))
	if err != nil || hash == "" {
		t.Fatalf("OSHash = %q, %v", hash, err)
	}
	server := &fakeServer{byPrints: map[string]stashbox.Scene{hash: stashScene()}}
	service := Service{Servers: map[string]Server{ProviderStashDB: server}, Sources: []string{ProviderStashDB}}
	importer := NewImporter(ImporterConfig{FS: fsys, Resolver: Resolver{Service: service}})
	size := int64(len(body))
	unit := func(directory, file string) inspect.Unit {
		return inspect.Unit{Directory: directory, Media: []inspect.File{{RelPath: directory + "/" + file, SizeBytes: size}}}
	}
	for name, tc := range map[string]struct {
		unit inspect.Unit
		want string
	}{
		"marked XXX in the file":   {unit("Other", "Name.XXX.1080p.mkv"), "its name is marked XXX"},
		"marked XXX in the folder": {unit("Name XXX", "a.mkv"), "its name is marked XXX"},
		"a folder naming it adult": {unit("porn/Name", "a.mkv"), "its folder names it adult"},
		"a known fingerprint":      {unit("Film (2001)", "Film (2001).mkv"), "a stash-box server knows its fingerprint"},
		"a plain film":             {unit("Other", "Other (2002).mkv"), ""},
		"sound":                    {inspect.Unit{Directory: "XXX", Media: []inspect.File{{RelPath: "XXX/a.flac", SizeBytes: size}}}, ""},
	} {
		if got := importer.Screen(t.Context(), 0, "/in", tc.unit); got != tc.want {
			t.Errorf("%s: screen = %q, want %q", name, got, tc.want)
		}
	}
}

type fixedNames struct{ studios []string }

func (f fixedNames) Of(context.Context, string) ([]string, error) {
	return f.studios, nil
}

func TestImporter_ScreenClaimsAFileNamingAHeldStudioButNeverOnlyHeldPeopleOrAShortName(t *testing.T) {
	importer := NewImporter(ImporterConfig{
		Held:       fixedNames{studios: []string{"Invented Pictures", "Red"}},
		ImportDeps: works.ImportDeps{FS: fsx.NewMem(clock.NewFakeAtEpoch()), Clock: clock.NewFakeAtEpoch()},
	})
	unit := func(file string) inspect.Unit {
		return inspect.Unit{Directory: "In", Media: []inspect.File{{RelPath: "In/" + file, SizeBytes: 900}}}
	}
	for name, tc := range map[string]struct{ file, want string }{
		"a held studio":   {"Invented.Pictures.20.05.14.mp4", "it names the studio invented pictures, held in the adult library"},
		"two held people": {"Ada Vale and Bo Marsh.mp4", ""},
		"a credited name inside an episode title": {"The Team - 1x03 - The Trouble with Ada Vale.mkv", ""},
		"one held person":                         {"Ada Vale.mp4", ""},
		"a studio too short":                      {"Red Planet (2001).mkv", ""},
		"nothing held":                            {"Film (2001).mkv", ""},
	} {
		if got := importer.Screen(t.Context(), 0, "/in", unit(tc.file)); got != tc.want {
			t.Errorf("%s: screen = %q, want %q", name, got, tc.want)
		}
	}
}

// A person who points an import at a folder named for adult content has said what is in it, whatever its files are called.
func TestImporter_ScreenClaimsAUnitFromASourceFolderNamedAdult(t *testing.T) {
	importer := NewImporter(ImporterConfig{ImportDeps: works.ImportDeps{FS: fsx.NewMem(clock.NewFakeAtEpoch()), Clock: clock.NewFakeAtEpoch()}})
	unit := inspect.Unit{Directory: "", Media: []inspect.File{{RelPath: "Ada Vale tease.mp4", SizeBytes: 900}}}
	for source, want := range map[string]string{
		"/mnt/in/porn/ada":    "the folder it was imported from names it adult",
		"/mnt/in/pornography": "",
		"/mnt/in/films":       "",
	} {
		if got := importer.Screen(t.Context(), 0, source, unit); got != want {
			t.Errorf("source %s: screen = %q, want %q", source, got, want)
		}
	}
}

// Many studios are one ordinary word: it claims only where a release puts a studio, and never what its own library
// identified; a name of several words claims wherever it stands.
func TestImporter_ScreenPathTakesAOneWordStudioOnlyWhereAReleasePutsOne(t *testing.T) {
	importer := NewImporter(ImporterConfig{
		Held:       fixedNames{studios: []string{"Harbour", "Invented Pictures"}},
		ImportDeps: works.ImportDeps{FS: fsx.NewMem(clock.NewFakeAtEpoch()), Clock: clock.NewFakeAtEpoch()},
	})
	const word, phrase = "it names the studio harbour, held in the adult library", "it names the studio invented pictures, held in the adult library"
	for name, tc := range map[string]struct {
		path       string
		identified bool
		want       string
	}{
		"a word of a film's title":       {"The Harbour Lights (2001)/The Harbour Lights (2001).mkv", false, ""},
		"a word ending a title":          {"Safe Harbour.mkv", false, ""},
		"a title of dotted words":        {"Harbour.Lights.2001.1080p.mkv", false, ""},
		"a tag at the end":               {"Night Class [Harbour].mp4", false, ""},
		"a word of an album":             {"Band/Harbour Songs (2001)/01 Harbour.flac", false, ""},
		"studio before a dash":           {"Harbour - Night Class.mp4", false, word},
		"studio before a date":           {"Harbour.20.05.14.Night.Class.mp4", false, word},
		"studio before a long date":      {"Harbour.2020.05.14.Night.Class.mp4", false, word},
		"studio in brackets":             {"[Harbour] Night Class (2020-05-14).mp4", false, word},
		"a release folder":               {"Harbour - Night Class/file.mp4", false, word},
		"a folder of that name":          {"Harbour/Night Class.mp4", false, word},
		"identified by its own library":  {"Harbour - Night Class.mp4", true, ""},
		"identified, folder and phrase":  {"Harbour/Invented Pictures.mp4", true, ""},
		"several words anywhere":         {"The Invented Pictures Story.mp4", false, phrase},
		"several words in a film":        {"The Invented Pictures Story (2001).mkv", false, ""},
		"several words in an episode":    {"The Team - 1x03 - Invented Pictures.mkv", false, ""},
		"several words, dated release":   {"Invented Pictures.20.05.14.Night.Class.mp4", false, phrase},
		"several words, long date":       {"Night Class at Invented Pictures 2020.05.14.mp4", false, phrase},
		"several words before a dash":    {"Invented Pictures - Night Class (2019).mp4", false, phrase},
		"identified, marked all the way": {"Night Class XXX.mp4", true, "its name is marked XXX"},
	} {
		if got := importer.ScreenPath(t.Context(), tc.path, tc.identified); got != tc.want {
			t.Errorf("%s: screen = %q, want %q", name, got, tc.want)
		}
	}
}
