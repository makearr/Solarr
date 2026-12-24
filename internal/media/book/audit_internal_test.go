package book

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/parsebook"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/googlebooks"
	"github.com/makearr/Solarr/internal/metadata/openlibrary"
	"github.com/makearr/Solarr/internal/metadata/podcast"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// namesakes lists one title by two authors.
type namesakes struct{ *fakeOpenLibrary }

func (namesakes) Search(_ context.Context, title, author string, _ int) ([]openlibrary.Doc, error) {
	if author == "Unlisted Name" {
		return nil, nil
	}
	return []openlibrary.Doc{{Key: "/works/OL7W", Title: title, AuthorNames: []string{"Ines Vale"}}}, nil
}

func TestResolve_AHeldNamesakeByAnotherAuthorIsNotTheFilesBook(t *testing.T) {
	opened := openFollowLibrary(t)
	cl := clock.NewFakeAtEpoch()
	stored, err := library.NewSeries(opened).Upsert(t.Context(), cl.Now(), ToWrite(Ebook, Book{
		Title: "Homecoming", IDs: IDs{OpenLibrary: "OL6W"}, Credits: []Credit{{Name: "Mara Quell", Role: RoleAuthor}},
	}, cl.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := library.NewDesired(opened).EnsureAlbumItem(t.Context(), library.AlbumRequest{WorkID: stored.WorkID, CategoryID: 5, ProfileID: 3}); err != nil {
		t.Fatal(err)
	}
	format := Ebook
	format.Sources = []string{settings.BookSourceOpenLibrary}
	resolver := Resolver{Service: Service{
		Format: format, OpenLibrary: namesakes{&fakeOpenLibrary{}}, Series: library.NewSeries(opened), Reader: library.NewSeriesReader(opened),
		Exclusions: library.NewExclusions(opened), Clock: cl,
	}}
	for _, test := range []struct {
		author string
		held   bool
	}{{"Mara Quell", true}, {"", true}, {"Ines Vale", false}, {"Unlisted Name", true}} {
		workID, external, _, answered := resolver.Resolve(t.Context(), 5, parsebook.Info{Title: "Homecoming", Author: test.author})
		if (workID == stored.WorkID) != test.held || (external != nil) == test.held || !answered {
			t.Errorf("by %q: work %d, external %+v; want the held book %v", test.author, workID, external, test.held)
		}
	}
}

func TestDayOf_ADayAndMonthTagIsNoYear(t *testing.T) {
	for text, want := range map[string]string{"2512": "", "2024": "2024", "19991231": "1999", "1066": ""} {
		if got := dayOf(text); got != want {
			t.Errorf("dayOf(%q) = %q, want %q", text, got, want)
		}
	}
	if got := dayOfTags(mediatool.Tags{"TDAT": "2512", "year": "2021"}); got != "2021" {
		t.Errorf("dayOfTags = %q, want the year tag", got)
	}
}

type downShows struct{ err error }

func (d downShows) Search(context.Context, string, int) ([]podcast.Show, error) { return nil, d.err }
func (d downShows) ReadFeed(context.Context, string) (podcast.Feed, error) {
	return podcast.Feed{}, d.err
}

// What a show's files say of it is not wiped by a refresh the directory did not answer, or answered with nothing.
func TestRefreshShow_ADirectoryWithoutAnAnswerLeavesTheShowAsItIs(t *testing.T) {
	opened := openFollowLibrary(t)
	cl := clock.NewFakeAtEpoch()
	series, reader := library.NewSeries(opened), library.NewSeriesReader(opened)
	stored, err := series.Upsert(t.Context(), cl.Now(), ToWrite(Audiobook, Book{
		Title: "Daily Lantern", IsShow: true, Overview: "From the tags.", IDs: IDs{Podcast: PersonKey("Daily Lantern")},
		Credits: []Credit{{Name: "Mara Quell", Role: RoleAuthor}},
	}, cl.Now()))
	if err != nil {
		t.Fatal(err)
	}
	for _, failure := range []error{errors.New("down"), nil} {
		service := Service{Format: Audiobook, Shows: &ShowCache{Source: downShows{failure}}, Series: series, Reader: reader, Clock: cl}
		if _, err := service.Refresh(t.Context(), 7, stored.WorkID); errors.Is(err, media.ErrSourceUnavailable) != (failure != nil) {
			t.Errorf("directory error %v: refresh = %v", failure, err)
		}
		var description string
		if err := opened.Read().QueryRowContext(t.Context(), "SELECT description FROM work WHERE id = ?", stored.WorkID).Scan(&description); err != nil || description != "From the tags." {
			t.Errorf("directory error %v: description %q, %v; want it kept", failure, description, err)
		}
		if authors, err := reader.CreditedNames(t.Context(), stored.WorkID, RoleAuthor); err != nil || len(authors) != 1 {
			t.Errorf("directory error %v: authors %v, %v", failure, authors, err)
		}
	}
}

// A source that lists only other books does not hide the one that has the words asked for, and one book two sources list
// is offered once.
func TestLookup_AsksOnUntilASourceListsTheTitle(t *testing.T) {
	asked := 0
	format := Ebook
	format.Sources = []string{settings.BookSourceOpenLibrary, settings.BookSourceGoogleBooks}
	other := openlibrary.Doc{Key: "/works/OL1W", Title: "Another Book", AuthorNames: []string{"Ines Vale"}}
	service := Service{
		Format: format, OpenLibrary: searchOpenLibrary{fakeOpenLibrary: &fakeOpenLibrary{}, docs: []openlibrary.Doc{other}},
		GoogleBooks: searchGoogle{volumes: []googlebooks.Volume{googleVolume("Another Book", "Ines Vale"), googleVolume("The Lantern Keeper", "Mara Quell")}, asked: &asked},
	}
	lookup := func(query string) []string {
		found, err := catalogSource{service}.Lookup(t.Context(), media.AddLookup{Query: query, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, one := range found {
			ids = append(ids, one.ExternalID)
		}
		return ids
	}
	if got, want := lookup("lantern keep"), []string{"OL1W", "volThe Lantern Keeper"}; !slices.Equal(got, want) {
		t.Errorf("offered %v, want %v", got, want)
	}
	asked = 0
	if got := lookup("another"); len(got) != 1 || asked != 0 {
		t.Errorf("offered %v after %d questions to the second source, want the first's alone", got, asked)
	}
}
