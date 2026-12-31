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

	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/api/authz"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/scanning/scan"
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
	// removalFloor works may always follow in one wave; past it the scan's mass-vanish share of the library decides.
	removalFloor int64 = 10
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
	// sources are the library's metadata providers in order; addIDs says which stored ids an add takes, per kind.
	sources []string
	addIDs  map[string][]media.AddID
	// workKind is the add kind of works; personKind is empty where the type follows no people.
	workKind   string
	personKind string
	// remove takes a work and its files out through the recycle bin, as a person would.
	remove func(ctx context.Context, workID int64) error
	// monitorParts is the monitor write path of a work's parts.
	monitorParts func(ctx context.Context, workID int64, partIDs []int64, monitored bool) error
	// passed is told what the pass has done after each page.
	passed func(federation.SyncCounts)
	// took runs for each work added or changed here.
	took func(ctx context.Context, items []int64)
	// sentOnly takes files only for the works the peer asks to be fetched; sent are those of the page being read.
	sentOnly bool
	sent     map[int64]bool
	logger   *slog.Logger
	now      int64
}

// run reads the pair from after, handing each finished page's place to moved.
func (s peerSync) run(ctx context.Context, after int64, moved func(int64) error) (federation.SyncCounts, error) {
	var counts federation.SyncCounts
	// A pass from the start reads everything again, none of which is new.
	incremental := after > 0
	for {
		changed, err := s.remote.Changes(ctx, s.link.PeerCategoryID, after)
		if err != nil || len(changed) == 0 {
			return counts, err
		}
		changed = changed[:min(len(changed), syncPage)]
		ids := make([]int64, len(changed))
		seqs := map[int64]int64{}
		s.sent = map[int64]bool{}
		for at, one := range changed {
			ids[at], seqs[one.ID] = one.ID, one.Seq
			s.sent[one.ID] = one.Send && incremental
		}
		works, err := s.remote.Works(ctx, s.link.PeerCategoryID, ids)
		if err != nil {
			return counts, err
		}
		for _, work := range works {
			if err := s.work(ctx, work, seqs[work.ID], false, &counts); err != nil {
				return counts, err
			}
		}
		next := changed[len(changed)-1].Seq
		// A peer whose answer does not move on would be asked forever.
		if next <= after {
			return counts, nil
		}
		after = next
		if s.passed != nil {
			s.passed(counts)
		}
		if err := moved(after); err != nil {
			return counts, err
		}
	}
}

// askAgainPage is how many lacking items one pass asks the peer about again.
const askAgainPage = 200

// askAgain goes round the items the peer had nothing for when last asked: nothing may change there once it has the file.
func (s peerSync) askAgain(ctx context.Context, after int64) (int64, error) {
	if s.took == nil || s.sentOnly {
		return 0, nil
	}
	items, err := s.store.ItemsToAskAgain(ctx, s.link.PeerID, s.link.CategoryID, after, askAgainPage)
	if err != nil || len(items) == 0 {
		return 0, err
	}
	s.took(ctx, items)
	if len(items) < askAgainPage {
		return 0, nil
	}
	return items[len(items)-1], nil
}

// again takes over the titles a person asked for after removing them here; one the peer no longer has is forgotten.
func (s peerSync) again(ctx context.Context, counts *federation.SyncCounts) error {
	ids, err := s.store.PeerSkipsAskedAgain(ctx, s.link.PeerID, s.link.CategoryID, syncPage)
	if err != nil || len(ids) == 0 {
		return err
	}
	works, err := s.remote.Works(ctx, s.link.PeerCategoryID, ids)
	if err != nil {
		return err
	}
	for _, id := range ids {
		at := slices.IndexFunc(works, func(work instancelink.Work) bool { return work.ID == id })
		if at < 0 {
			if err := s.skip(ctx, instancelink.Work{ID: id}, ""); err != nil {
				return err
			}
			continue
		}
		before, _, err := s.store.PeerWork(ctx, s.link.PeerID, id)
		if err != nil {
			return err
		}
		if err := s.work(ctx, works[at], before.TheirSeq, true, counts); err != nil {
			return err
		}
	}
	return nil
}

// skip lists a title as passed over, or with no reason takes it off the list.
func (s peerSync) skip(ctx context.Context, work instancelink.Work, reason library.SkipReason) error {
	return s.store.SetPeerSkip(ctx, s.link.PeerID, s.link.CategoryID,
		library.PeerSkip{PeerWorkID: work.ID, Reason: reason, Title: work.Title, Year: work.Year}, s.now)
}

// work takes over one work, asked saying a person wants it though it was removed here; an error stops the pass, so the
// page is read again.
func (s peerSync) work(ctx context.Context, work instancelink.Work, seq int64, asked bool, counts *federation.SyncCounts) error {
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
	link := library.PeerWorkLink{TheirSeq: seq, TheirMonitored: work.Monitored, TheirFiles: work.Files, TheirFilesAt: work.FilesAt, TheirPartsOff: before.TheirPartsOff}
	var workID int64
	added := false
	var elsewhere []int64
	if len(held) == 0 {
		elsewhere = all
	}
	switch federation.PlanWork(federation.Local{
		Held: held, Elsewhere: elsewhere, Copy: s.link.Files == settings.PeerFilesAll,
		Seen: seen && !asked, Declined: before.Declined && !asked, Removed: removed && !asked, HasIDs: len(work.ExternalIDs) > 0,
	}) {
	case federation.SyncNoIDs:
		counts.NoIDs++
		return s.skip(ctx, work, library.SkipNoIDs)
	case federation.SyncAmbiguous:
		counts.Ambiguous++
		return s.skip(ctx, work, library.SkipAmbiguous)
	case federation.SyncDeclined:
		counts.Declined++
		link.Declined = true
		if err := s.skip(ctx, work, library.SkipDeclined); err != nil {
			return err
		}
		return s.store.SetPeerWork(ctx, s.link.PeerID, work.ID, link, s.now)
	case federation.SyncUpdate:
		workID = held[0]
		// Only a change to monitored over there turns it on here, so switching it off here lasts.
		if err := s.merge(ctx, workID, work, work.Monitored && !before.TheirMonitored); err != nil {
			return err
		}
		counts.Updated++
	case federation.SyncElsewhere:
		workID = elsewhere[0]
		if err := s.merge(ctx, workID, work, false); err != nil {
			return err
		}
		counts.Updated++
	case federation.SyncAdd:
		provider := s.provider(s.workKind, work.ExternalIDs)
		if provider == "" {
			counts.NoIDs++
			return s.skip(ctx, work, library.SkipNoIDs)
		}
		workID, err = s.add(ctx, "", provider, work.ExternalIDs[provider], work.Monitored)
		if errors.Is(err, apiserver.ErrSeriesSourceUnavailable) {
			return err
		}
		if err != nil || workID == 0 {
			counts.Failed++
			s.logger.WarnContext(ctx, "a work of a paired instance was not added", slog.String("title", work.Title), slog.Int("known_already", len(all)), slog.Any("error", err))
			return s.skip(ctx, work, library.SkipFailed)
		}
		if err := s.merge(ctx, workID, work, false); err != nil {
			return err
		}
		counts.Added++
		added = true
	}
	link.WorkID = workID
	// Another library's work is left as it is, and a work not monitored there says nothing of its parts.
	if work.Monitored && len(work.Parts) > 0 && (len(held) > 0 || added) {
		if link.TheirPartsOff, err = s.parts(ctx, workID, work.Parts, before.TheirPartsOff, added); err != nil {
			return err
		}
	}
	if err := s.store.SetPeerWork(ctx, s.link.PeerID, work.ID, link, s.now); err != nil {
		return err
	}
	if err := s.skip(ctx, work, ""); err != nil {
		return err
	}
	// A file is new when the file is, not when the title changed: one moved away here on purpose stays away.
	fresh := !seen || (before.TheirFilesAt >= 0 && work.FilesAt > before.TheirFilesAt)
	if s.took != nil && (!s.sentOnly || (s.sent[work.ID] && fresh)) {
		items, err := s.store.ItemsOfWork(ctx, workID, s.link.CategoryID)
		if err != nil {
			return err
		}
		s.took(ctx, items)
	}
	return nil
}

// parts switches this instance's parts as the peer's say, and answers what to remember of the peer's.
func (s peerSync) parts(ctx context.Context, workID int64, theirs []instancelink.Part, lastOff []string, added bool) ([]string, error) {
	ours, err := s.store.Parts(ctx, []int64{workID})
	if err != nil {
		return nil, err
	}
	on, off, nowOff := federation.PlanParts(theirs, sharedParts(ours[workID]), lastOff, added)
	if len(on) > 0 {
		if err := s.monitorParts(ctx, workID, on, true); err != nil {
			return nil, err
		}
	}
	if len(off) > 0 {
		if err := s.monitorParts(ctx, workID, off, false); err != nil {
			return nil, err
		}
	}
	return nowOff, nil
}

func (s peerSync) merge(ctx context.Context, workID int64, work instancelink.Work, monitor bool) error {
	fields := make([]library.SharedField, len(work.Fields))
	for at, field := range work.Fields {
		fields[at] = library.SharedField{Field: field.Field, Provider: field.Provider, Value: field.Value, FetchedAt: field.FetchedAt}
	}
	return s.store.Merge(ctx, workID, s.link.CategoryID, fields, work.Tags, monitor)
}

// provider is the stored id key to add the thing by: the library's metadata sources first, then the type's order.
func (s peerSync) provider(kind string, externalIDs map[string]string) string {
	takes := s.addIDs[kind]
	for _, source := range s.sources {
		for _, one := range takes {
			if one.Source == source && externalIDs[one.Key] != "" {
				return one.Key
			}
		}
	}
	for _, one := range takes {
		if externalIDs[one.Key] != "" {
			return one.Key
		}
	}
	return ""
}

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
			provider := s.provider(s.personKind, person.ExternalIDs)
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

// removals reads the peer's removals from after and applies them where the pair says so, and answers how far the pair
// has read. Otherwise they are only read, so switching it on later takes nothing that happened before. A wave that would
// take too much of the library waits for a person, and everything after it with it.
func (s peerSync) removals(ctx context.Context, after int64, apply bool, counts *federation.SyncCounts) (int64, error) {
	var page, wave []instancelink.Removal
	var err error
	for last := after; ; last = page[len(page)-1].Seq {
		if page, err = s.remote.Removals(ctx, s.link.PeerCategoryID, last); err != nil {
			return after, err
		}
		if len(page) == 0 || page[len(page)-1].Seq <= last {
			break
		}
		wave = append(wave, page...)
	}
	peer, here, there := s.link.PeerID, s.link.CategoryID, s.link.PeerCategoryID
	hold, held, err := s.store.RemovalHoldOf(ctx, peer, here, there)
	if err != nil {
		return after, err
	}
	if !apply {
		if held {
			err = s.store.ClearRemovalHold(ctx, peer, here, there)
		}
		if len(wave) > 0 && err == nil {
			after = wave[len(wave)-1].Seq
		}
		return after, err
	}
	if held && hold.Decision != "" {
		cut := slices.IndexFunc(wave, func(one instancelink.Removal) bool { return one.Seq > hold.Through })
		if cut < 0 {
			cut = len(wave)
		}
		works, err := s.removable(ctx, wave[:cut])
		if err != nil {
			return after, err
		}
		for _, work := range works {
			if hold.Decision == library.HoldKeep {
				err = s.store.Unpair(ctx, peer, work)
			} else {
				err = s.followRemoval(ctx, work, counts)
			}
			if err != nil {
				return after, err
			}
		}
		if err := s.store.ClearRemovalHold(ctx, peer, here, there); err != nil {
			return after, err
		}
		after, wave, held = max(after, hold.Through), wave[cut:], false
	}
	works, err := s.removable(ctx, wave)
	if err != nil {
		return after, err
	}
	total, err := s.store.WorkCount(ctx, here)
	if err != nil {
		return after, err
	}
	limit := max(removalFloor, total/scan.MassVanishShare)
	switch {
	// A wave once held stays held however small it gets, or a later small one would slip past it.
	case len(works) > 0 && (held || int64(len(works)) > limit):
		return after, s.store.SetRemovalHold(ctx, library.RemovalHold{PeerID: peer, CategoryID: here, PeerCategoryID: there,
			Works: int64(len(works)), Through: wave[len(wave)-1].Seq})
	case held:
		if err := s.store.ClearRemovalHold(ctx, peer, here, there); err != nil {
			return after, err
		}
	}
	for _, work := range works {
		if err := s.followRemoval(ctx, work, counts); err != nil {
			return after, err
		}
	}
	if len(wave) > 0 {
		after = wave[len(wave)-1].Seq
	}
	return after, nil
}

// removable is the works held here that these removals would take, each once.
func (s peerSync) removable(ctx context.Context, removals []instancelink.Removal) ([]int64, error) {
	var works []int64
	seen := map[int64]bool{}
	for _, removal := range removals {
		_, held, err := s.store.LocalWorks(ctx, s.mediaType, removal.ExternalIDs, s.link.CategoryID)
		if err != nil {
			return nil, err
		}
		if len(held) != 1 || seen[held[0]] {
			continue
		}
		seen[held[0]] = true
		may, err := s.store.Removable(ctx, s.link.PeerID, held[0], s.link.CategoryID)
		if err != nil {
			return nil, err
		}
		if may {
			works = append(works, held[0])
		}
	}
	return works, nil
}

// followRemoval removes one work as the peer did.
func (s peerSync) followRemoval(ctx context.Context, work int64, counts *federation.SyncCounts) error {
	if err := s.store.Follow(ctx, s.link.PeerID, work, func() error { return s.remove(ctx, work) }); err != nil {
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
	if err := p.federation.Exchange(ctx); err != nil {
		failed = append(failed, err)
	}
	for _, peer := range snapshot.Peers() {
		if err := p.federation.SyncUsers(ctx, peer.ID); err != nil {
			failed = append(failed, err)
		}
	}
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
	// A sync may bring titles, or switch on again what stays with the peer.
	if _, err := p.enqueueCold(ctx); err != nil {
		failed = append(failed, err)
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
		sources: p.cache.Snapshot().MetadataSourcesFor(category), monitorParts: library.NewDesired(p.library).SetPartsMonitored,
		remove: func(ctx context.Context, workID int64) error {
			_, err := remover.RemoveWork(ctx, workID, true, false)
			return err
		},
		add: func(ctx context.Context, kind, provider, externalID string, monitored bool) (int64, error) {
			result, err := adder.Add(ctx, apiserver.AddWorkRequest{CategoryID: category.ID, UserID: owner, Kind: kind, Provider: provider, ExternalID: externalID, Monitored: monitored})
			return result.WorkID, err
		},
	}
	// The first add kind is the works'; only a type that adds people by a second one has followed people to take over.
	if module, ok := p.media.Module(media.Key(category.MediaType)); ok {
		descriptor := module.Descriptor()
		pass.addIDs = descriptor.AddIDs
		if len(descriptor.AddKinds) > 0 {
			pass.workKind = descriptor.AddKinds[0].Key
		}
		if len(descriptor.AddKinds) > 1 {
			pass.personKind = descriptor.AddKinds[1].Key
		}
	}
	if link.Files == settings.PeerFilesAll || link.AcceptNew {
		pass.sentOnly = link.Files != settings.PeerFilesAll
		hunt := peerHunt{p: p}
		pass.took = func(ctx context.Context, items []int64) {
			for _, item := range items {
				// Not waited on as a hunt would: a file that cannot be had is left to the next pass.
				if _, err := hunt.Ask(ctx, item, dispatch.GrabAutomatic); err != nil {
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
	pair := federation.Pair{PeerID: link.PeerID, CategoryID: link.CategoryID, PeerCategoryID: link.PeerCategoryID}
	pass.passed = func(counts federation.SyncCounts) { p.federation.Passing(pair, counts, false, false) }
	counts, err := pass.run(ctx, after, func(place int64) error {
		stored = place
		return keep()
	})
	if err == nil {
		err = pass.again(ctx, &counts)
	}
	counts.At, counts.Removed = now, removed.Removed
	p.federation.Synced(pair, counts)
	p.federation.Passing(pair, counts, true, err == nil)
	if err != nil {
		return err
	}
	if err := pass.follow(ctx); err != nil {
		return err
	}
	// The place is kept in memory: after a restart the round starts over.
	place, _ := p.peerAsked.Load(pair)
	from, _ := place.(int64)
	next, err := pass.askAgain(ctx, from)
	if err != nil {
		return err
	}
	p.peerAsked.Store(pair, next)
	if !link.SyncWatch || !peer.SyncWatch {
		return nil
	}
	users, err := p.federation.Accounts(ctx, peer.ID)
	if err != nil {
		return err
	}
	watch := peerWatch{
		store: library.NewPeers(p.library), play: library.NewPlayback(p.library), users: users, link: link, mediaType: category.MediaType,
		watched: func(ctx context.Context, since, after int64) (page instancelink.WatchPage, err error) {
			err = p.federation.Call(ctx, peer.ID, func(ctx context.Context, remote federation.Remote) error {
				page, err = remote.Watched(ctx, link.PeerCategoryID, since, after)
				return err
			})
			return page, err
		},
	}
	return watch.run(ctx)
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

// pullsFrom says some library here reads the peer's changes.
func pullsFrom(links []settings.PeerLibrary, peerID int64) bool {
	return slices.ContainsFunc(links, func(link settings.PeerLibrary) bool { return link.PeerID == peerID && pulls(link) })
}

// noticeTargets are the peers and libraries to hint of changes: the pairs that serve, and what a peer reads though only
// its side linked it.
func noticeTargets(links []settings.PeerLibrary, pulled []federation.Pair) []federation.Pair {
	var targets []federation.Pair
	seen := map[[2]int64]bool{}
	add := func(pair federation.Pair) {
		if key := [2]int64{pair.PeerID, pair.CategoryID}; !seen[key] {
			seen[key] = true
			targets = append(targets, pair)
		}
	}
	for _, link := range links {
		if link.Direction.Serves() {
			add(federation.Pair{PeerID: link.PeerID, CategoryID: link.CategoryID, PeerCategoryID: link.PeerCategoryID})
		}
	}
	for _, pair := range pulled {
		add(pair)
	}
	return targets
}

// mayHear says a peer takes a hint about a library: an answering pairing that takes changes, whose key's owner reads it.
func mayHear(snapshot *settings.Snapshot, peer settings.Peer, online bool, keyOwner, categoryID int64) bool {
	if !online || peer.State != settings.PeerActive || !peer.AcceptsChanges {
		return false
	}
	user, found := snapshot.User(keyOwner)
	if !found {
		return false
	}
	_, err := authz.ForUser(snapshot, user).Category(categoryID, settings.PermissionRead)
	return err == nil
}

// tellPeers hints to the peers that something changed; their own schedule covers a lost hint.
func (p *process) tellPeers(ctx context.Context) {
	snapshot := p.cache.Snapshot()
	store := library.NewPeers(p.library)
	for _, pair := range noticeTargets(snapshot.PeerLibraries(), p.federation.Pulls()) {
		peer, found := snapshot.Peer(pair.PeerID)
		if !found {
			continue
		}
		owner, _, _, err := p.cache.InboundKey(ctx, peer.InboundKeyID)
		if err != nil || !mayHear(snapshot, peer, p.federation.Online(peer.ID), owner, pair.CategoryID) {
			continue
		}
		newest, err := store.Newest(ctx, pair.CategoryID)
		if err != nil {
			p.logger.WarnContext(ctx, "look for changes to tell of", slog.Any("error", err))
			return
		}
		p.peerNotices.mu.Lock()
		told := p.peerNotices.told[pair]
		p.peerNotices.mu.Unlock()
		if newest <= told {
			continue
		}
		if err := p.federation.Call(ctx, peer.ID, func(ctx context.Context, remote federation.Remote) error { return remote.Notify(ctx, pair.CategoryID) }); err != nil {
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
	snapshot := p.cache.Snapshot()
	shares := slices.ContainsFunc(snapshot.Peers(), func(peer settings.Peer) bool {
		return peer.State == settings.PeerActive && (peer.ShareMetadata || peer.SyncUsers)
	})
	if len(snapshot.PeerLibraries()) == 0 && !shares {
		return jobs.EnqueueResult{}, nil
	}
	return p.queue.Enqueue(ctx, jobs.Request{Type: peerSyncJobType, ActionKey: "federation:sync", Priority: jobs.PriorityNormal, Repeat: true})
}

// heldRemovalChecks names each pair whose peer removed too much to follow without a person.
func (p *process) peerChecks(ctx context.Context) []apiserver.HealthCheck {
	return append(p.troubledPeerChecks(), p.heldRemovalChecks(ctx)...)
}

// troubledPeerChecks names each paired instance that is incompatible or has not answered for a day.
func (p *process) troubledPeerChecks() []apiserver.HealthCheck {
	if p.federation == nil {
		return nil
	}
	var checks []apiserver.HealthCheck
	for _, one := range p.federation.Troubled() {
		peer, found := p.cache.Snapshot().Peer(one.PeerID)
		if !found {
			continue
		}
		message := fmt.Sprintf("The paired instance %s has not answered for more than a day.", peer.Name)
		if one.Incompatible {
			message = fmt.Sprintf("The paired instance %s runs a version this one cannot work with. Update both.", peer.Name)
		}
		checks = append(checks, apiserver.HealthCheck{
			ID: fmt.Sprintf("peer_%d", one.PeerID), Severity: apiserver.HealthWarning, Message: message, Link: "/connections/instances",
		})
	}
	return checks
}

func (p *process) heldRemovalChecks(ctx context.Context) []apiserver.HealthCheck {
	holds, err := library.NewPeers(p.library).HeldRemovals(ctx)
	if err != nil {
		p.logger.WarnContext(ctx, "read held removals", slog.Any("error", err))
		return nil
	}
	snapshot := p.cache.Snapshot()
	var checks []apiserver.HealthCheck
	for _, hold := range holds {
		peer, found := snapshot.Peer(hold.PeerID)
		category, known := snapshot.Category(hold.CategoryID)
		taken := slices.ContainsFunc(snapshot.PeerLibraries(), func(link settings.PeerLibrary) bool {
			return link.PeerID == hold.PeerID && link.CategoryID == hold.CategoryID && link.PeerCategoryID == hold.PeerCategoryID && link.SyncRemovals
		})
		if !found || !known || !taken {
			continue
		}
		checks = append(checks, apiserver.HealthCheck{
			ID: fmt.Sprintf("peer_removals_%d_%d_%d", hold.PeerID, hold.CategoryID, hold.PeerCategoryID), Severity: apiserver.HealthWarning,
			Message: fmt.Sprintf("%s removed %d titles that %s also holds. None is removed here until you decide under Connections > Instances.",
				peer.Name, hold.Works, category.Name),
			Link: "/connections/instances",
		})
	}
	return checks
}
