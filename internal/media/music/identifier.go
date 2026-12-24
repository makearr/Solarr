package music

import (
	"context"
	"fmt"
	"strconv"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// StrategyEmbeddedTag is this strategy's name in Identification.Strategy, one of the
// six ADR-24 names.
const StrategyEmbeddedTag = "embedded-tag"

// OrderEmbeddedTag puts this second in the chain, after a hash match on a file the
// library has already seen and before anything that reads bytes or calls out. It is
// the cheapest strategy that can identify a file the library has never seen.
const OrderEmbeddedTag = 20

// How likely an embedded MBID is to be right (2026-09-24: confidence is a calibrated likelihood;
// PrecedenceAsserted, not these numbers, is what puts a tag above any guess). A mis-tag is rare.
const (
	// confidenceReleaseGroup is a work identified directly by its own MBID.
	confidenceReleaseGroup = 0.98
	// confidenceFromRelease names the work through its release, one unambiguous hop.
	confidenceFromRelease = 0.97
	// confidenceFromRecording is the weakest: a recording appears on many releases.
	confidenceFromRecording = 0.80
)

// TagSource supplies the tags for a file. It exists so the chain never spawns a
// subprocess per file: a scan reads a whole batch through mediatool in one call and
// answers from that (ADR-28, ADR-30).
type TagSource interface {
	TagsFor(ctx context.Context, file model.FileRef) (mediatool.Tags, error)
}

// MBIDIdentifier identifies a music file from the MusicBrainz ids it already
// carries, with **no network call** -- ADR-29's central claim, and what makes the
// library usable in the time it takes to read tags rather than in fourteen hours.
type MBIDIdentifier struct{ tags TagSource }

// NewMBIDIdentifier builds it over a source of already-read tags.
func NewMBIDIdentifier(tags TagSource) MBIDIdentifier { return MBIDIdentifier{tags: tags} }

// Name identifies the strategy in a Decision.
func (MBIDIdentifier) Name() string { return "musicbrainz-embedded-tag" }

// Order is OrderEmbeddedTag.
func (MBIDIdentifier) Order() int { return OrderEmbeddedTag }

// Identify prefers the release group, the work-level id (ADR-7); edition, recording and artist ids are evidence the caller reads from ReadMBIDs.
func (m MBIDIdentifier) Identify(ctx context.Context, file model.FileRef) ([]model.Identification, error) {
	tags, err := m.tags.TagsFor(ctx, file)
	if err != nil {
		return nil, fmt.Errorf("music: read tags for %s: %w", file.RelPath, err)
	}

	mbids := ReadMBIDs(tags)
	if mbids.Empty() {
		// Not an error: a file with no MusicBrainz identity is exactly what the
		// later, more expensive strategies exist for.
		return nil, nil
	}

	provider, external, confidence := workIdentity(mbids)
	if external == "" {
		// Artist ids alone say who, never which album. That is evidence for a
		// later strategy, not an identity.
		return nil, nil
	}

	return []model.Identification{{
		Strategy:   StrategyEmbeddedTag,
		ExternalID: &model.ExternalID{Provider: provider, ExternalID: external, Confidence: 1.0},
		Precedence: model.PrecedenceAsserted,
		Confidence: confidence,
		Evidence:   evidenceFor(mbids),
	}}, nil
}

// workIdentity picks which MBID answers "what work is this", in the order of how
// directly each one says so.
func workIdentity(mbids MBIDs) (provider, external string, confidence float64) {
	switch {
	case mbids.ReleaseGroup != "":
		return ProviderReleaseGroup, mbids.ReleaseGroup, confidenceReleaseGroup
	case mbids.Release != "":
		return ProviderRelease, mbids.Release, confidenceFromRelease
	case mbids.Recording != "":
		return ProviderRecording, mbids.Recording, confidenceFromRecording
	}
	return "", "", 0
}

// evidenceFor is structured, never a formatted sentence (ADR-10), so F1's "why?" can
// render it and a translation never touches this file.
func evidenceFor(mbids MBIDs) []model.MatchEvidence {
	var evidence []model.MatchEvidence
	add := func(tag, value string) {
		if value != "" {
			evidence = append(evidence, model.MatchEvidence{
				Kind: "embedded_tag", Detail: tag + "=" + value,
			})
		}
	}
	add("MUSICBRAINZ_RELEASEGROUPID", mbids.ReleaseGroup)
	add("MUSICBRAINZ_ALBUMID", mbids.Release)
	add("MUSICBRAINZ_TRACKID", mbids.Recording)
	for _, artist := range mbids.AlbumArtists {
		add("MUSICBRAINZ_ALBUMARTISTID", artist)
	}
	for _, artist := range mbids.Artists {
		add("MUSICBRAINZ_ARTISTID", artist)
	}
	return evidence
}

// BatchTags is a TagSource over tags already read for a batch of files, which is how
// a scan keeps one ffprobe invocation per file instead of one per chain run.
type BatchTags struct {
	byPath map[string]mediatool.Tags
	// measured holds what the probe measured of each file whose audio it read, for judging a file before it is placed.
	measured map[string]mediatool.Measured
}

// NewBatchTags builds one from a probed batch, keyed by the path each was asked for.
func NewBatchTags(probes []mediatool.Probe) *BatchTags {
	byPath := make(map[string]mediatool.Tags, len(probes))
	measured := make(map[string]mediatool.Measured, len(probes))
	for _, probe := range probes {
		// A file that failed to probe carries no tags, and is absent rather than
		// present-and-empty so TagsFor can say which it was.
		if probe.Err == nil {
			byPath[probe.Path] = probe.Tags
			if probe.Measured.AudioCodec != "" {
				measured[probe.Path] = probe.Measured
			}
		}
	}
	return &BatchTags{byPath: byPath, measured: measured}
}

// PathOf is how a FileRef becomes the absolute path the batch was probed under.
// library.db stores a root folder id and a relative path; the roots are settings.db
// policy (ADR-25), so the caller supplies the mapping.
type PathOf func(file model.FileRef) (string, bool)

// Resolved pairs a batch of tags with the path mapping needed to look one up.
type Resolved struct {
	Tags *BatchTags
	Path PathOf
	// LossyOrigin holds, by file path in the unit, the measured slices of each lossless file made from a lossy one.
	LossyOrigin map[string][]model.BandLevel
}

// rootFolderIDLabel renders an optional root folder id for an error message --
// nil is the import-inspection case (ADR-48), not a bug, so it gets a label
// rather than printing a pointer address.
func rootFolderIDLabel(id *int64) string {
	if id == nil {
		return "<none>"
	}
	return strconv.FormatInt(*id, 10)
}

// TagsFor returns the tags read for this file in the batch.
func (r Resolved) TagsFor(_ context.Context, file model.FileRef) (mediatool.Tags, error) {
	path, ok := r.Path(file)
	if !ok {
		return nil, fmt.Errorf("music: no path for root folder %s and %q",
			rootFolderIDLabel(file.RootFolderID), file.RelPath)
	}
	tags, ok := r.Tags.byPath[path]
	if !ok {
		return nil, fmt.Errorf("music: %s was not in the probed batch", path)
	}
	return tags, nil
}

// MeasuredFor is what the probe measured of a file's audio; ok is false when it read none.
func (r Resolved) MeasuredFor(file model.FileRef) (mediatool.Measured, bool) {
	path, ok := r.Path(file)
	if !ok || r.Tags == nil {
		return mediatool.Measured{}, false
	}
	measured, ok := r.Tags.measured[path]
	return measured, ok
}
