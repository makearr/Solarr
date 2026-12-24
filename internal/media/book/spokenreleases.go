package book

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/spokenword"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

const sourceMusicBrainz = "musicbrainz"

// uuidPattern is a MusicBrainz id.
var uuidPattern = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// SpokenReleaseSource is MusicBrainz as an audiobook library asks it: numbered audio drama episodes, which no audiobook
// catalogue lists, are release groups there.
type SpokenReleaseSource interface {
	Search(ctx context.Context, priority musicbrainz.Priority, artist, title string, limit int) ([]musicbrainz.ReleaseGroupMatch, error)
	SearchByQuery(ctx context.Context, priority musicbrainz.Priority, query string, limit int) ([]musicbrainz.ReleaseGroupMatch, error)
	Album(ctx context.Context, priority musicbrainz.Priority, releaseGroupMBID, releaseMBID string) (musicbrainz.ReleaseGroup, musicbrainz.Release, error)
}

// spokenGenres are the genres an audio drama is filed under, so a library's Audio drama and Children's rules fit it.
func spokenGenres(verdict spokenword.Verdict) []string {
	genres := []string{"Drama", "Radio Play"}
	if verdict.ForChildren {
		genres = append(genres, "Children's")
	}
	return genres
}

// FromMusicBrainz turns a release group the spoken-word verdict calls spoken into an audiobook: its artist is the author and
// the series, its title the book's, a numbered episode its place in that series.
func FromMusicBrainz(group musicbrainz.ReleaseGroup, artist string, verdict spokenword.Verdict) Book {
	book := Book{
		IDs: IDs{MusicBrainz: group.MBID}, Title: group.Title, Year: yearOf(group.FirstReleaseDate), Published: group.FirstReleaseDate,
		Genres: spokenGenres(verdict), Sources: []string{sourceMusicBrainz},
		Images: []Image{{Kind: "poster", URL: musicbrainz.ReleaseGroupCoverURL(group.MBID), Source: sourceMusicBrainz}},
	}
	if artist == "" {
		names := make([]string, 0, len(group.ArtistCredit))
		for _, credit := range group.ArtistCredit {
			names = append(names, credit.Name)
		}
		artist = strings.Join(names, " & ")
	}
	if artist != "" {
		book.Credits = []Credit{{Name: artist, Role: RoleAuthor}}
	}
	if number, ok := spokenword.NumberedEpisode(group.Title); ok && artist != "" {
		book.Series = &Series{Key: artist, Name: artist, Position: number}
	}
	return book
}

func spokenSignals(group musicbrainz.ReleaseGroup) spokenword.Signals {
	genres := make([]string, 0, len(group.Genres)+len(group.Tags))
	for _, genre := range append(slices.Clone(group.Genres), group.Tags...) {
		genres = append(genres, genre.Name)
	}
	return spokenword.Signals{SecondaryTypes: group.SecondaryTypes, Genres: genres, Title: group.Title}
}

// numberedQuery says a search names an episode ("Folge 5"): audio drama episodes are found at MusicBrainz first.
func numberedQuery(title string) bool {
	_, numbered := spokenword.NumberedEpisode(title)
	return numbered
}

// searchOrderFor is the library's search order for a query: a numbered episode is asked of MusicBrainz first, whichever
// library asks, since the catalogues do not list those.
func (s Service) searchOrderFor(categoryID int64, title string) []string {
	order := s.searchOrder(categoryID)
	if !numberedQuery(title) {
		return order
	}
	if !slices.Contains(order, settings.SourceMusicBrainz) {
		if s.MusicBrainz == nil || s.MusicBrainzOn == nil || !s.MusicBrainzOn() || !s.Format.ByFolder {
			return order
		}
		return append([]string{settings.SourceMusicBrainz}, order...)
	}
	rest := slices.DeleteFunc(slices.Clone(order), func(name string) bool { return name == settings.SourceMusicBrainz })
	return append([]string{settings.SourceMusicBrainz}, rest...)
}

// spokenReleases lists the spoken release groups that match a title (and author), as books; a release group the verdict
// calls music is not one.
func (s Service) spokenReleases(ctx context.Context, priority musicbrainz.Priority, title, author string, limit int) ([]Book, error) {
	if s.MusicBrainz == nil || !s.Format.ByFolder {
		return nil, nil
	}
	var matches []musicbrainz.ReleaseGroupMatch
	var err error
	if author != "" {
		matches, err = s.MusicBrainz.Search(ctx, priority, author, title, limit)
	} else {
		matches, err = s.MusicBrainz.SearchByQuery(ctx, priority, title, limit)
	}
	if err != nil {
		return nil, err
	}
	var books []Book
	for _, match := range matches {
		if verdict := spokenword.Classify(spokenSignals(match.ReleaseGroup)); verdict.Spoken {
			books = append(books, FromMusicBrainz(match.ReleaseGroup, match.ArtistCredit, verdict))
		}
	}
	return books, nil
}

// searchMusicBrainz is spokenReleases as search candidates.
func (s Service) searchMusicBrainz(ctx context.Context, title, author string, limit int) ([]Candidate, error) {
	books, err := s.spokenReleases(ctx, musicbrainz.PriorityInteractive, title, author, limit)
	var candidates []Candidate
	for _, found := range books {
		candidates = append(candidates, Candidate{IDs: found.IDs, Title: found.Title, Author: first(found.Authors()), Year: found.Year,
			Cover: found.Images[0].URL, Traits: media.Traits{Genres: found.Genres}})
	}
	return candidates, err
}

// askMusicBrainz reads the stored release group, else finds the best spoken one by the hint's title and author.
func (s Service) askMusicBrainz(ctx context.Context, ids IDs, hint Hint, report func(string, error, error) bool) (Book, bool) {
	if s.MusicBrainz == nil || !s.Format.ByFolder {
		return Book{}, false
	}
	if ids.MusicBrainz != "" {
		group, _, err := s.MusicBrainz.Album(ctx, musicbrainz.PriorityEnrich, ids.MusicBrainz, "")
		report(ids.MusicBrainz, err, musicbrainz.ErrNotFound)
		if err != nil {
			return Book{}, false
		}
		return FromMusicBrainz(group, "", spokenword.Classify(spokenSignals(group))), true
	}
	if hint.Title == "" {
		return Book{}, false
	}
	hits, err := s.spokenReleases(ctx, musicbrainz.PriorityEnrich, hint.Title, hint.Author, 10)
	if !report(hint.Title, err, nil) {
		return Book{}, false
	}
	hit, found := bestTitleHit(hits, hint.Title, func(hit Book) []string { return []string{hit.Title} },
		func(hit Book) bool { return sameAuthor(hit.Authors(), hint.Author) })
	return hit, found
}
