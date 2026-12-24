package tv

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/metadata/tmdb"
	"github.com/makearr/Solarr/internal/metadata/wikidata"
	"github.com/makearr/Solarr/internal/platform/httpx"
)

// BridgeJobType is the registered type of the sweep that recognises one human across libraries.
const BridgeJobType = jobs.Type("people.bridge")

// BridgeActionKey deduplicates the sweep: one at a time (Invariant 16).
const BridgeActionKey = "people.bridge"

// BridgeDefinition declares the sweep: background metadata work, retried on transient failure.
var BridgeDefinition = jobs.Definition{
	Name: "Matching people across libraries",
	Type: BridgeJobType, Pool: jobs.PoolMetadata, Mutating: true, MaxAttempts: 3,
}

// bridgeArtistsPerRun bounds the artist side; Wikidata takes a hundred ids a query.
const bridgeArtistsPerRun = 1000

// bridgePerRun bounds one sweep; the shared TMDB bucket paces it, so a larger batch takes longer, never bursts.
const bridgePerRun = 300

// BridgeSource is the TMDB client as the bridge needs it.
type BridgeSource interface {
	Configured() bool
	Person(ctx context.Context, id int64) (tmdb.Person, error)
}

// ArtistIDSource is Wikidata as the bridge asks it: the MusicBrainz artist each item is, and the TMDB person each
// artist is, where it says.
type ArtistIDSource interface {
	MusicBrainzArtists(ctx context.Context, qids []string) (map[string]string, error)
	ArtistPeople(ctx context.Context, artistIDs []string) (map[string]wikidata.ArtistItem, error)
}

// BridgeConfig is what a BridgeJob needs; Logger and Wikidata are optional (without it only people whose music side
// already carries the same item are merged).
type BridgeConfig struct {
	People   library.People
	Source   BridgeSource
	Wikidata ArtistIDSource
	Logger   *slog.Logger
}

// BridgeJob learns the Wikidata item of TV people who share a name with a music artist; the item is what merges them
// into one person (ADR-8), and a name alone never does.
type BridgeJob struct {
	config BridgeConfig
	logger *slog.Logger
}

// NewBridgeJob builds the handler.
func NewBridgeJob(config BridgeConfig) *BridgeJob {
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &BridgeJob{config: config, logger: logger}
}

// Run asks TMDB about the next candidates; one failing never stops the others.
func (j *BridgeJob) Run(ctx context.Context, _ jobs.Job) error {
	if j.config.Source == nil || !j.config.Source.Configured() {
		return nil
	}
	candidates, err := j.config.People.BridgeCandidates(ctx, bridgePerRun)
	if err != nil {
		return err
	}
	linked, merged := 0, 0
	learned := map[string]int64{}
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return jobs.Retryablef("people.bridge.context", string(BridgeJobType), err)
		}
		id, ok := ParseID(candidate.TMDBID)
		if !ok {
			continue
		}
		person, err := j.config.Source.Person(ctx, id)
		if errors.Is(err, httpx.ErrCircuitOpen) {
			j.logger.WarnContext(ctx, "bridge: tmdb is out of reach, the other people wait for the next sweep", slog.Any("error", err))
			break
		}
		// A person TMDB no longer has is settled like one without an item, or it would hold its place in every sweep.
		if err != nil && !errors.Is(err, tmdb.ErrNotFound) {
			j.logger.WarnContext(ctx, "bridge: tmdb person not read", slog.Int64("tmdb", id), slog.Any("error", err))
			continue
		}
		if person.ExternalIDs.Wikidata == "" {
			if err := j.config.People.RuleOutWikidata(ctx, candidate.PersonID, strconv.FormatInt(id, 10)); err != nil {
				j.logger.WarnContext(ctx, "bridge: could not record", slog.Int64("person_id", candidate.PersonID), slog.Any("error", err))
			}
			continue
		}
		survivor, err := j.config.People.LinkWikidata(ctx, candidate.PersonID, person.ExternalIDs.Wikidata)
		if err != nil {
			j.logger.WarnContext(ctx, "bridge: wikidata not linked", slog.Int64("person_id", candidate.PersonID), slog.Any("error", err))
			continue
		}
		linked++
		if survivor != candidate.PersonID {
			merged++
		} else {
			learned[strings.ToUpper(person.ExternalIDs.Wikidata)] = candidate.PersonID
		}
	}
	already, next, err := j.config.People.BridgeLinked(ctx, bridgePerRun)
	if err != nil {
		j.logger.WarnContext(ctx, "bridge: linked people not listed", slog.Any("error", err))
	}
	for id, qid := range already {
		learned[qid] = id
	}
	joined, answered := j.mergeIntoArtists(ctx, learned)
	merged += joined
	if answered && len(already) > 0 {
		if err := j.config.People.MarkLinkedAsked(ctx, next); err != nil {
			return err
		}
	}
	merged += j.askArtists(ctx)
	j.logger.Info("people bridge sweep finished", slog.Int("asked", len(candidates)), slog.Int("linked", linked), slog.Int("merged", merged))
	return nil
}

// mergeIntoArtists asks Wikidata which of the items just learned are music artists the library already holds, and
// links the item to that artist, which merges the two (the artist survives). answered: Wikidata was asked and replied.
func (j *BridgeJob) mergeIntoArtists(ctx context.Context, learned map[string]int64) (merged int, answered bool) {
	if j.config.Wikidata == nil || len(learned) == 0 {
		return 0, false
	}
	qids := make([]string, 0, len(learned))
	for qid := range learned {
		qids = append(qids, qid)
	}
	artists, err := j.config.Wikidata.MusicBrainzArtists(ctx, qids)
	if err != nil {
		j.logger.WarnContext(ctx, "bridge: wikidata artist ids not read", slog.Any("error", err))
		return 0, false
	}
	for qid, mbid := range artists {
		artist, found, err := j.config.People.FindByExternalID(ctx, "musicbrainz:artist", mbid)
		if err != nil || !found || artist == learned[qid] {
			continue
		}
		if survivor, err := j.config.People.LinkWikidata(ctx, artist, qid); err == nil && survivor == artist {
			merged++
		}
	}
	return merged, true
}

// askArtists asks from the artist's side, for a person whose TMDB page names no item: Wikidata's item of the artist
// may name the person.
func (j *BridgeJob) askArtists(ctx context.Context) int {
	if j.config.Wikidata == nil {
		return 0
	}
	ids, next, err := j.config.People.BridgeArtists(ctx, bridgeArtistsPerRun)
	if err != nil || len(ids) == 0 {
		if err != nil {
			j.logger.WarnContext(ctx, "bridge: artists not listed", slog.Any("error", err))
		}
		return 0
	}
	items, err := j.config.Wikidata.ArtistPeople(ctx, ids)
	if err != nil {
		j.logger.WarnContext(ctx, "bridge: wikidata artist people not read", slog.Any("error", err))
	} else if err := j.config.People.MarkArtistsAsked(ctx, next); err != nil {
		j.logger.WarnContext(ctx, "bridge: asked artists not recorded", slog.Any("error", err))
	}
	merged := 0
	for mbid, item := range items {
		artist, held, err := j.config.People.FindByExternalID(ctx, "musicbrainz:artist", mbid)
		if err != nil || !held {
			continue
		}
		person, held, err := j.config.People.FindByExternalID(ctx, "tmdb", item.TMDBPerson)
		if err != nil || !held || person == artist {
			continue
		}
		// The artist takes the item first, so linking it to the person folds the person into the artist.
		if survivor, err := j.config.People.LinkWikidata(ctx, artist, item.QID); err != nil || survivor != artist {
			continue
		}
		if survivor, err := j.config.People.LinkWikidata(ctx, person, item.QID); err == nil && survivor == artist {
			merged++
		}
	}
	return merged
}

// EnqueueBridge submits one bridge sweep, deduplicated by BridgeActionKey.
func EnqueueBridge(ctx context.Context, queue *jobs.Queue) (jobs.EnqueueResult, error) {
	return queue.Enqueue(ctx, jobs.Request{Type: BridgeJobType, ActionKey: BridgeActionKey, Priority: jobs.PriorityLow})
}
