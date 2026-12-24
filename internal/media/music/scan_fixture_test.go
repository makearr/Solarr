package music_test

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/media/music"
	"github.com/makearr/Solarr/internal/metadata/acoustid"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/internal/platform/mediatool"
	"github.com/makearr/Solarr/internal/platform/paginate"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// The fixture library: invented artists and albums, a fake MusicBrainz and AcoustID answering for them offline, and
// folders laid out the ways real libraries are (clean rips, discs, compilations, singles, untagged and mixed folders).

// fixtureID is an invented MBID-shaped id: kind tells albums, releases and recordings apart.
func fixtureID(kind, n int) string { return fmt.Sprintf("%08x-0000-4000-8000-%012x", kind, n) }

const (
	kindGroup     = 0xa1b
	kindRelease   = 0xa1c
	kindRecording = 0xa1d
)

// fixtureSong is one recording of the catalogue.
type fixtureSong struct {
	n       int
	title   string
	artist  string
	seconds int
}

func (s fixtureSong) mbid() string { return fixtureID(kindRecording, s.n) }

// fixtureAlbum is one release group with its one release; discs hold its songs.
type fixtureAlbum struct {
	n         int
	title     string
	artist    string
	primary   string
	secondary []string
	date      string
	discs     [][]fixtureSong
}

func (a fixtureAlbum) group() string   { return fixtureID(kindGroup, a.n) }
func (a fixtureAlbum) release() string { return fixtureID(kindRelease, a.n) }

func (a fixtureAlbum) releaseGroup() musicbrainz.ReleaseGroup {
	return musicbrainz.ReleaseGroup{
		MBID: a.group(), Title: a.title, PrimaryType: a.primary, SecondaryTypes: a.secondary, FirstReleaseDate: a.date,
		ArtistCredit: []musicbrainz.ArtistCredit{{Name: a.artist, ArtistName: a.artist}},
	}
}

func (a fixtureAlbum) mbRelease() musicbrainz.Release {
	release := musicbrainz.Release{MBID: a.release(), Title: a.title, Status: "official", Date: a.date}
	for d, disc := range a.discs {
		medium := musicbrainz.Medium{Position: d + 1, Format: "CD"}
		for t, song := range disc {
			medium.Tracks = append(medium.Tracks, musicbrainz.Track{
				Position: t + 1, Number: fmt.Sprint(t + 1), Title: song.title, DurationMs: int64(song.seconds) * 1000,
				RecordingMBID: song.mbid(), ArtistCredit: []musicbrainz.ArtistCredit{{Name: song.artist, ArtistName: song.artist}},
			})
		}
		release.Media = append(release.Media, medium)
	}
	return release
}

func songs(start int, artist string, specs ...trackSpec) []fixtureSong {
	out := make([]fixtureSong, len(specs))
	for i, spec := range specs {
		out[i] = fixtureSong{n: start + i, title: spec.title, artist: artist, seconds: spec.seconds}
	}
	return out
}

var (
	orchardSongs = songs(100, "Velmora Quist", trackSpec{"Lantern Field", 214}, trackSpec{"Brittle Noon", 187},
		trackSpec{"Quarry Light", 243}, trackSpec{"Hollow Rain", 201}, trackSpec{"Seven Wires", 266}, trackSpec{"Glass Orchard", 305})
	weatherSongs = songs(120, "Velmora Quist", trackSpec{"Tin Weather", 198}, trackSpec{"Slow Kettle", 232},
		trackSpec{"Chalk Harbour", 211}, trackSpec{"Rust Choir", 254}, trackSpec{"Low Gate", 176})
	atlasDiscOne = songs(140, "Tannet Hollow", trackSpec{"North Shelf", 222}, trackSpec{"Saltwind", 248},
		trackSpec{"Driftmark", 193}, trackSpec{"Gull Station", 275})
	atlasDiscTwo = songs(150, "Tannet Hollow", trackSpec{"Southern Keel", 231}, trackSpec{"Tidewater Clock", 207},
		trackSpec{"Brine Map", 262}, trackSpec{"Atlas End", 318})
	ferrySongs = []fixtureSong{
		{n: 170, title: "Deck Lights", artist: "Ponsa Vire", seconds: 203}, {n: 171, title: "Night Crossing", artist: "Elbe Tarran", seconds: 241},
		{n: 172, title: "Foghorn Waltz", artist: "Quill Merrow", seconds: 189}, {n: 173, title: "Cabin Nine", artist: "Ponsa Vire", seconds: 226},
		{n: 174, title: "Harbour Return", artist: "Sable Ostrin", seconds: 258},
	}
	lanternSong = fixtureSong{n: 190, title: "Copper Lantern", artist: "Orrin Pale", seconds: 213}
	hymnSong    = fixtureSong{n: 191, title: "Lowland Hymn", artist: "Orrin Pale", seconds: 247}
	cometSong   = fixtureSong{n: 192, title: "Paper Comet", artist: "Orrin Pale", seconds: 199}
	staticSongs = songs(200, "Mirelle Dask", trackSpec{"Harbor Static", 224}, trackSpec{"Wireless Tide", 251},
		trackSpec{"Pier Noise", 196}, trackSpec{"Signal Moth", 238}, trackSpec{"Antenna Bloom", 271})
	circuitSongs = songs(260, "Ivo Strand", trackSpec{"Pale Circuit", 241}, trackSpec{"Solder Lake", 215},
		trackSpec{"Diode Garden", 198}, trackSpec{"Relay Snow", 263}, trackSpec{"Low Voltage Saint", 230})
	emberSongs = songs(220, "Corran Velde", trackSpec{"Ember Lines", 233}, trackSpec{"Cinder Psalm", 205},
		trackSpec{"Ash Lantern", 262}, trackSpec{"Kiln Hours", 219})
	enginesSongs = songs(240, "Brask Elm", trackSpec{"Idle Turbine", 228}, trackSpec{"Quiet Engines", 254},
		trackSpec{"Pistons Asleep", 201}, trackSpec{"Gearwork Moon", 243}, trackSpec{"Coolant Hymn", 287})
)

var (
	orchardAlbum = fixtureAlbum{n: 1, title: "Glass Orchard", artist: "Velmora Quist", primary: "Album", date: "2001-04-02", discs: [][]fixtureSong{orchardSongs}}
	weatherAlbum = fixtureAlbum{n: 2, title: "Tin Weather", artist: "Velmora Quist", primary: "Album", date: "2003-09-15", discs: [][]fixtureSong{weatherSongs}}
	atlasAlbum   = fixtureAlbum{n: 3, title: "Saltwind Atlas", artist: "Tannet Hollow", primary: "Album", date: "2004-05-10", discs: [][]fixtureSong{atlasDiscOne, atlasDiscTwo}}
	ferryAlbum   = fixtureAlbum{n: 4, title: "Night Ferry Sessions", artist: "Various Artists", primary: "Album", secondary: []string{"Compilation"}, date: "2009-11-20", discs: [][]fixtureSong{ferrySongs}}
	lanternAlbum = fixtureAlbum{n: 5, title: "Copper Lantern", artist: "Orrin Pale", primary: "Single", date: "2012-03-01", discs: [][]fixtureSong{{lanternSong}}}
	hymnAlbum    = fixtureAlbum{n: 6, title: "Lowland Hymn", artist: "Orrin Pale", primary: "Single", date: "2013-06-01", discs: [][]fixtureSong{{hymnSong}}}
	cometAlbum   = fixtureAlbum{n: 7, title: "Paper Comet", artist: "Orrin Pale", primary: "Single", date: "2014-02-01", discs: [][]fixtureSong{{cometSong}}}
	collected    = fixtureAlbum{n: 8, title: "Singles Collected", artist: "Orrin Pale", primary: "Album", secondary: []string{"Compilation"}, date: "2015-08-01", discs: [][]fixtureSong{{lanternSong, hymnSong, cometSong}}}
	staticAlbum  = fixtureAlbum{n: 9, title: "Harbor Static", artist: "Mirelle Dask", primary: "Album", date: "2007-10-05", discs: [][]fixtureSong{staticSongs}}
	emberAlbum   = fixtureAlbum{n: 10, title: "Ember Lines", artist: "Corran Velde", primary: "Album", date: "2010-01-18", discs: [][]fixtureSong{emberSongs}}
	emberReissue = fixtureAlbum{n: 11, title: "Ember Lines", artist: "Corran Velde", primary: "Album", date: "2020-01-18", discs: [][]fixtureSong{emberSongs}}
	circuitAlbum = fixtureAlbum{n: 13, title: "Pale Circuit", artist: "Ivo Strand", primary: "Album", date: "2016-03-03", discs: [][]fixtureSong{circuitSongs}}
	enginesAlbum = fixtureAlbum{n: 12, title: "Quiet Engines", artist: "Brask Elm", primary: "Album", date: "2011-07-07", discs: [][]fixtureSong{enginesSongs}}
)

var fixtureCatalogueAlbums = []fixtureAlbum{
	orchardAlbum, weatherAlbum, atlasAlbum, ferryAlbum, lanternAlbum, hymnAlbum, cometAlbum, collected, staticAlbum,
	emberAlbum, emberReissue, enginesAlbum, circuitAlbum,
}

// unheardFiles are files AcoustID knows nothing of.
func unheardFiles(files []fixtureFile) []fixtureFile {
	for i := range files {
		files[i].unheard = true
	}
	return files
}

// fixtureCatalogue is MusicBrainz for the fixture: searches match on folded names, as the real one's fuzzy search
// would find these exact titles.
type fixtureCatalogue struct{ albums []fixtureAlbum }

func fold(value string) string {
	var out strings.Builder
	for _, r := range strings.ToLower(value) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			out.WriteRune(r)
		}
	}
	return out.String()
}

func namesMatch(asked, held string) bool {
	return asked == "" || fold(asked) == fold(held) || fold(held) == "variousartists" && strings.EqualFold(asked, "various artists")
}

func (c fixtureCatalogue) Search(_ context.Context, _ musicbrainz.Priority, artist, title string, _ int) ([]musicbrainz.ReleaseGroupMatch, error) {
	var found []musicbrainz.ReleaseGroupMatch
	for _, album := range c.albums {
		if fold(title) != "" && strings.Contains(fold(album.title), fold(title)) && namesMatch(artist, album.artist) {
			found = append(found, musicbrainz.ReleaseGroupMatch{ReleaseGroup: album.releaseGroup(), ArtistCredit: album.artist, ArtistNames: album.artist})
		}
	}
	return found, nil
}

func (c fixtureCatalogue) SearchReleases(context.Context, musicbrainz.Priority, musicbrainz.ReleaseQuery, int) ([]musicbrainz.ReleaseGroupMatch, error) {
	return nil, nil
}

func (c fixtureCatalogue) recording(song fixtureSong) musicbrainz.RecordingMatch {
	match := musicbrainz.RecordingMatch{RecordingMBID: song.mbid(), Title: song.title, ArtistCredit: song.artist, DurationMs: int64(song.seconds) * 1000}
	for _, album := range c.albums {
		if album.holds(song) {
			match.ReleaseGroups = append(match.ReleaseGroups, album.releaseGroup())
		}
	}
	return match
}

func (a fixtureAlbum) holds(song fixtureSong) bool {
	for _, disc := range a.discs {
		if slices.ContainsFunc(disc, func(held fixtureSong) bool { return held.n == song.n }) {
			return true
		}
	}
	return false
}

func (c fixtureCatalogue) songs() []fixtureSong {
	var all []fixtureSong
	for _, album := range c.albums {
		for _, disc := range album.discs {
			for _, song := range disc {
				if !slices.ContainsFunc(all, func(held fixtureSong) bool { return held.n == song.n }) {
					all = append(all, song)
				}
			}
		}
	}
	return all
}

func (c fixtureCatalogue) SearchRecordings(_ context.Context, _ musicbrainz.Priority, artist, title string, _ int) ([]musicbrainz.RecordingMatch, error) {
	var found []musicbrainz.RecordingMatch
	for _, song := range c.songs() {
		if fold(song.title) == fold(title) && namesMatch(artist, song.artist) {
			found = append(found, c.recording(song))
		}
	}
	return found, nil
}

func (c fixtureCatalogue) Recording(_ context.Context, _ musicbrainz.Priority, mbid string) (musicbrainz.RecordingMatch, error) {
	for _, song := range c.songs() {
		if song.mbid() == mbid {
			return c.recording(song), nil
		}
	}
	return musicbrainz.RecordingMatch{}, musicbrainz.ErrNotFound
}

func (c fixtureCatalogue) Album(_ context.Context, _ musicbrainz.Priority, group, _ string) (musicbrainz.ReleaseGroup, musicbrainz.Release, error) {
	for _, album := range c.albums {
		if album.group() == group {
			return album.releaseGroup(), album.mbRelease(), nil
		}
	}
	return musicbrainz.ReleaseGroup{}, musicbrainz.Release{}, musicbrainz.ErrNotFound
}

func (c fixtureCatalogue) Releases(_ context.Context, _ musicbrainz.Priority, group string) ([]musicbrainz.Release, error) {
	for _, album := range c.albums {
		if album.group() == group {
			return []musicbrainz.Release{album.mbRelease()}, nil
		}
	}
	return nil, musicbrainz.ErrNotFound
}

func (c fixtureCatalogue) ReleaseGroupOf(_ context.Context, _ musicbrainz.Priority, release string) (string, error) {
	for _, album := range c.albums {
		if album.release() == release {
			return album.group(), nil
		}
	}
	return "", musicbrainz.ErrNotFound
}

// fixtureAudio is the files' audio: a fingerprint per file naming the recording it holds, and AcoustID answering it.
type fixtureAudio struct {
	catalogue fixtureCatalogue
	probes    map[string]mediatool.Probe
	heard     map[string]fixtureSong
}

func (a fixtureAudio) Available(context.Context) error { return nil }

func (a fixtureAudio) ReadTags(_ context.Context, paths []string) ([]mediatool.Probe, error) {
	probes := make([]mediatool.Probe, len(paths))
	for i, p := range paths {
		probes[i] = a.probes[p]
		probes[i].Path = p
	}
	return probes, nil
}

func (a fixtureAudio) WriteTags(context.Context, []mediatool.TagEdit) ([]mediatool.TagResult, error) {
	return nil, nil
}

func (fixtureAudio) AudioStreamMD5(context.Context, string) (string, error) {
	return "", mediatool.ErrToolMissing
}

func (a fixtureAudio) Fingerprint(_ context.Context, paths []string) ([]mediatool.Fingerprint, error) {
	prints := make([]mediatool.Fingerprint, len(paths))
	for i, p := range paths {
		prints[i] = mediatool.Fingerprint{Path: p, Duration: a.probes[p].Measured.Duration}
		if song, known := a.heard[p]; known {
			prints[i].Chromaprint = "print-" + song.mbid()
		}
	}
	return prints, nil
}

func (a fixtureAudio) Enabled() bool { return true }

func (a fixtureAudio) Lookup(_ context.Context, fingerprint string, _ time.Duration) ([]acoustid.Match, error) {
	for _, song := range a.catalogue.songs() {
		if fingerprint != "print-"+song.mbid() {
			continue
		}
		recording := acoustid.Recording{MBID: song.mbid(), Title: song.title, Artist: song.artist, Duration: time.Duration(song.seconds) * time.Second}
		for _, album := range a.catalogue.albums {
			if album.holds(song) {
				recording.ReleaseGroupMBIDs = append(recording.ReleaseGroupMBIDs, album.group())
			}
		}
		return []acoustid.Match{{Score: 0.95, Recordings: []acoustid.Recording{recording}, ReleaseGroupMBIDs: recording.ReleaseGroupMBIDs}}, nil
	}
	return nil, nil
}

// fixtureFile is one file of the fixture library: where it is, its tags, the song it holds (nil for none the
// catalogue knows) and the album it belongs on ("" when no album is right for it).
type fixtureFile struct {
	relPath string
	tags    mediatool.Tags
	song    *fixtureSong
	want    string
	// unheard is audio AcoustID holds no fingerprint of.
	unheard bool
}

// fixtureFolder is one case of the library: a top folder, its files below it.
type fixtureFolder struct {
	name  string
	files []fixtureFile
}

// textTags are the tags a hand-tagged rip carries: names and positions, no MusicBrainz ids.
func textTags(album fixtureAlbum, disc, track int, song fixtureSong) mediatool.Tags {
	tags := mediatool.Tags{
		"title": song.title, "artist": song.artist, "albumartist": album.artist, "album": album.title,
		"tracknumber": fmt.Sprintf("%d/%d", track, len(album.discs[disc-1])), "date": album.date[:4],
	}
	if len(album.discs) > 1 {
		tags["discnumber"] = fmt.Sprintf("%d/%d", disc, len(album.discs))
	}
	return tags
}

// pickedTags are the tags MusicBrainz Picard writes: the text tags and every id.
func pickedTags(album fixtureAlbum, disc, track int, song fixtureSong) mediatool.Tags {
	tags := textTags(album, disc, track, song)
	tags["musicbrainz_releasegroupid"] = album.group()
	tags["musicbrainz_albumid"] = album.release()
	tags["musicbrainz_trackid"] = song.mbid()
	return tags
}

// albumFiles lays out an album's tracks under folder, tagged by tagger (nil for none), one disc folder per disc when
// discFolders is set.
func albumFiles(folder string, album fixtureAlbum, ext string, discFolders bool, tagger func(fixtureAlbum, int, int, fixtureSong) mediatool.Tags) []fixtureFile {
	var files []fixtureFile
	for d, disc := range album.discs {
		directory := folder
		if discFolders {
			directory = path.Join(folder, fmt.Sprintf("CD%d", d+1))
		}
		for t, song := range disc {
			tags := mediatool.Tags{}
			if tagger != nil {
				tags = tagger(album, d+1, t+1, song)
			}
			files = append(files, fixtureFile{
				relPath: path.Join(directory, fmt.Sprintf("%02d - %s.%s", t+1, song.title, ext)),
				tags:    tags, song: &song, want: album.group(),
			})
		}
	}
	return files
}

func fixtureFolders() []fixtureFolder {
	partly := albumFiles("Brask Elm/Quiet Engines (2011)", enginesAlbum, "flac", false, pickedTags)
	partly[4].tags = mediatool.Tags{"title": enginesSongs[4].title}

	singles := slices.Concat(
		albumFiles("Orrin Pale/Singles", lanternAlbum, "mp3", false, textTags),
		albumFiles("Orrin Pale/Singles", hymnAlbum, "mp3", false, textTags),
		albumFiles("Orrin Pale/Singles", cometAlbum, "mp3", false, textTags),
	)
	// Each file of the compilation still carries its single's tags; the folder names the compilation.
	compiled := slices.Concat(
		albumFiles("Orrin Pale - Singles Collected (2015)", lanternAlbum, "mp3", false, textTags),
		albumFiles("Orrin Pale - Singles Collected (2015)", hymnAlbum, "mp3", false, textTags),
		albumFiles("Orrin Pale - Singles Collected (2015)", cometAlbum, "mp3", false, textTags),
	)
	for i := range compiled {
		compiled[i].relPath = path.Join(path.Dir(compiled[i].relPath), fmt.Sprintf("%02d - %s.mp3", i+1, compiled[i].song.title))
		compiled[i].want = collected.group()
	}

	unknown := []fixtureFile{}
	for i, title := range []string{"Boiler Room", "Stairwell", "Fuse Box"} {
		unknown = append(unknown, fixtureFile{
			relPath: fmt.Sprintf("Hobb Carrow/Basement Tapes/%02d %s.flac", i+1, title),
			tags:    mediatool.Tags{"title": title, "artist": "Hobb Carrow", "album": "Basement Tapes", "tracknumber": fmt.Sprint(i + 1)},
		})
	}

	mixed := slices.Concat(
		albumFiles("Unsorted", orchardAlbum, "flac", false, textTags)[:2],
		albumFiles("Unsorted", enginesAlbum, "flac", false, textTags)[:2],
		[]fixtureFile{{relPath: "Unsorted/track07.flac", tags: mediatool.Tags{}}},
	)
	mixed[2].relPath, mixed[3].relPath = "Unsorted/03 - Idle Turbine.flac", "Unsorted/04 - Quiet Engines.flac"

	bonus := albumFiles("Brask Elm/Quiet Engines (Bonus Edition)", enginesAlbum, "flac", false, textTags)
	bonus = append(bonus, fixtureFile{
		relPath: "Brask Elm/Quiet Engines (Bonus Edition)/06 - Hidden Gasket.flac",
		tags:    mediatool.Tags{"title": "Hidden Gasket", "artist": "Brask Elm", "albumartist": "Brask Elm", "album": "Quiet Engines", "tracknumber": "6/6"},
		want:    enginesAlbum.group(),
	})

	loose := albumFiles("Velmora Quist", orchardAlbum, "mp3", false, textTags)[2:4]
	for i := range loose {
		loose[i].relPath = "Velmora Quist/" + loose[i].song.title + ".mp3"
	}

	folders := []fixtureFolder{
		{name: "clean", files: albumFiles("Velmora Quist/Glass Orchard (2001)", orchardAlbum, "flac", false, pickedTags)},
		{name: "text tags", files: albumFiles("Velmora Quist/Tin Weather (2003)", weatherAlbum, "flac", false, textTags)},
		{name: "multi-disc", files: albumFiles("Tannet Hollow/Saltwind Atlas (2004)", atlasAlbum, "flac", true, textTags)},
		{name: "compilation", files: albumFiles("Various Artists/Night Ferry Sessions (2009)", ferryAlbum, "mp3", false, textTags)},
		{name: "singles", files: singles},
		{name: "compiled singles", files: compiled},
		{name: "untagged", files: albumFiles("Mirelle Dask - Harbor Static (2007)", staticAlbum, "flac", false, nil)},
		{name: "untagged reissue", files: albumFiles("Corran Velde - Ember Lines (2010)", emberAlbum, "flac", false, nil)},
		{name: "partly tagged", files: partly},
		{name: "mixed", files: mixed},
		{name: "unknown", files: unknown},
		{name: "untagged unheard", files: unheardFiles(albumFiles("Ivo Strand - Pale Circuit (2016)", circuitAlbum, "flac", false, nil))},
		{name: "untagged discs", files: unheardFiles(albumFiles("Tannet Hollow - Saltwind Atlas (2004)", atlasAlbum, "flac", true, nil))},
		{name: "partial album", files: albumFiles("Velmora Quist/Tin Weather (2003) incomplete", weatherAlbum, "flac", false, textTags)[:3]},
		{name: "bonus track", files: bonus},
		{name: "loose tracks", files: loose},
		{name: "named reissue", files: albumFiles("Corran Velde - Ember Lines (2020)", emberReissue, "flac", false, nil)},
	}
	// Each case sits on its own shelf, so an import of the shelf sees the case's folders by their names.
	for i := range folders {
		for j := range folders[i].files {
			folders[i].files[j].relPath = fmt.Sprintf("shelf-%02d/%s", i+1, folders[i].files[j].relPath)
		}
	}
	return folders
}

// fixtureLibrary writes the fixture under testRoot: every file's bytes, its probe and what its audio is.
func fixtureLibrary(t *testing.T, fsys *fsx.Mem, folders []fixtureFolder) fixtureAudio {
	t.Helper()
	audio := fixtureAudio{
		catalogue: fixtureCatalogue{albums: fixtureCatalogueAlbums},
		probes:    map[string]mediatool.Probe{}, heard: map[string]fixtureSong{},
	}
	for _, folder := range folders {
		for _, file := range folder.files {
			writeMusicFile(t, fsys, file.relPath, []byte("audio of "+file.relPath))
			absolute := path.Join(testRoot, file.relPath)
			probe := mediatool.Probe{Path: absolute, Tags: file.tags}
			probe.Measured.Duration = 150 * time.Second
			if file.song != nil {
				probe.Measured.Duration = time.Duration(file.song.seconds)*time.Second + 400*time.Millisecond
				if !file.unheard {
					audio.heard[absolute] = *file.song
				}
			}
			audio.probes[absolute] = probe
		}
	}
	return audio
}

// folderOutcome counts one fixture folder's files by what identification made of them.
type folderOutcome struct {
	Matched, Wrong, Review, Unverified, Unidentified int
}

func (o folderOutcome) String() string {
	return fmt.Sprintf("matched %d, wrong %d, review %d, unverified %d, unidentified %d", o.Matched, o.Wrong, o.Review, o.Unverified, o.Unidentified)
}

// scanFixture sweeps the fixture through consumer as the scan would, one directory per batch.
func scanFixture(t *testing.T, consumer music.Consumer, folders []fixtureFolder, audio fixtureAudio) {
	t.Helper()
	byDirectory := map[string][]scan.Observed{}
	for _, folder := range folders {
		for _, file := range folder.files {
			directory := path.Dir(file.relPath)
			size := int64(len("audio of " + file.relPath))
			observed := observedFile(file.relPath, size, file.tags)
			observed.Probe = audio.probes[path.Join(testRoot, file.relPath)]
			byDirectory[directory] = append(byDirectory[directory], observed)
		}
	}
	directories := make([]string, 0, len(byDirectory))
	for directory := range byDirectory {
		directories = append(directories, directory)
	}
	sort.Strings(directories)
	root := settings.RootFolder{ID: 1, Path: testRoot, Online: true}
	for _, directory := range directories {
		if err := consumer.Observe(t.Context(), root, 0, byDirectory[directory]); err != nil {
			t.Fatalf("Observe %s: %v", directory, err)
		}
	}
}

// scanOutcomes reads per folder what the scan recorded of each file.
func scanOutcomes(t *testing.T, opened *store.Store, folders []fixtureFolder) map[string]folderOutcome {
	t.Helper()
	queue, err := library.NewUnidentified(opened).List(t.Context(), nil, paginate.Cursor{}, 500)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	queued := map[string]library.Row{}
	for _, row := range queue {
		queued[row.RelPath] = row
	}
	rows, err := opened.Read().QueryContext(t.Context(), `SELECT lp.rel_path, wei.provider, wei.external_id
		FROM library_path lp JOIN work_file wf ON wf.media_object_id = lp.media_object_id
		JOIN work_external_id wei ON wei.work_id = wf.work_id`)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer func() { _ = rows.Close() }()
	albums, unverified := map[string][]string{}, map[string]bool{}
	for rows.Next() {
		var relPath, provider, external string
		if err := rows.Scan(&relPath, &provider, &external); err != nil {
			t.Fatalf("scan: %v", err)
		}
		switch provider {
		case music.ProviderReleaseGroup:
			albums[relPath] = append(albums[relPath], external)
		case music.ProviderLocalAlbum:
			unverified[relPath] = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows: %v", err)
	}
	outcomes := map[string]folderOutcome{}
	for _, folder := range folders {
		var outcome folderOutcome
		for _, file := range folder.files {
			row, isQueued := queued[file.relPath]
			found := albums[file.relPath]
			switch {
			case len(found) == 0 && unverified[file.relPath]:
				outcome.Unverified++
			case len(found) == 0 && isQueued && len(row.Candidates) > 0:
				outcome.Review++
			case len(found) == 0:
				outcome.Unidentified++
			case len(found) == 1 && found[0] == file.want:
				outcome.Matched++
			default:
				outcome.Wrong++
			}
		}
		outcomes[folder.name] = outcome
	}
	return outcomes
}

// importOutcomes asks the import's Matcher of each folder, inspected and grouped as the import job does, what it is.
func importOutcomes(t *testing.T, importer music.Importer, fsys *fsx.Mem, folders []fixtureFolder) map[string]folderOutcome {
	t.Helper()
	outcomes := map[string]folderOutcome{}
	for _, folder := range folders {
		top := strings.SplitN(folder.files[0].relPath, "/", 2)[0]
		root := path.Join(testRoot, top)
		var relPaths []string
		want := map[string]string{}
		for _, file := range folder.files {
			relPath := strings.TrimPrefix(file.relPath, top+"/")
			relPaths = append(relPaths, relPath)
			want[relPath] = file.want
		}
		grouper, err := importer.InspectTags(t.Context(), root, relPaths)
		if err != nil {
			t.Fatalf("InspectTags %s: %v", folder.name, err)
		}
		session, err := inspect.Run(t.Context(), fsys, root, inspect.Options{Tags: grouper, MediaSizeFloorBytes: 1})
		if err != nil {
			t.Fatalf("inspect %s: %v", folder.name, err)
		}
		matches := importer.MatchUnits(t.Context(), batch.MatchRequest{SourcePath: root, Units: session.Units, Threshold: music.DefaultAmbiguityThreshold})
		var outcome folderOutcome
		for index, unit := range session.Units {
			match := matches[index]
			for _, file := range unit.Media {
				switch {
				case match.External != nil && match.Confidence >= music.DefaultAmbiguityThreshold && match.External.ExternalID == want[file.RelPath]:
					outcome.Matched++
				case match.External != nil && match.Confidence >= music.DefaultAmbiguityThreshold:
					outcome.Wrong++
				case len(match.Candidates) > 0:
					outcome.Review++
				default:
					outcome.Unidentified++
				}
			}
		}
		outcomes[folder.name] = outcome
	}
	return outcomes
}

// TestScanFixture_PerFolderOutcomes is the music library scan measured over the fixture library, with the import's
// answer for each folder beside it: a scan in place must find at least what an import of the same folder finds.
func TestScanFixture_PerFolderOutcomes(t *testing.T) {
	opened, fsys, fake := newTestLibrary(t)
	folders := fixtureFolders()
	audio := fixtureLibrary(t, fsys, folders)
	attempts := library.NewAttempts(opened)
	consumer := music.NewConsumer(music.ConsumerConfig{
		FS: fsys, Physical: library.NewPhysical(opened), Identity: library.NewIdentity(opened),
		Unidentified: library.NewUnidentified(opened), Attempts: &attempts,
		Matcher: music.NewMatcher(music.MatcherConfig{
			Search: audio.catalogue, Albums: audio.catalogue, Tracks: audio.catalogue, Fingerprints: audio, AcoustID: audio,
		}),
		Clock: fake, Logger: slog.New(slog.DiscardHandler),
	})
	scanFixture(t, consumer, folders, audio)
	scanned := scanOutcomes(t, opened, folders)

	importer := music.NewImporter(music.ImporterConfig{
		Tool: audio, Search: audio.catalogue, Albums: audio.catalogue, AcoustID: audio, Logger: slog.New(slog.DiscardHandler),
	})
	imported := importOutcomes(t, importer, fsys, folders)

	wantScan := map[string]folderOutcome{
		"clean": {Matched: 6}, "text tags": {Matched: 5}, "multi-disc": {Matched: 8}, "compilation": {Matched: 5},
		"singles": {Matched: 3}, "compiled singles": {Matched: 3}, "untagged": {Matched: 5}, "untagged reissue": {Matched: 4},
		"partly tagged": {Matched: 5}, "mixed": {Matched: 4, Unidentified: 1}, "unknown": {Unverified: 3},
		"untagged unheard": {Matched: 5}, "untagged discs": {Unverified: 8}, "partial album": {Matched: 3},
		"bonus track": {Matched: 6}, "loose tracks": {Matched: 2}, "named reissue": {Matched: 4},
	}
	wantImport := map[string]folderOutcome{
		"clean": {Matched: 6}, "text tags": {Matched: 5}, "multi-disc": {Matched: 8}, "compilation": {Matched: 5},
		"singles": {Matched: 3}, "compiled singles": {Matched: 3}, "untagged": {Matched: 5}, "untagged reissue": {Matched: 4},
		"partly tagged": {Matched: 5}, "mixed": {Matched: 4, Unidentified: 1}, "unknown": {Unidentified: 3},
		"untagged unheard": {Matched: 5}, "untagged discs": {Unidentified: 8}, "partial album": {Matched: 3},
		"bonus track": {Matched: 6}, "loose tracks": {Matched: 2}, "named reissue": {Matched: 4},
	}
	for _, folder := range folders {
		if scanned[folder.name] != wantScan[folder.name] {
			t.Errorf("%s: scan %v, want %v", folder.name, scanned[folder.name], wantScan[folder.name])
		}
		if imported[folder.name] != wantImport[folder.name] {
			t.Errorf("%s: import %v, want %v", folder.name, imported[folder.name], wantImport[folder.name])
		}
	}
}
