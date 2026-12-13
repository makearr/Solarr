package adapters

import (
	"net/url"
	"sort"

	"github.com/makearr/Solarr/internal/api/apiserver/gen"
)

// personPages is where each person id kind has its page; a provider missing here has no public page to link to.
var personPages = map[string]struct{ label, page string }{
	"tmdb":               {"TMDB", "https://www.themoviedb.org/person/"},
	"imdb":               {"IMDb", "https://www.imdb.com/name/"},
	"tvdb":               {"TheTVDB", "https://thetvdb.com/people/"},
	"musicbrainz:artist": {"MusicBrainz", "https://musicbrainz.org/artist/"},
	"wikidata":           {"Wikidata", "https://www.wikidata.org/wiki/"},
	"openlibrary:author": {"Open Library", "https://openlibrary.org/authors/"},
	"hardcover:author":   {"Hardcover", "https://hardcover.app/authors/"},
	"goodreads:author":   {"Goodreads", "https://www.goodreads.com/author/show/"},
	"audible:author":     {"Audible", "https://www.audible.com/author/"},
	"isfdb:author":       {"ISFDB", "https://www.isfdb.org/cgi-bin/ea.cgi?"},
	"viaf":               {"VIAF", "https://viaf.org/viaf/"},
	"discogs":            {"Discogs", "https://www.discogs.com/artist/"},
	"stashdb:performer":  {"StashDB", "https://stashdb.org/performers/"},
}

// idLinks turns the person's provider ids into page links, in provider order.
func idLinks(ids map[string]string) []gen.PersonWebLink {
	providers := make([]string, 0, len(ids))
	for provider := range ids {
		if _, known := personPages[provider]; known && ids[provider] != "" {
			providers = append(providers, provider)
		}
	}
	sort.Strings(providers)
	links := make([]gen.PersonWebLink, len(providers))
	for i, provider := range providers {
		page := personPages[provider]
		links[i] = gen.PersonWebLink{Label: page.label, Url: page.page + url.PathEscape(ids[provider])}
	}
	return links
}
