// Package findings holds the library checks: one table of what they are, one pure evaluator each and the rules a finding
// lives by. See documentation/contributing/findings.md.
package findings

import (
	"context"
	"slices"
	"strconv"
	"strings"
)

// Key names a check; the web catalogue holds its words (finding.<key>.label and .verb).
type Key string

// The checks.
const (
	AudioCorrupt       Key = "audio_corrupt"
	AudioTruncated     Key = "audio_truncated"
	AudioSilencePadded Key = "audio_silence_padded"
	// AudioShorterThanListed can be a short edit or a wrong match, so measuring again proves nothing.
	AudioShorterThanListed Key = "audio_shorter_than_listed"
	AudioFakeLossless      Key = "audio_fake_lossless"
	AudioFlacMD5           Key = "audio_flac_md5"
	TagWriteAudioChanged   Key = "tag_write_audio_changed"
	TagsEmpty              Key = "tags_empty"
	TagsDisagree           Key = "tags_disagree"
	TagsOtherAlbum         Key = "tags_other_album"
	CoverMissing           Key = "cover_missing"
	MetadataGaps           Key = "metadata_gaps"
	// TitleChanged and PartsLost are changes a refresh holds until a person accepts them.
	TitleChanged Key = "title_changed"
	// WorkSwitched is a file a rescan reads as another title than the one it is on; it stays where it is.
	WorkSwitched       Key = "work_switched"
	PartsLost          Key = "parts_lost"
	RuntimeImplausible Key = "runtime_implausible"
	DateImpossible     Key = "date_impossible"
)

// Nature says who may act on a finding: Safe is part of "fix all safe", Destructive is fixed only when chosen and
// confirmed, Review has nothing to do but look.
type Nature string

// The natures.
const (
	Safe        Nature = "safe"
	Destructive Nature = "destructive"
	Review      Nature = "review"
)

// Action is what a fix does.
type Action string

// The actions.
const (
	NoAction Action = ""
	// Replace recycles the file, blocks its bytes and its release and wants the item again.
	Replace Action = "replace"
	// FillTags writes what is known into the fields a file leaves empty.
	FillTags Action = "fill_tags"
	// Refresh asks the providers about the album again.
	Refetch Action = "refresh"
	// Accept applies a change that was held.
	Accept Action = "accept"
)

// Category groups checks for the type filter.
type Category string

// The categories.
const (
	Audio  Category = "audio"
	Tags   Category = "tags"
	Albums Category = "metadata"
)

// Check is one row of the table.
type Check struct {
	Key      Key
	Category Category
	Nature   Nature
	Action   Action
}

var checks = []Check{
	{AudioCorrupt, Audio, Safe, Replace},
	{AudioTruncated, Audio, Safe, Replace},
	{AudioSilencePadded, Audio, Destructive, Replace},
	{AudioShorterThanListed, Audio, Destructive, Replace},
	{AudioFakeLossless, Audio, Destructive, Replace},
	{AudioFlacMD5, Audio, Destructive, Replace},
	{TagWriteAudioChanged, Tags, Review, NoAction},
	{TagsEmpty, Tags, Safe, FillTags},
	{TagsDisagree, Tags, Review, NoAction},
	{TagsOtherAlbum, Tags, Review, NoAction},
	{CoverMissing, Albums, Safe, Refetch},
	{MetadataGaps, Albums, Safe, Refetch},
	{TitleChanged, Albums, Destructive, Accept},
	{PartsLost, Albums, Destructive, Accept},
	{WorkSwitched, Albums, Review, NoAction},
	{RuntimeImplausible, Albums, Review, NoAction},
	{DateImpossible, Albums, Review, NoAction},
}

// Checks is every check, in the order a page lists them.
func Checks() []Check { return slices.Clone(checks) }

// Lookup answers a check by key.
func Lookup(key Key) (Check, bool) {
	for _, check := range checks {
		if check.Key == key {
			return check, true
		}
	}
	return Check{}, false
}

// SubjectKind is what a finding is about.
type SubjectKind string

// The subjects.
const (
	SubjectFile       SubjectKind = "file"
	SubjectWork       SubjectKind = "work"
	SubjectRootFolder SubjectKind = "root_folder"
)

// Fact is one measured value behind a finding; the web catalogue words Key.
type Fact struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Observation is what a check saw about one subject. Leave a check out altogether when it could not tell: an unknown
// neither raises a finding nor closes one.
type Observation struct {
	Check        Key
	Kind         SubjectKind
	SubjectID    int64
	RootFolderID int64
	WorkID       int64
	// Label names the subject to a person, a path relative to its root for a file.
	Label    string
	Failing  bool
	Evidence []Fact
}

// Recorder is all another part of the program needs to raise and close findings of its checks.
type Recorder interface {
	Record(ctx context.Context, observations []Observation) error
}

// EmptyTags judges a file's empty fields; fills says the tag writer fills them anyway, so nothing is to be done.
func EmptyTags(missing string, fills bool) Verdict {
	return Verdict{Check: TagsEmpty, Failing: missing != "" && !fills, Evidence: []Fact{{Key: "missing", Value: missing}}}
}

// OtherAlbum judges a file whose release group id is not its album's.
func OtherAlbum(other bool) Verdict {
	return Verdict{Check: TagsOtherAlbum, Failing: other}
}

// AlbumFacts is what is known of one album as a whole.
type AlbumFacts struct {
	Year                 int64
	HasTracks, HasCover  bool
	Albums, AlbumArtists int64
}

// EvaluateAlbum judges every check of an album.
func EvaluateAlbum(album AlbumFacts) []Verdict {
	var gaps []string
	if album.Year == 0 {
		gaps = append(gaps, "year")
	}
	if !album.HasTracks {
		gaps = append(gaps, "tracklist")
	}
	return []Verdict{
		{Check: CoverMissing, Failing: !album.HasCover},
		{Check: MetadataGaps, Failing: len(gaps) > 0, Evidence: []Fact{{Key: "missing", Value: strings.Join(gaps, " ")}}},
		{Check: TagsDisagree, Failing: album.Albums > 1 || album.AlbumArtists > 1, Evidence: []Fact{
			{Key: "album_names", Value: strconv.FormatInt(album.Albums, 10)}, {Key: "album_artists", Value: strconv.FormatInt(album.AlbumArtists, 10)},
		}},
	}
}
