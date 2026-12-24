package music

import (
	"context"
	"fmt"
	"log/slog"
	"path"
	"slices"

	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/metadata/acoustid"
	"github.com/makearr/Solarr/internal/metadata/musicbrainz"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

var _ batch.Pairer = Importer{}

// Pairing implements batch.Pairer: the release the album matcher picks for these files, else the album's own, with the
// track it proposes for each file.
func (i Importer) Pairing(ctx context.Context, request batch.HeldRequest, fingerprint bool) (batch.Pairing, error) {
	ctx = musicbrainz.ForLibrary(ctx, request.CategoryID)
	if i.config.Albums == nil || request.As == nil || request.As.Provider != albumExternalID(request.As.ExternalID, 1).Provider {
		return batch.Pairing{}, batch.ErrNoPairing
	}
	probes, err := i.readProbes(ctx, request)
	if err != nil {
		return batch.Pairing{}, err
	}
	var locals []LocalTrack
	var at []int
	for index, media := range request.Unit.Media {
		if probes[index].Err == nil {
			locals = append(locals, ReadLocalTrack(probes[index].Tags, probes[index].Measured, media.RelPath))
			at = append(at, index)
		}
	}
	var result batch.Pairing
	if fingerprint {
		result.Fingerprinted = i.recogniseLocals(ctx, request, at, locals)
	}
	group, release, tracks, err := i.releaseToPair(ctx, *request.As, request.ReleaseID, locals)
	if err != nil {
		return batch.Pairing{}, fmt.Errorf("music: pair files: %w", err)
	}
	proposed := map[int]ReleaseTrack{}
	for local, track := range tracks {
		if track != nil && local < len(at) {
			proposed[at[local]] = *track
		}
	}
	result.As, result.ReleaseID, result.Title, result.Artist = *request.As, release.MBID, group.Title, creditNames(group.ArtistCredit)
	for index, media := range request.Unit.Media {
		file := batch.PairedFile{RelPath: media.RelPath, Title: path.Base(media.RelPath)}
		if probe := probes[index]; probe.Err == nil {
			file.Title = probe.Tags.First("title")
			if file.Title == "" {
				file.Title = path.Base(media.RelPath)
			}
			file.Codec, file.DurationMs = probe.Measured.AudioCodec, probe.Measured.Duration.Milliseconds()
			file.BitrateKbps = int(max(probe.Measured.AudioBitrate, probe.Measured.OverallBitrate) / 1000)
		}
		if track, found := proposed[index]; found {
			file.Disc, file.Track = track.Disc, track.Position
		}
		result.Files = append(result.Files, file)
	}
	for _, medium := range release.Media {
		for _, track := range medium.Tracks {
			result.Tracks = append(result.Tracks, batch.PairTrack{Disc: medium.Position, Position: track.Position, Title: track.Title, DurationMs: track.DurationMs})
		}
	}
	return result, nil
}

// releaseToPair is the release of the album named whose tracks the files are shown beside, and the track each file looks
// like: the release named, else the one the files match, else the album's likeliest with nothing proposed.
func (i Importer) releaseToPair(
	ctx context.Context, as batch.Named, releaseID string, locals []LocalTrack,
) (musicbrainz.ReleaseGroup, musicbrainz.Release, []*ReleaseTrack, error) {
	if releaseID != "" {
		group, release, err := i.config.Albums.Album(ctx, musicbrainz.PriorityInteractive, as.ExternalID, releaseID)
		if err != nil {
			return group, release, nil, err
		}
		candidate := AlbumCandidate{ReleaseGroup: group, ArtistCredit: creditNames(group.ArtistCredit), Release: release}
		return group, release, DecideAlbum(locals, []AlbumCandidate{candidate}).Scores[0].Tracks, nil
	}
	decision, err := IdentifyAlbum(ctx, i.config.Albums, musicbrainz.PriorityInteractive, locals, Seeds{Grabbed: []string{as.ExternalID}})
	if err != nil {
		return musicbrainz.ReleaseGroup{}, musicbrainz.Release{}, nil, err
	}
	if decision.Best != nil && decision.Best.Candidate.ReleaseGroup.MBID == as.ExternalID {
		return decision.Best.Candidate.ReleaseGroup, decision.Best.Candidate.Release, decision.Best.Tracks, nil
	}
	// The files fit another album better; the person chose this one. Asked without a release, Album answers no tracks.
	group, _, err := i.config.Albums.Album(ctx, musicbrainz.PriorityInteractive, as.ExternalID, "")
	if err != nil {
		return group, musicbrainz.Release{}, nil, err
	}
	releases, err := i.config.Albums.Releases(ctx, musicbrainz.PriorityInteractive, as.ExternalID)
	if err != nil {
		return group, musicbrainz.Release{}, nil, err
	}
	choice, found := chooseRelease(group, releases, locals, "")
	if !found {
		return group, musicbrainz.Release{}, nil, batch.ErrNoPairing
	}
	return group, choice.Release, nil, nil
}

func (i Importer) readProbes(ctx context.Context, request batch.HeldRequest) ([]mediatool.Probe, error) {
	absolute := make([]string, len(request.Unit.Media))
	for index, file := range request.Unit.Media {
		absolute[index] = path.Join(request.SourcePath, file.RelPath)
	}
	probes, err := i.config.Tool.ReadTags(ctx, absolute)
	if err != nil {
		return nil, fmt.Errorf("music: probe held unit: %w", err)
	}
	if len(probes) != len(absolute) {
		return nil, fmt.Errorf("music: probe held unit: %d answers for %d files", len(probes), len(absolute))
	}
	return probes, nil
}

// recogniseLocals names each local track by the recording its audio is, as the library scan's fingerprint pass does;
// a file nothing answers for keeps what its tags say. It answers how many were recognised.
func (i Importer) recogniseLocals(ctx context.Context, request batch.HeldRequest, at []int, locals []LocalTrack) int {
	if i.config.AcoustID == nil {
		return 0
	}
	paths := make([]string, len(at))
	for local, index := range at {
		paths[local] = path.Join(request.SourcePath, request.Unit.Media[index].RelPath)
	}
	prints, err := i.config.Tool.Fingerprint(ctx, paths)
	if err != nil || len(prints) != len(paths) {
		i.logger.Warn("fingerprinting failed", slog.Any("error", err))
		return 0
	}
	recognised := make([][]acoustid.Recording, len(prints))
	for local, print := range prints {
		if print.Err != nil || print.Chromaprint == "" {
			continue
		}
		matches, err := i.config.AcoustID.Lookup(ctx, print.Chromaprint, print.Duration)
		if err != nil {
			i.logger.Warn("acoustid lookup failed", slog.Any("error", err))
			continue
		}
		recognised[local] = namedRecordings(matches)
	}
	artist, found := consensusArtist(recognised), 0
	for local := range locals {
		if recording, ok := chooseRecording(recognised[local], artist, prints[local].Duration); ok {
			locals[local].RecordingMBID = recording.MBID
			found++
		}
	}
	return found
}

// pairedPlacement is a person's own pairing as the matcher's decision, and the unit cut to the files it names.
func (i Importer) pairedPlacement(ctx context.Context, request batch.HeldRequest) (*AlbumPlacement, batch.HeldRequest, error) {
	if i.config.Albums == nil || request.As == nil || request.As.Provider != albumExternalID(request.As.ExternalID, 1).Provider || request.ReleaseID == "" {
		return nil, request, batch.ErrNoPairing
	}
	group, release, err := i.config.Albums.Album(ctx, musicbrainz.PriorityInteractive, request.As.ExternalID, request.ReleaseID)
	if err != nil {
		return nil, request, fmt.Errorf("music: paired release: %w", err)
	}
	if release.MBID != request.ReleaseID {
		return nil, request, batch.ErrPairNotOnRelease
	}
	tracks := map[[2]int]ReleaseTrack{}
	for _, medium := range release.Media {
		for _, track := range medium.Tracks {
			tracks[[2]int{medium.Position, track.Position}] = ReleaseTrack{
				Disc: medium.Position, Position: track.Position, Title: track.Title, RecordingMBID: track.RecordingMBID,
			}
		}
	}
	placement := &AlbumPlacement{
		ReleaseMBID: release.MBID, AlbumTitle: group.Title, ArtistName: creditNames(group.ArtistCredit),
		ReleaseYear: parseYear(release.Date), DiscCount: len(release.Media), Tracks: map[string]ReleaseTrack{},
	}
	if placement.ReleaseYear == nil {
		placement.ReleaseYear = parseYear(group.FirstReleaseDate)
	}
	kept := request.Unit.Media[:0:0]
	for _, pair := range request.Pairs {
		key := [2]int{pair.Disc, pair.Track}
		track, onRelease := tracks[key]
		file := slices.IndexFunc(request.Unit.Media, func(media inspect.File) bool { return media.RelPath == pair.RelPath })
		if _, twice := placement.Tracks[pair.RelPath]; !onRelease || twice || file < 0 {
			return nil, request, batch.ErrPairNotOnRelease
		}
		delete(tracks, key)
		placement.Tracks[pair.RelPath] = track
		kept = append(kept, request.Unit.Media[file])
	}
	request.Unit.Media = kept
	return placement, request, nil
}

// PlannedPath implements batch.Planner for the one file of a pairing.
func (i Importer) PlannedPath(ctx context.Context, request batch.HeldRequest) (string, error) {
	ctx = musicbrainz.ForLibrary(ctx, request.CategoryID)
	planner, ok := i.config.Committer.(PlanningCommitter)
	best, chosen := chosenIdentification(request)
	if !ok || !chosen {
		return "", batch.ErrNoPairing
	}
	matched, request, err := i.pairedPlacement(ctx, request)
	if err != nil {
		return "", err
	}
	probes, err := i.readProbes(ctx, request)
	if err != nil {
		return "", err
	}
	return planner.PlannedPath(ctx, request.SourcePath, request.Unit, best, UnitTagSourceFor(request.SourcePath, probes), request.CategoryID, matched)
}
