package music

import (
	"context"
	"slices"

	"github.com/makearr/Solarr/internal/media/works"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

// listSource is what the alias lists call MusicBrainz ids by.
const listSource = "musicbrainz"

// ReleaseSearch is one release-group search by artist and title.
type ReleaseSearch func(ctx context.Context, artist, title string) ([]musicbrainz.ReleaseGroupMatch, error)

// SearchListed is a search widened by the alias lists: what they say the artist and the title stand for is searched too,
// and a hit they mean also goes by the name that was asked.
func SearchListed(ctx context.Context, lists works.ListedLookup, artist, title string, search ReleaseSearch) ([]musicbrainz.ReleaseGroupMatch, error) {
	found, err := search(ctx, artist, title)
	if err != nil {
		return found, err
	}
	// The library being identified, so a list limited to it counts; 0 reads the lists for every library.
	library := musicbrainz.LibraryOf(ctx)
	artists := works.ListsSay(ctx, lists, string(MediaType), library, works.ListedPerson, artist)
	titles := works.ListsSay(ctx, lists, string(MediaType), library, works.ListedWork, title)
	found = slices.Clone(found)
	// A listed name's own search failing leaves the asked one's answer standing.
	add := func(artist, title string) {
		more, err := search(ctx, artist, title)
		if err != nil {
			return
		}
		for _, hit := range more {
			if !slices.ContainsFunc(found, func(have musicbrainz.ReleaseGroupMatch) bool { return have.MBID == hit.MBID }) {
				found = append(found, hit)
			}
		}
	}
	for _, name := range artists.Names() {
		add(name, title)
	}
	for _, name := range titles.Names() {
		add(artist, name)
	}
	titles.Mark(len(found), func(i int) works.Candidate {
		return works.Candidate{IDs: map[string]string{listSource: found[i].MBID}, Titles: []string{found[i].Title}}
	}, func(i int, said string) {
		found[i].Aliases = append(slices.Clone(found[i].Aliases), said)
	})
	artists.Mark(len(found), func(i int) works.Candidate {
		return works.Candidate{Titles: []string{found[i].ArtistCredit, found[i].ArtistNames}}
	}, func(i int, said string) {
		found[i].ArtistCredit, found[i].ArtistNames = said, said
	})
	return found, nil
}
