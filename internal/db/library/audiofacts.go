package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
	"github.com/makearr/Solarr/internal/identify/audiotruth"
)

// AudioFacts holds what the audio measurements said about each file.
type AudioFacts struct{ store *store.Store }

// NewAudioFacts builds it over an open library store.
func NewAudioFacts(opened *store.Store) AudioFacts { return AudioFacts{store: opened} }

// UnmeasuredAudio is one probed audio file the measurements have not read.
type UnmeasuredAudio struct {
	MediaObjectID int64
	SizeBytes     int64
	RootFolderID  int64
	RelPath       string
	DurationMs    int64
	AudioCodec    string
	SampleRate    int
	BitDepth      int
	// Measured says the audio is known and only the tags are still to be read.
	Measured bool
}

// ListUnmeasured pages through the files of the roots never measured, or changed since, by id.
func (a AudioFacts) ListUnmeasured(ctx context.Context, rootFolderIDs []int64, afterID int64, limit int) ([]UnmeasuredAudio, error) {
	roots, err := json.Marshal(rootFolderIDs)
	if err != nil {
		return nil, err
	}
	rows, err := librarydb.New(a.store.Read()).ListAudioWithoutFacts(ctx, librarydb.ListAudioWithoutFactsParams{
		AfterID: afterID, RootFolderIds: string(roots), AlgoVersion: audiotruth.AlgoVersion, PageSize: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("library: list unmeasured audio: %w", err)
	}
	files := make([]UnmeasuredAudio, len(rows))
	for index, row := range rows {
		files[index] = UnmeasuredAudio{
			MediaObjectID: row.ID, SizeBytes: row.SizeBytes, RootFolderID: row.RootFolderID, RelPath: row.RelPath,
			DurationMs: row.DurationMs, AudioCodec: row.AudioCodec, SampleRate: int(row.SampleRate), BitDepth: int(row.BitDepth),
			Measured: row.Measured != 0,
		}
	}
	return files, nil
}

// Store keeps one file's facts, measured at sizeBytes.
func (a AudioFacts) Store(ctx context.Context, mediaObjectID, sizeBytes int64, facts audiotruth.Facts, at int64) error {
	slices, err := json.Marshal(facts.Slices)
	if err != nil {
		return err
	}
	err = a.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).UpsertAudioFacts(ctx, librarydb.UpsertAudioFactsParams{
			MediaObjectID: mediaObjectID, AlgoVersion: audiotruth.AlgoVersion, SizeBytes: sizeBytes, MeasuredAt: at,
			ContainerMs: facts.ContainerMs, Lossless: flag(facts.Lossless), Dsd: flag(facts.DSD), Decoded: flag(facts.Decoded),
			DecodedMs: facts.DecodedMs, SilenceMs: facts.SilenceMs, DecodeErrors: facts.DecodeErrors,
			LossyOrigin: string(facts.LossyOrigin), SlicesJson: string(slices), FlacMd5: string(facts.FlacMD5),
		})
	})
	if err != nil {
		return fmt.Errorf("library: store audio facts %d: %w", mediaObjectID, err)
	}
	return nil
}

func flag(set bool) int64 {
	if set {
		return 1
	}
	return 0
}

// AudioSubject is one measured file with what a check needs to name and judge it.
type AudioSubject struct {
	MediaObjectID   int64
	RootFolderID    int64
	RelPath         string
	WorkID          int64
	KnownMs         int64
	TagAudioChanged bool
	Facts           audiotruth.Facts
	// TagsMissing names the basic fields the file leaves empty, space separated.
	TagsMissing string
	// OtherReleaseGroup says the file's release group id is not one its album is known by.
	OtherReleaseGroup bool
}

// Subjects pages through the measured files of the roots by id; tagFailure is what the tag writer records when the
// audio differed.
func (a AudioFacts) Subjects(ctx context.Context, rootFolderIDs []int64, tagFailure string, afterID int64, limit int) ([]AudioSubject, error) {
	return a.subjects(ctx, rootFolderIDs, tagFailure, afterID, 0, limit)
}

// Subject answers one measured file of the roots; false when it has no current facts there.
func (a AudioFacts) Subject(ctx context.Context, rootFolderIDs []int64, tagFailure string, mediaObjectID int64) (AudioSubject, bool, error) {
	found, err := a.subjects(ctx, rootFolderIDs, tagFailure, 0, mediaObjectID, 1)
	if err != nil || len(found) == 0 {
		return AudioSubject{}, false, err
	}
	return found[0], true, nil
}

func (a AudioFacts) subjects(ctx context.Context, rootFolderIDs []int64, tagFailure string, afterID, onlyID int64, limit int) ([]AudioSubject, error) {
	roots, err := json.Marshal(rootFolderIDs)
	if err != nil {
		return nil, err
	}
	rows, err := librarydb.New(a.store.Read()).ListAudioFacts(ctx, librarydb.ListAudioFactsParams{
		TagFailure: nullString(tagFailure), GroupProvider: releaseGroupProvider, AfterID: afterID, RootFolderIds: string(roots), OnlyID: onlyID, PageSize: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("library: list audio facts: %w", err)
	}
	out := make([]AudioSubject, len(rows))
	for index, row := range rows {
		subject := AudioSubject{
			MediaObjectID: row.MediaObjectID, RootFolderID: row.RootFolderID, RelPath: row.RelPath, WorkID: row.WorkID,
			KnownMs: row.KnownMs, TagAudioChanged: row.TagAudioChanged != 0,
			TagsMissing: row.TagsMissing, OtherReleaseGroup: row.OtherReleaseGroup != 0,
			Facts: audiotruth.Facts{
				ContainerMs: row.ContainerMs, Lossless: row.Lossless != 0, DSD: row.Dsd != 0, Decoded: row.Decoded != 0,
				DecodedMs: row.DecodedMs, SilenceMs: row.SilenceMs, DecodeErrors: row.DecodeErrors,
				LossyOrigin: audiotruth.Origin(row.LossyOrigin), FlacMD5: audiotruth.MD5State(row.FlacMd5),
			},
		}
		if err := json.Unmarshal([]byte(row.SlicesJson), &subject.Facts.Slices); err != nil {
			return nil, fmt.Errorf("library: audio facts %d: %w", row.MediaObjectID, err)
		}
		out[index] = subject
	}
	return out, nil
}

// releaseGroupProvider names a music work's release group id.
const releaseGroupProvider = "musicbrainz:release-group"

// TagFacts is what one file's tags say, as the tag checks read them.
type TagFacts struct{ AlbumKey, AlbumArtistKey, Missing, ReleaseGroupMBID string }

// StoreTags keeps what a file's tags say.
func (a AudioFacts) StoreTags(ctx context.Context, mediaObjectID int64, facts TagFacts) error {
	err := a.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		return librarydb.New(tx).UpsertTagFacts(ctx, librarydb.UpsertTagFactsParams{
			MediaObjectID: mediaObjectID, AlbumKey: facts.AlbumKey, AlbumArtistKey: facts.AlbumArtistKey,
			Missing: facts.Missing, ReleaseGroupMbid: facts.ReleaseGroupMBID,
		})
	})
	if err != nil {
		return fmt.Errorf("library: store tag facts %d: %w", mediaObjectID, err)
	}
	return nil
}

// AlbumSubject is one music album with what the checks of a whole album read.
type AlbumSubject struct {
	WorkID, RootFolderID int64
	Title                string
	Year                 int64
	HasTracks, HasCover  bool
	// Albums and AlbumArtists count the different names its files carry.
	Albums, AlbumArtists int64
}

// Albums pages through the music albums with a file on the roots, by work id; onlyID narrows to one.
func (a AudioFacts) Albums(ctx context.Context, rootFolderIDs []int64, afterID, onlyID int64, limit int) ([]AlbumSubject, error) {
	roots, err := json.Marshal(rootFolderIDs)
	if err != nil {
		return nil, err
	}
	rows, err := librarydb.New(a.store.Read()).ListAlbumSubjects(ctx, librarydb.ListAlbumSubjectsParams{
		AfterID: afterID, OnlyID: onlyID, RootFolderIds: string(roots), PageSize: int64(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("library: list album subjects: %w", err)
	}
	out := make([]AlbumSubject, len(rows))
	for index, row := range rows {
		out[index] = AlbumSubject{
			WorkID: row.WorkID, RootFolderID: row.RootFolderID, Title: row.CanonicalTitle, Year: row.Year,
			HasTracks: row.HasTracks != 0, HasCover: row.HasCover != 0, Albums: row.Albums, AlbumArtists: row.AlbumArtists,
		}
	}
	return out, nil
}
