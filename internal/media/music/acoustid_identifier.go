package music

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/makearr/Solarr/internal/identify/model"
	"github.com/makearr/Solarr/internal/metadata/acoustid"
	"github.com/makearr/Solarr/internal/platform/mediatool"
)

// OrderFingerprint puts this last in the chain (ADR-24: cheaper, more reliable
// strategies first). Fingerprinting decodes audio and then makes a network
// call, so it only ever runs for a file nothing else could name.
const OrderFingerprint = 80

// Fingerprinter produces a Chromaprint for a file. mediatool.Tool satisfies it;
// narrowed to an interface so a test does not need fpcalc on PATH.
type Fingerprinter interface {
	Fingerprint(ctx context.Context, paths []string) ([]mediatool.Fingerprint, error)
}

// AcoustIDLookup is the acoustid client, narrowed the same way.
type AcoustIDLookup interface {
	Enabled() bool
	Lookup(ctx context.Context, fingerprint string, duration time.Duration) ([]acoustid.Match, error)
}

// AcoustIDIdentifier is ADR-29's fingerprint rung (D12): it names candidate release groups and leaves resolution to the ordered metadata sources.
type AcoustIDIdentifier struct {
	fingerprints Fingerprinter
	lookup       AcoustIDLookup
	absolute     func(relPath string) string
}

// AcoustIDIdentifierConfig is what it needs. Absolute resolves a FileRef's own
// relative path against its root, the same way the other rungs' callers do.
type AcoustIDIdentifierConfig struct {
	Fingerprints Fingerprinter
	Lookup       AcoustIDLookup
	Absolute     func(relPath string) string
}

// NewAcoustIDIdentifier builds it.
func NewAcoustIDIdentifier(config AcoustIDIdentifierConfig) AcoustIDIdentifier {
	return AcoustIDIdentifier{
		fingerprints: config.Fingerprints, lookup: config.Lookup, absolute: config.Absolute,
	}
}

// Name identifies the strategy in a Decision.
func (AcoustIDIdentifier) Name() string { return "acoustid" }

// Order is OrderFingerprint.
func (AcoustIDIdentifier) Order() int { return OrderFingerprint }

// Identify fingerprints the file; with no key the rung is disabled, not broken, so the file is identified normally once a key appears (D12).
func (a AcoustIDIdentifier) Identify(ctx context.Context, f model.FileRef) ([]model.Identification, error) {
	if a.lookup == nil || !a.lookup.Enabled() {
		return nil, nil
	}

	prints, err := a.fingerprints.Fingerprint(ctx, []string{a.pathOf(f)})
	if err != nil {
		return nil, fmt.Errorf("music: fingerprint %s: %w", f.RelPath, err)
	}
	if len(prints) == 0 || prints[0].Err != nil || prints[0].Chromaprint == "" {
		// A file that cannot be fingerprinted is not an identification failure
		// worth stopping the chain for: it simply has no answer from this rung,
		// the same reasoning SearchIdentifier's own swallowed search failure has.
		return nil, nil //nolint:nilerr
	}

	matches, err := a.lookup.Lookup(ctx, prints[0].Chromaprint, prints[0].Duration)
	return a.identified(f, matches, err)
}

func (a AcoustIDIdentifier) pathOf(f model.FileRef) string {
	if a.absolute != nil {
		return a.absolute(f.RelPath)
	}
	return f.RelPath
}

// Batch asks about a unit's files together, so the per-file calls that follow make no request of their own.
func (a AcoustIDIdentifier) Batch(ctx context.Context, files []model.FileRef) model.Identifier {
	if a.lookup == nil || !a.lookup.Enabled() {
		return a
	}
	paths := make([]string, len(files))
	for index, f := range files {
		paths[index] = a.pathOf(f)
	}
	prints, err := a.fingerprints.Fingerprint(ctx, paths)
	if err != nil || len(prints) != len(files) {
		return a
	}
	answered := batchedAcoustID{AcoustIDIdentifier: a, answers: map[string]acoustid.Answer{}}
	for index, answer := range lookupAll(ctx, a.lookup, prints) {
		answered.answers[files[index].RelPath] = answer
	}
	return answered
}

// batchedAcoustID is the rung with its files' answers already fetched.
type batchedAcoustID struct {
	AcoustIDIdentifier
	answers map[string]acoustid.Answer
}

func (b batchedAcoustID) Identify(_ context.Context, f model.FileRef) ([]model.Identification, error) {
	answer := b.answers[f.RelPath]
	return b.identified(f, answer.Matches, answer.Err)
}

// identified is a lookup's answer for a file as the chain reads it.
func (a AcoustIDIdentifier) identified(f model.FileRef, matches []acoustid.Match, err error) ([]model.Identification, error) {
	if err != nil {
		if errors.Is(err, acoustid.ErrNoKey) {
			// The key was cleared between Enabled() and here: the rung is off,
			// not broken, so it answers nothing like any other disabled run.
			return nil, nil //nolint:nilerr
		}
		return nil, fmt.Errorf("music: acoustid lookup %s: %w", f.RelPath, err)
	}

	var found []model.Identification
	for _, match := range matches {
		for _, group := range match.ReleaseGroupMBIDs {
			found = append(found, model.Identification{
				Strategy: a.Name(),
				// AcoustID's score is the confidence, never 1.0 like an embedded MBID, because this is a guess (ADR-24).
				Precedence: model.PrecedenceSearched,
				Confidence: match.Score,
				ExternalID: &model.ExternalID{
					Provider: ProviderReleaseGroup, ExternalID: group, Confidence: match.Score,
				},
			})
		}
	}
	return found, nil
}

// batchLookup is the AcoustID client's lookup of several fingerprints in one request.
type batchLookup interface {
	LookupMany(ctx context.Context, queries []acoustid.Query, releases bool) []acoustid.Answer
}

// lookupAll answers each file's fingerprint in its place, several to a request where the client can; a file without a
// fingerprint answers nothing.
func lookupAll(ctx context.Context, lookup AcoustIDLookup, prints []mediatool.Fingerprint) []acoustid.Answer {
	answers := make([]acoustid.Answer, len(prints))
	var queries []acoustid.Query
	var at []int
	for index, print := range prints {
		if print.Err == nil && print.Chromaprint != "" {
			queries, at = append(queries, acoustid.Query{Fingerprint: print.Chromaprint, Duration: print.Duration}), append(at, index)
		}
	}
	if batch, able := lookup.(batchLookup); able {
		for position, answer := range batch.LookupMany(ctx, queries, false) {
			answers[at[position]] = answer
		}
		return answers
	}
	for position, query := range queries {
		answers[at[position]].Matches, answers[at[position]].Err = lookup.Lookup(ctx, query.Fingerprint, query.Duration)
	}
	return answers
}
