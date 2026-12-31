package music

import (
	"cmp"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/moving/naming"
)

// Naming tokens, Lidarr's spelling (ADR-23: music's vocabulary, never core's).
const (
	TokenArtistName               = "Artist Name"
	TokenArtistNameThe            = "Artist NameThe"
	TokenArtistCleanName          = "Artist CleanName"
	TokenArtistCleanNameThe       = "Artist CleanNameThe"
	TokenArtistNameFirstCharacter = "Artist NameFirstCharacter"
	TokenAlbumTitle               = "Album Title"
	TokenAlbumTitleThe            = "Album TitleThe"
	TokenAlbumCleanTitle          = "Album CleanTitle"
	TokenAlbumCleanTitleThe       = "Album CleanTitleThe"
	TokenAlbumType                = "Album Type"
	TokenAlbumGenre               = "Album Genre"
	TokenAlbumMbID                = "Album MbId"
	TokenReleaseYear              = "Release Year"
	TokenMedium                   = "medium"
	TokenMediumFormat             = "Medium Format"
	TokenTrack                    = "track"
	TokenTrackTitle               = "Track Title"
	TokenTrackCleanTitle          = "Track CleanTitle"
	TokenTrackArtistName          = "Track ArtistName"
	TokenTrackArtistCleanName     = "Track ArtistCleanName"
	TokenReleaseDisambiguation    = "Release Disambiguation"
	TokenArtistDisambiguation     = "Artist Disambiguation"
	TokenExplicit                 = "Explicit"
	TokenMediumTitle              = "Medium Title"
	TokenAudioCodec               = "MediaInfo AudioCodec"
	TokenAudioBitRate             = "MediaInfo AudioBitRate"
	TokenOriginalFilename         = "Original Filename"
	TokenAlbumDisambiguation      = "Album Disambiguation"
	TokenArtistMbID               = "Artist MbId"
	TokenAudioChannels            = "MediaInfo AudioChannels"
	TokenAudioBitsPerSample       = "MediaInfo AudioBitsPerSample"
	TokenAudioSampleRate          = "MediaInfo AudioSampleRate"
	TokenQualityTitle             = "Quality Title"
)

// Naming slots, Lidarr's three formats.
const (
	SlotArtistFolder   = "artist_folder"
	SlotStandardTrack  = "standard_track"
	SlotMultiDiscTrack = "multi_disc_track"
)

// NamingScheme is music's naming declaration. The first preset is the user's own default
// (2026-09-19), which reproduces the test library byte for byte.
var NamingScheme = naming.Scheme{
	Slots: []naming.Slot{
		{Key: SlotArtistFolder, Label: "Artist Folder Format", Help: "The folder each artist's albums go in."},
		{Key: SlotStandardTrack, Label: "Standard Track Format",
			Help: "A track of a single-disc release, below the artist folder. A / starts a folder."},
		{Key: SlotMultiDiscTrack, Label: "Multi Disc Track Format",
			Help: "A track of a release with more than one disc."},
	},
	Tokens: []naming.Token{
		{Spelling: "{Artist Name}", Group: "Artist", Example: "The Artist Name", Help: "The artist's name."},
		{Spelling: "{Artist NameThe}", Group: "Artist", Example: "Artist Name, The", Help: "The name with a leading The, A or An moved to the end."},
		{Spelling: "{Artist CleanName}", Group: "Artist", Example: "The Artist Name", Help: "The name without punctuation, & written as and."},
		{Spelling: "{Artist CleanNameThe}", Group: "Artist", Example: "Artist Name, The", Help: "The clean name with its leading article moved to the end."},
		{Spelling: "{Artist NameFirstCharacter}", Group: "Artist", Example: "A", Help: "The first letter of the name, ignoring a leading article. For A-Z folders."},
		{Spelling: "{Artist Disambiguation}", Group: "Artist", Example: "UK rock band", Help: "Tells artists of one name apart: the MusicBrainz comment, else the country. Empty when neither is known."},
		{Spelling: "{Artist MbId}", Group: "Artist", Example: "b1a9c0e2-…", Help: "The MusicBrainz artist id."},
		{Spelling: "{Album Title}", Group: "Album", Example: "The Album Title", Help: "The album's title."},
		{Spelling: "{Album TitleThe}", Group: "Album", Example: "Album Title, The", Help: "The title with a leading The, A or An moved to the end."},
		{Spelling: "{Album CleanTitle}", Group: "Album", Example: "The Album Title", Help: "The title without punctuation, & written as and."},
		{Spelling: "{Album CleanTitleThe}", Group: "Album", Example: "Album Title, The", Help: "The clean title with its leading article moved to the end."},
		{Spelling: "{Album Type}", Group: "Album", Example: "Album", Help: "Album, EP, Single, Broadcast or Other, from MusicBrainz."},
		{Spelling: "{Album Genre}", Group: "Album", Example: "Rock", Help: "The album's first genre."},
		{Spelling: "{Album MbId}", Group: "Album", Example: "d3f7a7c6-…", Help: "The MusicBrainz release group id."},
		{Spelling: "{Album Disambiguation}", Group: "Album", Example: "live", Help: "MusicBrainz's comment telling albums of one title apart. Empty for most albums."},
		{Spelling: "{Release Year}", Group: "Release date", Example: "2016", Help: "The year this release came out."},
		{Spelling: "{medium:0}", Group: "Medium", Example: "1", Help: "The disc number."},
		{Spelling: "{medium:00}", Group: "Medium", Example: "01", Help: "The disc number, two digits."},
		{Spelling: "{Medium Format}", Group: "Medium", Example: "CD", Help: "The medium: CD, Vinyl, Digital Media and so on."},
		{Spelling: "{track:0}", Group: "Track", Example: "1", Help: "The track number on its disc."},
		{Spelling: "{track:00}", Group: "Track", Example: "01", Help: "The track number, two digits."},
		{Spelling: "{Track Title}", Group: "Track", Example: "Track Title", Help: "The track's title."},
		{Spelling: "{Track CleanTitle}", Group: "Track", Example: "Track Title", Help: "The title without punctuation, & written as and."},
		{Spelling: "{Track ArtistName}", Group: "Track", Example: "Vessa Lund", Help: "The track's own credited artist; the album artist when the track names none."},
		{Spelling: "{Track ArtistCleanName}", Group: "Track", Example: "Vessa Lund", Help: "The track artist without punctuation, & written as and."},
		{Spelling: "{Release Disambiguation}", Group: "Release date", Example: "deluxe edition", Help: "What sets this edition apart: deluxe edition, 2011 remaster. Empty when none."},
		{Spelling: "{Explicit}", Group: "Release date", Example: "[E]", Help: "[E] for an explicit edition, [C] for a clean one, empty when unknown."},
		{Spelling: "{Medium Title}", Group: "Medium", Example: "Live in Berlin", Help: "The disc's own name. Empty for most discs."},
		{Spelling: "{MediaInfo AudioCodec}", Group: "Media info", Example: "FLAC", Help: "The audio codec measured from the file."},
		{Spelling: "{MediaInfo AudioBitRate}", Group: "Media info", Example: "320 kbps", Help: "The bitrate measured from the file."},
		{Spelling: "{MediaInfo AudioChannels}", Group: "Media info", Example: "2.0", Help: "The channels measured from the file."},
		{Spelling: "{MediaInfo AudioBitsPerSample}", Group: "Media info", Example: "24bit", Help: "The bits per sample measured from a lossless file."},
		{Spelling: "{MediaInfo AudioSampleRate}", Group: "Media info", Example: "44.1kHz", Help: "The sample rate measured from the file."},
		{Spelling: "{Quality Title}", Group: "Media info", Example: "FLAC 24bit", Help: "The quality as measured: FLAC, FLAC 24bit, MP3-320 and so on."},
		{Spelling: "{Original Filename}", Group: "Original", Example: "01 - track title", Help: "The name the file arrived with, without its extension."},
	},
	Presets: []naming.Preset{
		{Name: "Solarr default", Formats: map[string]string{
			SlotArtistFolder:   "{Artist Name}",
			SlotStandardTrack:  "{Album Title} ({Release Year})/{Artist Name} - {track:00} - {Track Title}",
			SlotMultiDiscTrack: "{Album Title} ({Release Year})/{Artist Name} - {medium:0}-{track:00} - {Track Title}",
		}},
		{Name: "Lidarr default", Formats: map[string]string{
			SlotArtistFolder:   "{Artist Name}",
			SlotStandardTrack:  "{Album Title} ({Release Year})/{Artist Name} - {Album Title} - {track:00} - {Track Title}",
			SlotMultiDiscTrack: "{Album Title} ({Release Year})/{Medium Format} {medium:00}/{Artist Name} - {Album Title} - {track:00} - {Track Title}",
		}},
		{Name: "Disc folders", Formats: map[string]string{
			SlotArtistFolder:   "{Artist Name}",
			SlotStandardTrack:  "{Album Title} ({Release Year})/{track:00} - {Track Title}",
			SlotMultiDiscTrack: "{Album Title} ({Release Year})/Disc {medium:0}/{track:00} - {Track Title}",
		}},
	},
}

// Naming is one library's naming, resolved: templates, character options, and whether files
// are renamed at all (Lidarr's "Rename Tracks").
type Naming struct {
	Formats     map[string]string
	Options     naming.Options
	RenameFiles bool
}

// NamingFor resolves a library's stored profile; nil is the scheme's default preset.
func NamingFor(profile *settings.NamingProfile) Naming {
	return Naming(NamingScheme.Resolve(profile, naming.DefaultOptions))
}

// DefaultNamingProfile is NamingFor(nil) in stored form: what a never-saved library uses.
func DefaultNamingProfile() settings.NamingProfile {
	return NamingScheme.DefaultProfile(naming.DefaultOptions)
}

// ValidateNaming is settings.NamingValidator for music.
func ValidateNaming(profile settings.NamingProfile) error {
	return NamingScheme.ValidateProfile(profile)
}

// saysMeasured says whether a format names anything only a measurement of the file answers.
func (n Naming) saysMeasured() bool {
	for _, format := range n.Formats {
		if lower := strings.ToLower(format); strings.Contains(lower, "mediainfo") || strings.Contains(lower, "quality") {
			return true
		}
	}
	return false
}

// RenderTrack renders one track's path below its root: the artist folder, then the standard
// or multi-disc format. With RenameFiles off the file keeps originalRelPath's own name.
func (n Naming) RenderTrack(track TrackNaming, discCount int, originalRelPath string) (string, []naming.Warning, error) {
	slot := SlotStandardTrack
	if discCount > 1 {
		slot = SlotMultiDiscTrack
	}
	segments, err := naming.Compile(n.Formats[SlotArtistFolder] + "/" + n.Formats[slot])
	if err != nil {
		return "", nil, fmt.Errorf("music: naming %s: %w", slot, err)
	}
	extension := path.Ext(originalRelPath)
	rendered, warnings, err := naming.RenderPath(segments, track.Context(), n.Options, extension)
	if err != nil {
		return "", warnings, err
	}
	if !n.RenameFiles {
		rendered = keptFileName(rendered, originalRelPath)
	}
	return rendered, warnings, nil
}

// RenderArtistFolder renders the artist folder alone, for creating an empty one.
func (n Naming) RenderArtistFolder(artistName, disambiguation string) (string, error) {
	segments, err := naming.Compile(n.Formats[SlotArtistFolder])
	if err != nil {
		return "", fmt.Errorf("music: naming %s: %w", SlotArtistFolder, err)
	}
	rendered, _, err := naming.RenderPath(segments, TrackNaming{ArtistName: artistName, ArtistDisambiguation: disambiguation}.Context(), n.Options, "")
	return rendered, err
}

// TrackNaming is every fact a track's name can draw on; a zero field renders as absent.
type TrackNaming struct {
	ArtistName   string
	AlbumTitle   string
	AlbumType    string
	AlbumGenre   string
	AlbumMbID    string
	ReleaseYear  int
	Medium       int
	MediumFormat string
	Track        int
	TrackTitle   string
	// TrackArtistName is the track's own credit; empty means the album artist.
	TrackArtistName       string
	ReleaseDisambiguation string
	ArtistDisambiguation  string
	// Explicit is the edition's mark, "[E]" or "[C]".
	Explicit         string
	MediumTitle      string
	AudioCodec       string
	AudioBitRateKbps int64
	OriginalFilename string
	// AlbumDisambiguation is the provider's comment on the album itself, apart from the edition's.
	AlbumDisambiguation string
	ArtistMbID          string
	// AudioChannels is the probe's layout or count, "stereo", "5.1(side)" or "6".
	AudioChannels   string
	AudioBitDepth   int64
	AudioSampleRate int64
	AudioLossless   bool
}

// Context spells every token out, the derived forms included.
func (t TrackNaming) Context() naming.Context {
	ctx := naming.Context{}
	set := func(name, value string) {
		if value != "" {
			ctx[name] = value
		}
	}
	if t.ArtistName != "" {
		set(TokenArtistName, t.ArtistName)
		set(TokenArtistNameThe, naming.TitleThe(t.ArtistName))
		set(TokenArtistCleanName, naming.CleanTitle(t.ArtistName))
		set(TokenArtistCleanNameThe, naming.TitleThe(naming.CleanTitle(t.ArtistName)))
		set(TokenArtistNameFirstCharacter, naming.FirstCharacter(t.ArtistName))
	}
	if t.AlbumTitle != "" {
		set(TokenAlbumTitle, t.AlbumTitle)
		set(TokenAlbumTitleThe, naming.TitleThe(t.AlbumTitle))
		set(TokenAlbumCleanTitle, naming.CleanTitle(t.AlbumTitle))
		set(TokenAlbumCleanTitleThe, naming.TitleThe(naming.CleanTitle(t.AlbumTitle)))
	}
	set(TokenAlbumType, t.AlbumType)
	set(TokenAlbumGenre, t.AlbumGenre)
	set(TokenAlbumMbID, t.AlbumMbID)
	if t.ReleaseYear > 0 {
		set(TokenReleaseYear, strconv.Itoa(t.ReleaseYear))
	}
	// A file with no disc tag is on disc 1, as Lidarr numbers it.
	set(TokenMedium, strconv.Itoa(max(t.Medium, 1)))
	set(TokenMediumFormat, t.MediumFormat)
	if t.Track > 0 {
		set(TokenTrack, strconv.Itoa(t.Track))
	}
	if t.TrackTitle != "" {
		set(TokenTrackTitle, t.TrackTitle)
		set(TokenTrackCleanTitle, naming.CleanTitle(t.TrackTitle))
	}
	trackArtist := t.TrackArtistName
	if trackArtist == "" {
		trackArtist = t.ArtistName
	}
	set(TokenTrackArtistName, trackArtist)
	if trackArtist != "" {
		set(TokenTrackArtistCleanName, naming.CleanTitle(trackArtist))
	}
	set(TokenReleaseDisambiguation, t.ReleaseDisambiguation)
	set(TokenArtistDisambiguation, t.ArtistDisambiguation)
	set(TokenExplicit, t.Explicit)
	set(TokenMediumTitle, t.MediumTitle)
	set(TokenAudioCodec, strings.ToUpper(t.AudioCodec))
	if t.AudioBitRateKbps > 0 {
		set(TokenAudioBitRate, fmt.Sprintf("%d kbps", t.AudioBitRateKbps))
	}
	set(TokenOriginalFilename, t.OriginalFilename)
	set(TokenAlbumDisambiguation, t.AlbumDisambiguation)
	set(TokenArtistMbID, t.ArtistMbID)
	set(TokenAudioChannels, channelsText(t.AudioChannels))
	if t.AudioBitDepth > 0 {
		set(TokenAudioBitsPerSample, fmt.Sprintf("%dbit", t.AudioBitDepth))
	}
	if t.AudioSampleRate > 0 {
		set(TokenAudioSampleRate, strconv.FormatFloat(float64(t.AudioSampleRate)/1000, 'f', -1, 64)+"kHz")
	}
	set(TokenQualityTitle, t.qualityTitle())
	return ctx
}

// channelsText writes a probed layout or count as front.lfe, "2.0" or "5.1".
func channelsText(layout string) string {
	layout, _, _ = strings.Cut(layout, "(")
	switch layout {
	case "mono":
		return "1.0"
	case "stereo":
		return "2.0"
	case "quad":
		return "4.0"
	}
	if count, err := strconv.Atoi(layout); err == nil {
		return strconv.Itoa(count) + ".0"
	}
	return layout
}

// lossyRungs are the bit rates a lossy quality is named after; a measured rate within 5% of one is it.
var lossyRungs = []int64{96, 128, 160, 192, 224, 256, 320}

// qualityTitle names a measured file as the *Arrs name a quality: "FLAC", "FLAC 24bit", "MP3-320".
func (t TrackNaming) qualityTitle() string {
	codec := strings.ToUpper(t.AudioCodec)
	switch {
	case codec == "":
		return ""
	case strings.HasPrefix(codec, "PCM_"):
		codec = "WAV"
	}
	if t.AudioLossless {
		if t.AudioBitDepth > 16 {
			return codec + " " + strconv.FormatInt(t.AudioBitDepth, 10) + "bit"
		}
		return codec
	}
	rate := t.AudioBitRateKbps
	for _, rung := range lossyRungs {
		if rate*20 >= rung*19 && rate*20 <= rung*21 {
			rate = rung
			break
		}
	}
	if rate <= 0 {
		return codec
	}
	return codec + "-" + strconv.FormatInt(rate, 10)
}

// NamingExample is one rendered sample for the naming screen.
type NamingExample struct {
	Label string
	Path  string
}

var (
	singleDiscExample = TrackNaming{
		ArtistName: "Vessa Lund & The Low Tides", AlbumTitle: "Quiet Harbour", AlbumType: "Album",
		AlbumGenre: "Rock", AlbumMbID: "3f6b1c2e-8d4a-4b7e-9a15-6c2d7e0f4a81", ReleaseYear: 1988,
		Medium: 1, MediumFormat: "CD", Track: 1, TrackTitle: "The Furab Keke",
		TrackArtistName: "Vessa Lund", ReleaseDisambiguation: "deluxe edition", MediumTitle: "Harbour Side",
		ArtistDisambiguation: "UK rock band", Explicit: "[E]",
		AudioCodec: "flac", AudioBitRateKbps: 1011, OriginalFilename: "01 - wait then go",
		AlbumDisambiguation: "live", ArtistMbID: "b1a9c0e2-6f4d-4d7a-8a39-0c5e2b7d9f10",
		AudioChannels: "stereo", AudioBitDepth: 24, AudioSampleRate: 44100, AudioLossless: true,
	}
	multiDiscExample = TrackNaming{
		ArtistName: "Vessa Lund & The Low Tides", AlbumTitle: "Harbour Songs / The Salt Road",
		AlbumType: "Album", AlbumGenre: "Rock", AlbumMbID: "a9d2e7b4-51c3-4f68-b0e9-2d7c8a1f3e56",
		ReleaseYear: 2004, Medium: 2, MediumFormat: "CD", Track: 3, TrackTitle: "Wait, Then Go",
		AudioCodec: "flac", AudioBitRateKbps: 987, OriginalFilename: "2-03 wait then go",
	}
)

// NamingExamples renders the samples the naming screen shows under its formats, Lidarr's
// "Single Track Example" and "Multi-Disc Track Example".
func NamingExamples(n Naming) []NamingExample {
	examples := make([]NamingExample, 0, 2)
	for _, sample := range []struct {
		label     string
		track     TrackNaming
		discCount int
	}{
		{"Single Track Example", singleDiscExample, 1},
		{"Multi-Disc Track Example", multiDiscExample, 2},
	} {
		rendered, _, err := n.RenderTrack(sample.track, sample.discCount, sample.track.OriginalFilename+".flac")
		if err != nil {
			rendered = err.Error()
		}
		examples = append(examples, NamingExample{Label: sample.label, Path: rendered})
	}
	return examples
}

// NamingContext builds a track's naming facts from the work detail page's own data.
func NamingContext(
	detail library.WorkDetail, edition library.EditionDetail, part library.PartDetail, currentRelPath string,
) (TrackNaming, error) {
	disc, track, err := parseMediaRef(part.Part.MediaRef)
	if err != nil {
		return TrackNaming{}, fmt.Errorf("music: naming context: %w", err)
	}
	facts := TrackNaming{
		AlbumTitle: detail.Work.CanonicalTitle, Medium: disc, Track: track,
		OriginalFilename: strings.TrimSuffix(path.Base(currentRelPath), path.Ext(currentRelPath)),
	}
	if artist, found := firstArtistCredit(detail.Credits); found {
		facts.ArtistName, facts.ArtistDisambiguation = artist.PersonName, artist.Disambiguation
		facts.ArtistMbID = artist.ExternalIDs[ProviderArtist]
	}
	facts.AlbumDisambiguation = detail.Disambiguation
	if year, ok := releaseYear(detail, edition); ok {
		facts.ReleaseYear = year
	}
	if detail.Work.Subtype.Valid {
		facts.AlbumType = detail.Work.Subtype.String
	}
	if len(detail.Genres) > 0 {
		facts.AlbumGenre = detail.Genres[0]
	}
	for _, id := range detail.ExternalIDs {
		if id.Provider == ProviderReleaseGroup {
			facts.AlbumMbID = id.ExternalID
			break
		}
	}
	if edition.Edition.Format.Valid {
		facts.MediumFormat = edition.Edition.Format.String
	}
	if part.Part.Title.Valid {
		facts.TrackTitle = part.Part.Title.String
	}
	facts.TrackArtistName, facts.MediumTitle = part.ArtistCredit, part.MediumTitle
	facts.ReleaseDisambiguation = edition.Disambiguation
	facts.Explicit = advisoryMark(cmp.Or(settings.Advisory(edition.Advisory), advisoryOf(edition.Disambiguation)))
	if part.File != nil {
		facts.AudioCodec = part.File.AudioCodec
		facts.AudioBitRateKbps = part.File.BitrateKbps
		facts.AudioChannels, facts.AudioLossless = part.File.AudioChannels, part.File.Lossless
		facts.AudioBitDepth, facts.AudioSampleRate = part.File.BitDepth, part.File.SampleRate
	}
	return facts, nil
}

// mediaRefPattern parses music.Consumer's own "disc%d:track%d" convention back apart.
var mediaRefPattern = regexp.MustCompile(`^disc(\d+):track(\d+)$`)

// DiscCount is how many discs a release spans, counting only parts whose media_ref parses.
func DiscCount(parts []library.PartDetail) int {
	discs := make(map[int]struct{}, 1)
	for _, part := range parts {
		if disc, _, err := parseMediaRef(part.Part.MediaRef); err == nil {
			discs[disc] = struct{}{}
		}
	}
	return len(discs)
}

func firstArtistCredit(credits []library.Credit) (library.Credit, bool) {
	for _, credit := range credits {
		if credit.Role == CreditRoleArtist {
			return credit, true
		}
	}
	return library.Credit{}, false
}

// releaseYear prefers the pressing's own year over the release group's first release:
// a reissue folder conventionally names the reissue.
func releaseYear(detail library.WorkDetail, edition library.EditionDetail) (int, bool) {
	if edition.Edition.Year.Valid {
		return int(edition.Edition.Year.Int64), true
	}
	if detail.Work.Year.Valid {
		return int(detail.Work.Year.Int64), true
	}
	return 0, false
}

func parseMediaRef(mediaRef string) (disc, track int, err error) {
	match := mediaRefPattern.FindStringSubmatch(mediaRef)
	if match == nil {
		return 0, 0, fmt.Errorf("media_ref %q does not match \"discN:trackM\"", mediaRef)
	}
	disc, _ = strconv.Atoi(match[1])
	track, _ = strconv.Atoi(match[2])
	return disc, track, nil
}

// ParsePartRef reads the disc and track a music part's media_ref names.
func ParsePartRef(mediaRef string) (disc, track int, err error) { return parseMediaRef(mediaRef) }
