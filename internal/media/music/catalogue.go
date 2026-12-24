package music

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/identify/match"
	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/identify/titlekey"
	"github.com/makearr/Solarr/internal/metadata/deezer"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
)

// Releases MusicBrainz lacks are kept under their own external ids, "deezer:<id>": the album matcher reads such an id
// as any release group's, and nothing that asks MusicBrainz sees it.
const (
	ProviderCatalogueAlbum   = "catalogue:album"
	ProviderCatalogueRelease = "catalogue:release"
	deezerPrefix             = "deezer:"
)

// IsCatalogueID says an id names a release of another catalogue than MusicBrainz.
func IsCatalogueID(id string) bool { return strings.HasPrefix(id, deezerPrefix) }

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

// CatalogueSource is the other catalogue: Deezer.
type CatalogueSource interface {
	SearchArtists(ctx context.Context, name string) ([]deezer.ArtistHit, error)
	ArtistAlbums(ctx context.Context, artistID int64) ([]deezer.Entry, error)
	Pressing(ctx context.Context, id int64) (deezer.Pressing, error)
}

// Catalogue reads the releases another catalogue holds of an artist.
type Catalogue struct{ Source CatalogueSource }

const (
	// singleTracks and albumTracks keep a single and an album of one name apart.
	singleTracks, albumTracks = 3, 6
	// artistCandidates bounds the namesakes whose albums are read to find the artist.
	artistCandidates = 3
)

// releaseKey is a title without its pressing's qualifiers, for telling one release from another.
func releaseKey(title string) string { return titlekey.Fold(match.PressingCore(title), titlekey.Words) }

func isSingle(primaryType string) bool { return strings.EqualFold(primaryType, "single") }

// Lacking are the entries MusicBrainz's discography holds nothing like. One sharing a title is left out whatever its
// year, since a wrong second copy costs more than a miss; only a single and an album of one name are two releases.
func Lacking(known []musicbrainz.ReleaseGroup, entries []deezer.Entry) []deezer.Entry {
	held := map[string][]bool{}
	for _, group := range known {
		key := releaseKey(group.Title)
		held[key] = append(held[key], isSingle(group.PrimaryType))
	}
	var lacking []deezer.Entry
	taken := map[string]bool{}
	for _, entry := range entries {
		single := isSingle(entry.RecordType)
		key := releaseKey(entry.Title)
		// A title that folds to nothing cannot be compared.
		extended := strings.EqualFold(entry.RecordType, "ep")
		unsure := key == "" || slices.ContainsFunc(held[key], func(heldSingle bool) bool {
			// An EP and a single of one name may well be one release.
			return heldSingle == single || (heldSingle && extended)
		})
		pressing := key + "|" + strconv.FormatBool(single)
		if unsure || taken[pressing] {
			continue
		}
		taken[pressing] = true
		lacking = append(lacking, entry)
	}
	return lacking
}

// Albums are the artist's releases in the other catalogue. The artist is the namesake whose albums share titles with
// what MusicBrainz lists, two of them or one where it lists fewer than three; without that proof there is none.
func (c Catalogue) Albums(ctx context.Context, artist string, known []musicbrainz.ReleaseGroup) ([]deezer.Entry, error) {
	hits, err := c.Source.SearchArtists(ctx, artist)
	if err != nil {
		return nil, err
	}
	titles := map[string]bool{}
	for _, group := range known {
		if key := releaseKey(group.Title); key != "" {
			titles[key] = true
		}
	}
	needed := 2
	if len(titles) < 3 {
		needed = 1
	}
	asked := 0
	for _, hit := range hits {
		if releaseKey(hit.Name) != releaseKey(artist) || asked == artistCandidates {
			continue
		}
		asked++
		entries, err := c.Source.ArtistAlbums(ctx, hit.ID)
		if err != nil {
			return nil, err
		}
		shared := map[string]bool{}
		for _, entry := range entries {
			if key := releaseKey(entry.Title); titles[key] {
				shared[key] = true
			}
		}
		if len(shared) >= needed {
			return entries, nil
		}
	}
	return nil, nil
}

// Album answers a catalogue id in the shapes album matching and refinement read.
func (c Catalogue) Album(ctx context.Context, id string) (musicbrainz.ReleaseGroup, musicbrainz.Release, error) {
	number, err := strconv.ParseInt(strings.TrimPrefix(id, deezerPrefix), 10, 64)
	if err != nil {
		return musicbrainz.ReleaseGroup{}, musicbrainz.Release{}, errors.Join(musicbrainz.ErrNotFound, err)
	}
	pressing, err := c.Source.Pressing(ctx, number)
	if errors.Is(err, deezer.ErrNotFound) {
		return musicbrainz.ReleaseGroup{}, musicbrainz.Release{}, errors.Join(musicbrainz.ErrNotFound, err)
	}
	if err != nil {
		return musicbrainz.ReleaseGroup{}, musicbrainz.Release{}, err
	}
	group := catalogueGroup(pressing.Entry)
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

// catalogueGroup is an entry as a release group, for the follow's release-type filter and the dedupe.
func catalogueGroup(entry deezer.Entry) musicbrainz.ReleaseGroup {
	group := musicbrainz.ReleaseGroup{MBID: deezerPrefix + strconv.FormatInt(entry.ID, 10), Title: entry.Title, FirstReleaseDate: entry.ReleaseDate}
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
