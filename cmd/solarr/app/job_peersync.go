package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/makearr/Solarr/cmd/solarr/adapters/workcatalog"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/service/federation"
)

const peerSyncJobType = jobs.Type("federation.sync")

const peerSyncScheduleCron = "17 * * * *"

var peerSyncDefinition = jobs.Definition{Name: "Syncing with paired instances", Type: peerSyncJobType, Pool: jobs.PoolHousekeeping, MaxAttempts: 1}

const (
	// fullPassEvery is how often a pair is read from the start again, catching what a failed or missed change left out.
	fullPassEvery = 7 * 24 * time.Hour
	syncPage      = 200
	removalsKept  = 90 * 24 * time.Hour
)

// syncRemote is what a pass asks the other instance.
type syncRemote interface {
	Changes(ctx context.Context, libraryID, after int64) ([]instancelink.ChangedWork, error)
	Works(ctx context.Context, libraryID int64, ids []int64) ([]instancelink.Work, error)
	Followed(ctx context.Context, libraryID int64) ([]instancelink.Followed, error)
	Removals(ctx context.Context, libraryID, after int64) ([]instancelink.Removal, error)
}

// peerSync is one pass over one linked pair of libraries. It only ever changes this instance.
type peerSync struct {
	store     library.Peers
	remote    syncRemote
	link      settings.PeerLibrary
	mediaType string
	// add adds a work or, with a kind, a person to the library; 0 is no work.
	add func(ctx context.Context, kind, provider, externalID string, monitored bool) (int64, error)
	// sources are the library's metadata providers in order; personKind is empty where the type follows no people.
	sources    []string
	personKind string
	// remove takes a work and its files out through the recycle bin, as a person would.
	remove func(ctx context.Context, workID int64) error
	// took runs for each work added or changed here.
	took   func(ctx context.Context, items []int64)
	logger *slog.Logger
	now    int64
}

// run reads the pair from after, handing each finished page's place to moved.
func (s peerSync) run(ctx context.Context, after int64, moved func(int64) error) (federation.SyncCounts, error) {
	var counts federation.SyncCounts
	for {
		changed, err := s.remote.Changes(ctx, s.link.PeerCategoryID, after)
		if err != nil || len(changed) == 0 {
			return counts, err
		}
		changed = changed[:min(len(changed), syncPage)]
		ids := make([]int64, len(changed))
		seqs := map[int64]int64{}
		for at, one := range changed {
			ids[at], seqs[one.ID] = one.ID, one.Seq
		}
		works, err := s.remote.Works(ctx, s.link.PeerCategoryID, ids)
		if err != nil {
			return counts, err
		}
		for _, work := range works {
			if err := s.work(ctx, work, seqs[work.ID], &counts); err != nil {
				return counts, err
			}
		}
		next := changed[len(changed)-1].Seq
		// A peer whose answer does not move on would be asked forever.
		if next <= after {
			return counts, nil
		}
		after = next
		if err := moved(after); err != nil {
			return counts, err
		}
	}
}

// work takes over one work; an error stops the pass, so the page is read again.
func (s peerSync) work(ctx context.Context, work instancelink.Work, seq int64, counts *federation.SyncCounts) error {
	if work.MediaType != s.mediaType {
		return nil
	}
	all, held, err := s.store.LocalWorks(ctx, s.mediaType, work.ExternalIDs, s.link.CategoryID)
	if err != nil {
		return err
	}
	before, seen, err := s.store.PeerWork(ctx, s.link.PeerID, work.ID)
	if err != nil {
		return err
	}
	removed, err := s.store.RemovedByPerson(ctx, s.link.CategoryID, work.ExternalIDs)
	if err != nil {
		return err
	}
	link := library.PeerWorkLink{TheirSeq: seq, TheirMonitored: work.Monitored}
	var workID int64
	switch federation.PlanWork(federation.Local{Held: held, Seen: seen, Declined: before.Declined || removed, HasIDs: len(work.ExternalIDs) > 0}) {
	case federation.SyncNoIDs:
		counts.NoIDs++
		return nil
	case federation.SyncAmbiguous:
		counts.Ambiguous++
		return nil
	case federation.SyncDeclined:
		counts.Declined++
		link.Declined = true
		return s.store.SetPeerWork(ctx, s.link.PeerID, work.ID, link, s.now)
	case federation.SyncUpdate:
		workID = held[0]
		// Only a change to monitored over there turns it on here, so switching it off here lasts.
		if err := s.merge(ctx, workID, work, work.Monitored && !before.TheirMonitored); err != nil {
			return err
		}
		counts.Updated++
	case federation.SyncAdd:
		provider := s.provider(work.ExternalIDs)
		if provider == "" {
			counts.NoIDs++
			return nil
		}
		workID, err = s.add(ctx, "", provider, work.ExternalIDs[provider], work.Monitored)
		if errors.Is(err, apiserver.ErrSeriesSourceUnavailable) {
			return err
		}
		if err != nil || workID == 0 {
			counts.Failed++
			s.logger.WarnContext(ctx, "a work of a paired instance was not added", slog.String("title", work.Title), slog.Int("known_already", len(all)), slog.Any("error", err))
			return nil
		}
		if err := s.merge(ctx, workID, work, false); err != nil {
			return err
		}
		counts.Added++
	}
	link.WorkID = workID
	if err := s.store.SetPeerWork(ctx, s.link.PeerID, work.ID, link, s.now); err != nil {
		return err
	}
	if s.took != nil {
		items, err := s.store.ItemsOfWork(ctx, workID, s.link.CategoryID)
		if err != nil {
			return err
		}
		s.took(ctx, items)
	}
	return nil
}

func (s peerSync) merge(ctx context.Context, workID int64, work instancelink.Work, monitor bool) error {
	fields := make([]library.SharedField, len(work.Fields))
	for at, field := range work.Fields {
		fields[at] = library.SharedField{Field: field.Field, Provider: field.Provider, Value: field.Value, FetchedAt: field.FetchedAt}
	}
	return s.store.Merge(ctx, workID, s.link.CategoryID, fields, work.Tags, monitor)
}

// provider is the library's first metadata source that knows the thing.
func (s peerSync) provider(externalIDs map[string]string) string {
	for _, source := range s.sources {
		if externalIDs[source] != "" {
			return source
		}
	}
	return ""
}

// follow takes over the people the other side follows, each once: an unfollow here stays.
func (s peerSync) follow(ctx context.Context) error {
	if s.personKind == "" {
		return nil
	}
	people, err := s.remote.Followed(ctx, s.link.PeerCategoryID)
	if err != nil {
		return err
	}
	here, err := s.store.Followed(ctx, s.link.CategoryID)
	if err != nil {
		return err
	}
	for _, person := range people {
		took, err := s.store.TookFollowed(ctx, s.link.PeerID, s.link.CategoryID, person.ExternalIDs)
		if err != nil {
			return err
		}
		if took {
			continue
		}
		followed := slices.ContainsFunc(here, func(ours map[string]string) bool {
			return slices.ContainsFunc(slices.Collect(maps.Keys(ours)), func(provider string) bool { return person.ExternalIDs[provider] == ours[provider] })
		})
		if !followed {
			provider := s.provider(person.ExternalIDs)
			if provider == "" {
				continue
			}
			if _, err := s.add(ctx, s.personKind, provider, person.ExternalIDs[provider], true); err != nil {
				s.logger.WarnContext(ctx, "a person a paired instance follows was not followed", slog.Any("error", err))
				continue
			}
		}
		if err := s.store.SetTookFollowed(ctx, s.link.PeerID, s.link.CategoryID, person.ExternalIDs); err != nil {
			return err
		}
	}
	return nil
}

// removals reads the peer's removals from after and applies them where the pair says so; otherwise they are only read,
// so switching it on later takes nothing that happened before.
func (s peerSync) removals(ctx context.Context, after int64, apply bool, counts *federation.SyncCounts) (int64, error) {
	for {
		page, err := s.remote.Removals(ctx, s.link.PeerCategoryID, after)
		if err != nil || len(page) == 0 {
			return after, err
		}
		for _, removal := range page {
			if apply {
				if err := s.removal(ctx, removal, counts); err != nil {
					return after, err
				}
			}
			if removal.Seq <= after {
				return after, nil
			}
			after = removal.Seq
		}
	}
}

func (s peerSync) removal(ctx context.Context, removal instancelink.Removal, counts *federation.SyncCounts) error {
	_, held, err := s.store.LocalWorks(ctx, s.mediaType, removal.ExternalIDs, s.link.CategoryID)
	if err != nil || len(held) != 1 {
		return err
	}
	may, err := s.store.Removable(ctx, s.link.PeerID, held[0], s.link.CategoryID)
	if err != nil || !may {
		return err
	}
	if err := s.store.Follow(ctx, s.link.PeerID, held[0], func() error { return s.remove(ctx, held[0]) }); err != nil {
		return err
	}
	counts.Removed++
	return nil
}

// parseCursor reads "place:time of the last full pass:place in the removals"; anything else starts over.
func parseCursor(cursor string) (after, full, gone int64) {
	places := []*int64{&after, &full, &gone}
	for at, part := range strings.Split(cursor, ":") {
		number, err := strconv.ParseInt(part, 10, 64)
		if err != nil || at >= len(places) {
			return 0, 0, 0
		}
		*places[at] = number
	}
	return after, full, gone
}

func pulls(link settings.PeerLibrary) bool { return link.Direction.Pulls() }

type peerSyncJob struct{ p *process }

// duePairs is the linked pairs a pass reads; none while this instance takes no changes from others.
func duePairs(acceptsChanges bool, links []settings.PeerLibrary) []settings.PeerLibrary {
	if !acceptsChanges {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(links), func(link settings.PeerLibrary) bool { return !pulls(link) })
}

// Run passes over every pair that pulls, unless this instance takes no changes from others.
func (j peerSyncJob) Run(ctx context.Context, _ jobs.Job) error {
	p := j.p
	var failed []error
	snapshot := p.cache.Snapshot()
	if err := library.NewPeers(p.library).PruneRemovals(ctx, clock.NewSystem().Now().Add(-removalsKept).Unix()); err != nil {
		failed = append(failed, err)
	}
	for _, link := range duePairs(snapshot.AcceptChanges(), snapshot.PeerLibraries()) {
		peer, found := snapshot.Peer(link.PeerID)
		category, known := snapshot.Category(link.CategoryID)
		if !found || !known || peer.State != settings.PeerActive || !p.federation.Online(peer.ID) {
			continue
		}
		if err := p.syncPair(ctx, peer, link, category); err != nil {
			failed = append(failed, fmt.Errorf("federation: sync %s with %s: %w", category.Name, peer.Name, err))
		}
	}
	return errors.Join(failed...)
}

func (p *process) syncPair(ctx context.Context, peer settings.Peer, link settings.PeerLibrary, category settings.Category) error {
	owner, _, _, err := p.cache.InboundKey(ctx, peer.InboundKeyID)
	if err != nil {
		return err
	}
	adder := p.workAdding()
	remover := webhookWorksMonitor{WorksMonitor: p.worksMonitor(), p: p}
	now := clock.NewSystem().Now()
	pass := peerSync{
		store: library.NewPeers(p.library), link: link, mediaType: category.MediaType, logger: p.logger, now: now.Unix(),
		remote:  peerRemote{p: p, peerID: peer.ID},
		sources: p.cache.Snapshot().MetadataSourcesFor(category),
		remove: func(ctx context.Context, workID int64) error {
			_, err := remover.RemoveWork(ctx, workID, true, false)
			return err
		},
		add: func(ctx context.Context, kind, provider, externalID string, monitored bool) (int64, error) {
			result, err := adder.Add(ctx, apiserver.AddWorkRequest{CategoryID: category.ID, UserID: owner, Kind: kind, Provider: provider, ExternalID: externalID, Monitored: monitored})
			return result.WorkID, err
		},
	}
	// Only a type that adds people by a kind of its own has followed people to take over.
	if kinds := (workcatalog.MediaTypes{Registry: p.media}).AddKinds(category.MediaType); len(kinds) > 1 {
		pass.personKind = kinds[1].Key
	}
	if link.Files == settings.PeerFilesAll {
		hunt := peerHunt{p: p}
		pass.took = func(ctx context.Context, items []int64) {
			for _, item := range items {
				// Not waited on as a hunt would: a file that cannot be had is left to the next pass.
				if _, err := hunt.Ask(ctx, item); err != nil {
					p.logger.WarnContext(ctx, "ask paired instances for a synced file", slog.Any("error", err))
				}
			}
		}
	}
	after, full, gone := parseCursor(link.Cursor)
	stored := after
	keep := func() error { return p.cache.SetPeerCursor(ctx, link, fmt.Sprintf("%d:%d:%d", stored, full, gone)) }
	// Removals first: a work removed and added again there is then added again here.
	var removed federation.SyncCounts
	gone, err = pass.removals(ctx, gone, link.SyncRemovals, &removed)
	if kept := keep(); err == nil {
		err = kept
	}
	if err != nil {
		return err
	}
	if now.Sub(time.Unix(full, 0)) >= fullPassEvery {
		after, full = 0, now.Unix()
	}
	counts, err := pass.run(ctx, after, func(place int64) error {
		stored = place
		return keep()
	})
	counts.At, counts.Removed = now, removed.Removed
	p.federation.Synced(federation.Pair{PeerID: link.PeerID, CategoryID: link.CategoryID, PeerCategoryID: link.PeerCategoryID}, counts)
	if err != nil {
		return err
	}
	return pass.follow(ctx)
}

// peerRemote asks a peer by whichever way reaches it.
type peerRemote struct {
	p      *process
	peerID int64
}

func (r peerRemote) Changes(ctx context.Context, libraryID, after int64) (changed []instancelink.ChangedWork, err error) {
	err = r.p.federation.Call(ctx, r.peerID, func(ctx context.Context, remote federation.Remote) error {
		changed, err = remote.Changes(ctx, libraryID, after)
		return err
	})
	return changed, err
}

func (r peerRemote) Works(ctx context.Context, libraryID int64, ids []int64) (works []instancelink.Work, err error) {
	err = r.p.federation.Call(ctx, r.peerID, func(ctx context.Context, remote federation.Remote) error {
		works, err = remote.Works(ctx, libraryID, ids)
		return err
	})
	return works, err
}

func (r peerRemote) Removals(ctx context.Context, libraryID, after int64) (removals []instancelink.Removal, err error) {
	err = r.p.federation.Call(ctx, r.peerID, func(ctx context.Context, remote federation.Remote) error {
		removals, err = remote.Removals(ctx, libraryID, after)
		return err
	})
	return removals, err
}

func (r peerRemote) Followed(ctx context.Context, libraryID int64) (people []instancelink.Followed, err error) {
	err = r.p.federation.Call(ctx, r.peerID, func(ctx context.Context, remote federation.Remote) error {
		people, err = remote.Followed(ctx, libraryID)
		return err
	})
	return people, err
}

// peerNotices remembers how far each serving pair's peer has been told of changes.
type peerNotices struct {
	mu   sync.Mutex
	told map[federation.Pair]int64
}

// tellPeers hints to the peers of serving pairs that something changed; their own schedule covers a lost hint.
func (p *process) tellPeers(ctx context.Context) {
	snapshot := p.cache.Snapshot()
	store := library.NewPeers(p.library)
	for _, link := range snapshot.PeerLibraries() {
		peer, found := snapshot.Peer(link.PeerID)
		if !found || !link.Direction.Serves() || peer.State != settings.PeerActive || !peer.AcceptsChanges || !p.federation.Online(peer.ID) {
			continue
		}
		newest, err := store.Newest(ctx, link.CategoryID)
		if err != nil {
			p.logger.WarnContext(ctx, "look for changes to tell of", slog.Any("error", err))
			return
		}
		pair := federation.Pair{PeerID: link.PeerID, CategoryID: link.CategoryID, PeerCategoryID: link.PeerCategoryID}
		p.peerNotices.mu.Lock()
		told := p.peerNotices.told[pair]
		p.peerNotices.mu.Unlock()
		if newest <= told {
			continue
		}
		if err := p.federation.Call(ctx, peer.ID, func(ctx context.Context, remote federation.Remote) error { return remote.Notify(ctx, link.CategoryID) }); err != nil {
			continue
		}
		p.peerNotices.mu.Lock()
		if p.peerNotices.told == nil {
			p.peerNotices.told = map[federation.Pair]int64{}
		}
		p.peerNotices.told[pair] = newest
		p.peerNotices.mu.Unlock()
	}
}

// enqueuePeerSync asks for one pass, only where some libraries are linked.
func (p *process) enqueuePeerSync(ctx context.Context) (jobs.EnqueueResult, error) {
	if len(p.cache.Snapshot().PeerLibraries()) == 0 {
		return jobs.EnqueueResult{}, nil
	}
	return p.queue.Enqueue(ctx, jobs.Request{Type: peerSyncJobType, ActionKey: "federation:sync", Priority: jobs.PriorityNormal})
}
