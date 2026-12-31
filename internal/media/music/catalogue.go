package music

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/titlekey"
	"github.com/makearr/Solarr/internal/metadata/catalogue"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

// Releases MusicBrainz lacks are kept under their own external ids, "<source>:<id>": the album matcher reads such an id
// as any release group's, and nothing that asks MusicBrainz sees it.
const (
	ProviderCatalogueAlbum   = "catalogue:album"
	ProviderCatalogueRelease = "catalogue:release"
	deezerPrefix             = "deezer:"
)

// cataloguePrefixes are every other source's, one per source.
var cataloguePrefixes = []string{deezerPrefix, "discogs:"}

// IsCatalogueID says an id names a release of another catalogue than MusicBrainz.
func IsCatalogueID(id string) bool {
	return slices.ContainsFunc(cataloguePrefixes, func(prefix string) bool { return strings.HasPrefix(id, prefix) })
}

// albumExternalID is an album match's external id under the provider its id belongs to.
func albumExternalID(id string, confidence float64) model.ExternalID {
	provider := ProviderReleaseGroup
	if IsCatalogueID(id) {
		provider = ProviderCatalogueAlbum
	}
	return model.ExternalID{Provider: provider, ExternalID: id, Confidence: confidence}
}

func releaseProvider(id string) string {
	if IsCatalogueID(id) {
		return ProviderCatalogueRelease
	}
	return ProviderRelease
}

// CatalogueSource is a release catalogue beside MusicBrainz.
type CatalogueSource interface {
	SearchArtists(ctx context.Context, name string) ([]catalogue.ArtistHit, error)
	ArtistAlbums(ctx context.Context, artistID int64) ([]catalogue.Entry, error)
	Pressing(ctx context.Context, id int64) (catalogue.Pressing, error)
}

// Catalogue reads the releases one other catalogue holds of an artist.
type Catalogue struct {
	// Name is the source's, the prefix of its ids.
	Name   string
	Source CatalogueSource
	// On says the source is switched on, nil always; off, nothing is asked of it.
	On func() bool
}

func (c Catalogue) on() bool { return c.On == nil || c.On() }

var errCatalogueOff = errors.New("music: the catalogue is switched off")

// Catalogues are every other source, the preferred first.
type Catalogues []Catalogue

// On says any source may be asked.
func (c Catalogues) On() bool { return slices.ContainsFunc(c, Catalogue.on) }

// Gaps are the artist's releases MusicBrainz lacks, each release once however many sources list it. A source that
// fails leaves the others' answers, and its error comes with them.
func (c Catalogues) Gaps(ctx context.Context, artist string, known []musicbrainz.ReleaseGroup) ([]musicbrainz.ReleaseGroup, error) {
	var gaps []musicbrainz.ReleaseGroup
	var failed error
	// listed are the types already offered under each title key.
	listed := map[string][]string{}
	for _, one := range c {
		entries, err := one.Albums(ctx, artist, known)
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("%s: %w", one.Name, err))
			continue
		}
		var added []catalogue.Entry
		for _, entry := range Lacking(known, entries) {
			key := catalogueKey(entry.Title)
			if slices.ContainsFunc(listed[key], func(kind string) bool { return kind == "" || couldBeSame(isSingle(kind), entry.RecordType) }) {
				continue
			}
			added = append(added, entry)
			gaps = append(gaps, one.group(entry))
		}
		for _, entry := range added {
			key := catalogueKey(entry.Title)
			listed[key] = append(listed[key], entry.RecordType)
		}
	}
	return gaps, failed
}

// Album answers a catalogue id from the source whose prefix it carries.
func (c Catalogues) Album(ctx context.Context, id string) (musicbrainz.ReleaseGroup, musicbrainz.Release, error) {
	for _, one := range c {
		if strings.HasPrefix(id, one.Name+":") {
			return one.Album(ctx, id)
		}
	}
	return musicbrainz.ReleaseGroup{}, musicbrainz.Release{}, errors.Join(musicbrainz.ErrNotFound, errCatalogueOff)
}

// genericTitles are names many artists give a release, so sharing one says nothing about who the artist is.
var genericTitles = []string{"collection", "the collection", "hits", "anthology", "singles", "ep", "untitled", "christmas", "essential", "the essential"}

// couldBeSame says a MusicBrainz release group and another catalogue's release of one title may be one release: a single
// and an album are two, while an EP there may well be a single here.
func couldBeSame(knownSingle bool, catalogueType string) bool {
	// A list that names no type cannot say the two differ.
	if catalogueType == "" {
		return true
	}
	return knownSingle == isSingle(catalogueType) || (knownSingle && strings.EqualFold(catalogueType, "ep"))
}

const (
	// singleTracks and albumTracks keep a single and an album of one name apart.
	singleTracks, albumTracks = 3, 6
	// artistCandidates bounds the namesakes whose albums are read to find the artist.
	artistCandidates = 3
)

// releaseKey is a title without its pressing's qualifiers, for telling one release from another.
func releaseKey(title string) string { return titlekey.Fold(match.PressingCore(title), titlekey.Words) }

// editionOnly is a title's bracketed edition, or the cut of a single: the same release to another catalogue.
var editionOnly = regexp.MustCompile(`(?i)\s*[(\[](?:[^)\]]*\bedition|(?:single|radio|album|original|(?:7|12)\W*(?:inch)?)\s*(?:version|edit|mix))[)\]]\s*$`)

// catalogueKey is releaseKey without an edition's name either.
func catalogueKey(title string) string { return releaseKey(editionOnly.ReplaceAllString(title, "")) }

// knownKeys are the keys a MusicBrainz title goes by elsewhere: whole, and without the subtitle other catalogues drop.
func knownKeys(title string) []string {
	keys := []string{catalogueKey(title)}
	if main, _, found := strings.Cut(title, ": "); found && catalogueKey(main) != "" {
		keys = append(keys, catalogueKey(main))
	}
	return keys
}

func isSingle(primaryType string) bool { return strings.EqualFold(primaryType, "single") }

// Lacking are the entries MusicBrainz's discography holds nothing like. One sharing a title is left out whatever its
// year, since a wrong second copy costs more than a miss; only a single and an album of one name are two releases.
func Lacking(known []musicbrainz.ReleaseGroup, entries []catalogue.Entry) []catalogue.Entry {
	held := map[string][]bool{}
	for _, group := range known {
		for _, key := range knownKeys(group.Title) {
			held[key] = append(held[key], isSingle(group.PrimaryType))
		}
	}
	var lacking []catalogue.Entry
	taken := map[string]bool{}
	for _, entry := range entries {
		single := isSingle(entry.RecordType)
		key := catalogueKey(entry.Title)
		// A title that folds to nothing cannot be compared.
		unsure := key == "" || slices.ContainsFunc(held[key], func(heldSingle bool) bool { return couldBeSame(heldSingle, entry.RecordType) })
		pressing := key + "|" + strconv.FormatBool(single)
		if unsure || taken[pressing] {
			continue
		}
		taken[pressing] = true
		lacking = append(lacking, entry)
	}
	return lacking
}

// Albums are the artist's releases in the other catalogue. The artist is the namesake whose albums share the most titles
// of their own with what MusicBrainz lists: two of them, or one of the same year where it lists fewer than three.
// Without that proof, or with two namesakes proven alike, there is none.
func (c Catalogue) Albums(ctx context.Context, artist string, known []musicbrainz.ReleaseGroup) ([]catalogue.Entry, error) {
	if !c.on() {
		return nil, nil
	}
	hits, err := c.Source.SearchArtists(ctx, artist)
	if err != nil {
		return nil, err
	}
	years := map[string][]int{}
	for _, group := range known {
		if key := releaseKey(group.Title); key != "" && key != releaseKey(artist) && !genericTitle(group.Title) {
			years[key] = append(years[key], yearOf(group.FirstReleaseDate))
		}
	}
	needed := 2
	if len(years) < 3 {
		needed = 1
	}
	var best []catalogue.Entry
	bestShared, tied, asked := 0, false, 0
	for _, hit := range hits {
		if releaseKey(hit.Name) != releaseKey(artist) || asked == artistCandidates {
			continue
		}
		asked++
		entries, err := c.Source.ArtistAlbums(ctx, hit.ID)
		if err != nil {
			return nil, err
		}
		shared := sharedTitles(years, entries)
		switch {
		case shared > bestShared:
			best, bestShared, tied = entries, shared, false
		case shared == bestShared:
			tied = true
		}
	}
	if bestShared < needed || tied {
		return nil, nil
	}
	return best, nil
}

func genericTitle(title string) bool {
	return len(match.TitleSecondaryTypes(title)) > 0 || slices.Contains(genericTitles, releaseKey(title))
}

// sharedTitles counts the known titles among the entries; a single shared one counts only from the same year or the next.
func sharedTitles(years map[string][]int, entries []catalogue.Entry) int {
	shared, near := map[string]bool{}, false
	for _, entry := range entries {
		key := releaseKey(entry.Title)
		known, found := years[key]
		if !found {
			continue
		}
		shared[key] = true
		year := yearOf(entry.ReleaseDate)
		near = near || slices.ContainsFunc(known, func(other int) bool { return other != 0 && year != 0 && abs(year-other) <= 1 })
	}
	if len(shared) == 1 && !near {
		return 0
	}
	return len(shared)
}

// Album answers a catalogue id in the shapes album matching and refinement read.
func (c Catalogue) Album(ctx context.Context, id string) (musicbrainz.ReleaseGroup, musicbrainz.Release, error) {
	if !c.on() {
		return musicbrainz.ReleaseGroup{}, musicbrainz.Release{}, errors.Join(musicbrainz.ErrNotFound, errCatalogueOff)
	}
	number, err := strconv.ParseInt(strings.TrimPrefix(id, c.Name+":"), 10, 64)
	if err != nil {
		return musicbrainz.ReleaseGroup{}, musicbrainz.Release{}, errors.Join(musicbrainz.ErrNotFound, err)
	}
	pressing, err := c.Source.Pressing(ctx, number)
	if errors.Is(err, catalogue.ErrNotFound) {
		return musicbrainz.ReleaseGroup{}, musicbrainz.Release{}, errors.Join(musicbrainz.ErrNotFound, err)
	}
	if err != nil {
		return musicbrainz.ReleaseGroup{}, musicbrainz.Release{}, err
	}
	group := c.group(pressing.Entry)
	group.ArtistCredit = []musicbrainz.ArtistCredit{{Name: pressing.Artist, ArtistName: pressing.Artist}}
	release := musicbrainz.Release{MBID: id, Title: pressing.Title, Status: "official", Date: pressing.ReleaseDate, Barcode: pressing.UPC}
	for _, track := range pressing.Tracks {
		disc := max(track.Disc, 1)
		if len(release.Media) == 0 || release.Media[len(release.Media)-1].Position != disc {
			release.Media = append(release.Media, musicbrainz.Medium{Position: disc})
		}
		medium := &release.Media[len(release.Media)-1]
		one := musicbrainz.Track{
			Position: track.Position, Number: strconv.Itoa(track.Position), Title: track.Title,
			DurationMs: (time.Duration(track.Seconds) * time.Second).Milliseconds(),
		}
		if code := isrcCode(track.ISRC); code != "" {
			one.ISRCs = []string{code}
		}
		medium.Tracks = append(medium.Tracks, one)
	}
	return group, release, nil
}

// group is an entry as a release group, for the follow's release-type filter and the dedupe.
func (c Catalogue) group(entry catalogue.Entry) musicbrainz.ReleaseGroup {
	group := musicbrainz.ReleaseGroup{MBID: c.Name + ":" + strconv.FormatInt(entry.ID, 10), Title: entry.Title, FirstReleaseDate: entry.ReleaseDate}
	switch strings.ToLower(entry.RecordType) {
	case "single":
		group.PrimaryType = "Single"
	case "ep":
		group.PrimaryType = "EP"
	case "compile":
		group.PrimaryType, group.SecondaryTypes = "Album", []string{"Compilation"}
	default:
		group.PrimaryType = "Album"
	}
	for _, kind := range match.TitleSecondaryTypes(entry.Title) {
		if !slices.Contains(group.SecondaryTypes, kind) {
			group.SecondaryTypes = append(group.SecondaryTypes, kind)
		}
	}
	return group
}

// sameRelease is proof that a MusicBrainz release is the held one: the barcode, else its year within one and as many
// tracks, a single never an album.
func sameRelease(held heldRelease, release musicbrainz.Release) bool {
	if held.barcode != "" && release.Barcode != "" {
		// An EAN is the UPC with a zero in front.
		if strings.TrimLeft(barcodeDigits(held.barcode), "0") == strings.TrimLeft(barcodeDigits(release.Barcode), "0") {
			return true
		}
	}
	tracks := trackCount(release)
	if held.tracks == 0 || tracks != held.tracks || (tracks <= singleTracks) != (held.tracks <= singleTracks) ||
		(tracks >= albumTracks) != (held.tracks >= albumTracks) {
		return false
	}
	year := yearOf(release.Date)
	return year != 0 && held.year != 0 && abs(year-held.year) <= 1
}

type heldRelease struct {
	barcode      string
	year, tracks int
}
