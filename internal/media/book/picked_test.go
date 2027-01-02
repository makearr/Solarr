package book

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/hardcover"
	"github.com/makearr/Solarr/internal/platform/clock"
)

// onlyHardcover is a Hardcover that knows one book, or refuses every question.
type onlyHardcover struct {
	refuses bool
	asked   *[]string
}

func (onlyHardcover) Configured() bool { return true }

func (h onlyHardcover) answer(question string) (hardcover.Book, error) {
	*h.asked = append(*h.asked, question)
	if h.refuses {
		return hardcover.Book{}, errors.New("rate limit")
	}
	return hardcover.Book{ID: "42", Title: "The Lantern Keeper", Authors: []string{"Mara Quell"}, ISBNs: []string{"9780000000019"}, ReleaseYear: 1987}, nil
}

func (h onlyHardcover) Search(_ context.Context, title, author string, _ int) ([]hardcover.Book, error) {
	book, err := h.answer("search:" + title + "|" + author)
	return []hardcover.Book{book}, err
}

func (h onlyHardcover) ByID(_ context.Context, id string) (hardcover.Book, error) {
	return h.answer("id:" + id)
}

func (h onlyHardcover) ByISBN(_ context.Context, isbn string) (hardcover.Book, error) {
	return h.answer("isbn:" + isbn)
}

func pickingResolver(t *testing.T, source onlyHardcover) (Resolver, library.SeriesReader, clock.Clock) {
	t.Helper()
	opened := openFollowLibrary(t)
	cl := clock.NewFakeAtEpoch()
	reader := library.NewSeriesReader(opened)
	service := Service{Format: Ebook, Hardcover: source, Series: library.NewSeries(opened), Reader: reader,
		Desired: library.NewDesired(opened), Franchises: library.NewFranchises(opened), Exclusions: library.NewExclusions(opened), Clock: cl,
		Logger: slog.New(slog.DiscardHandler), PriorityFor: func(int64) []string { return []string{"hardcover"} }}
	return Resolver{Service: service, Named: NewNamedBooks(), Categories: newsCategories{}, DefaultProfileID: 1}, reader, cl
}

func TestByIDs_ABookOnlyHardcoverKnowsIsAddedFromItsISBNAlone(t *testing.T) {
	var asked []string
	resolver, reader, _ := pickingResolver(t, onlyHardcover{asked: &asked})

	id, err := resolver.ByIDs(t.Context(), 7, IDs{ISBN: "9780000000019"}, model.Seen{})
	if err != nil || id == 0 {
		t.Fatalf("work = %d, %v", id, err)
	}
	if basics, err := reader.Basics(t.Context(), id); err != nil || basics.Title != "The Lantern Keeper" {
		t.Errorf("stored %+v, %v", basics, err)
	}
	if len(asked) == 0 || asked[0] != "isbn:9780000000019" {
		t.Errorf("asked %v, want the ISBN", asked)
	}
}

func TestByIDs_APickedSuggestionIsStoredAsShownWhileNoSourceAnswersAndReadAgainWithinADay(t *testing.T) {
	var asked []string
	resolver, reader, cl := pickingResolver(t, onlyHardcover{refuses: true, asked: &asked})

	id, err := resolver.ByIDs(t.Context(), 7, IDs{ISBN: "9780000000019"}, model.Seen{Title: "The Lantern Keeper by Mara Quell", Date: "1987"})
	if err != nil || id == 0 {
		t.Fatalf("work = %d, %v", id, err)
	}
	basics, err := reader.Basics(t.Context(), id)
	authors, _ := reader.CreditedNames(t.Context(), id, RoleAuthor)
	if err != nil || basics.Title != "The Lantern Keeper" || !reflect.DeepEqual(authors, []string{"Mara Quell"}) {
		t.Errorf("stored %+v by %v, %v", basics, authors, err)
	}
	due, err := reader.DueForRefreshOf(t.Context(), Ebook.MediaType, string(StatusPublished), cl.Now().Add(25*time.Hour), settledRefresh, settledRefresh, refreshPerRun)
	if err != nil || len(due) != 1 || due[0].WorkID != id {
		t.Errorf("due after a day: %+v, %v", due, err)
	}
}

func TestByIDs_AnIDNothingWasShownForIsRefusedWhileNoSourceAnswers(t *testing.T) {
	var asked []string
	resolver, _, _ := pickingResolver(t, onlyHardcover{refuses: true, asked: &asked})
	if id, err := resolver.ByIDs(t.Context(), 7, IDs{ISBN: "9780000000019"}, model.Seen{}); id != 0 || !errors.Is(err, media.ErrSourceUnavailable) {
		t.Errorf("work = %d, %v; want ErrSourceUnavailable", id, err)
	}
}

func TestSeenAs_ReadsBackWhatShownAsWrote(t *testing.T) {
	for _, want := range []Hint{{Title: "Night by Night", Author: "Mara Quell"}, {Title: "Devour", Author: "Ivo Lenk"}, {Title: "Untold"}} {
		for _, reading := range []string{"", readingExchanged} {
			if got := seenAs(shownAs(want.Title, want.Author, reading)); got != want {
				t.Errorf("seenAs = %+v, want %+v", got, want)
			}
		}
	}
}
