package movie_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/media/movie"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
)

type fakeFilmSource struct {
	person tmdb.Person
	people []tmdb.PersonHit
}

func (fakeFilmSource) Configured() bool { return true }
func (f fakeFilmSource) Person(context.Context, int64) (tmdb.Person, error) {
	return f.person, nil
}
func (f fakeFilmSource) SearchPeople(context.Context, string) ([]tmdb.PersonHit, error) {
	return f.people, nil
}
func (fakeFilmSource) Discover(context.Context, string, tmdb.DiscoverQuery, int) (tmdb.ListPage, error) {
	return tmdb.ListPage{}, nil
}

func film(id int64, title, date, job, character string) tmdb.Credit {
	return tmdb.Credit{ID: id, MediaType: "movie", Title: title, ReleaseDate: date, Job: job, Character: character}
}

func offered(candidates []media.FollowCandidate) []string {
	var out []string
	for _, candidate := range candidates {
		held := ""
		if candidate.Held {
			held = " held"
		}
		out = append(out, candidate.ExternalID+" "+candidate.Role+held)
	}
	return out
}

func TestFollowingAPersonListsTheirWholeFilmography(t *testing.T) {
	var person tmdb.Person
	recent := addNow.AddDate(0, 0, -10).Format("2006-01-02")
	person.CombinedCredits.Cast = []tmdb.Credit{
		film(1, "Old Harbour", "1989-04-01", "", "Skipper"),
		film(603, "New Harbour", recent, "", "Skipper"),
		film(3, "Old Footage", "1995-01-01", "", "Self (archive footage)"),
		film(4, "Announced", "", "", "Skipper"),
		{ID: 5, MediaType: "tv", Name: "A Series", FirstAirDate: recent},
	}
	person.CombinedCredits.Crew = []tmdb.Credit{film(6, "Behind It", "2001-02-03", "Director", ""), film(7, "Catering", "2002-02-03", "Catering", "")}
	service, opened := newService(t, fakeTMDB{configured: true, movie: tmdb.Movie{ID: 603, Title: "New Harbour", ReleaseDate: recent}}, nil)
	people := library.NewPeople(opened)
	// Known by name only: the one TMDB person of that name is the one followed.
	subject, err := people.ResolvePerson(t.Context(), addNow, library.PersonLink{Provider: "local", ExternalID: "ines", Person: library.PersonIdentity{Name: "Ines Invented"}})
	if err != nil {
		t.Fatal(err)
	}
	following := movie.Following{
		People: people, Subscriptions: library.NewSubscriptions(opened), Service: service, DefaultProfileID: 1,
		Source:     fakeFilmSource{person: person, people: []tmdb.PersonHit{{ID: 11, Name: "Ines Invented"}}},
		Categories: categories{}, Clock: service.Clock,
	}
	whole := media.Follow{SubjectType: "person", SubjectID: subject, CategoryID: 5, BackCatalogue: true, CreatedAt: addNow.Unix()}
	list := func(follow media.Follow) []string {
		t.Helper()
		candidates, err := following.FollowCandidates(t.Context(), follow)
		if err != nil {
			t.Fatal(err)
		}
		return offered(candidates)
	}
	if got, want := list(whole), []string{"603 actor", "6 director", "1 actor"}; !reflect.DeepEqual(got, want) {
		t.Errorf("whole filmography = %v, want %v", got, want)
	}
	if id, _, _ := people.ExternalIDFor(t.Context(), subject, "tmdb"); id != "11" {
		t.Errorf("person's TMDB id = %q, want 11", id)
	}
	newOnly := whole
	newOnly.BackCatalogue, newOnly.CreatedAt = false, addNow.Add(-24*time.Hour).Unix()
	if got, want := list(newOnly), []string{"603 actor"}; !reflect.DeepEqual(got, want) {
		t.Errorf("new films only = %v, want %v", got, want)
	}
	directing := whole
	directing.Roles = []string{movie.RoleDirector}
	if got, want := list(directing), []string{"6 director"}; !reflect.DeepEqual(got, want) {
		t.Errorf("as director = %v, want %v", got, want)
	}
	candidates, err := following.FollowCandidates(t.Context(), newOnly)
	if err != nil {
		t.Fatal(err)
	}
	if err := following.AddFollowed(t.Context(), newOnly, candidates[0]); err != nil {
		t.Fatal(err)
	}
	if got, want := list(newOnly), []string{"603 actor held"}; !reflect.DeepEqual(got, want) {
		t.Errorf("after adding = %v, want %v", got, want)
	}
}
