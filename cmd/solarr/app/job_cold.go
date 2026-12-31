package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"slices"

	"github.com/makearr/Solarr/cmd/solarr/adapters/settingsview"
	"github.com/makearr/Solarr/internal/acquiring/dispatch"
	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/mediaserver"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/instancelink"
	"github.com/makearr/Solarr/internal/service/coldstorage"
	"github.com/makearr/Solarr/internal/service/federation"
)

const coldJobType = jobs.Type("federation.cold")

var coldDefinition = jobs.Definition{Type: coldJobType, Name: "Cold storage", Pool: jobs.PoolHousekeeping, Mutating: true, MaxAttempts: 1}

const coldScheduleCron = "43 * * * *"

// coldPerRun bounds the files read, removed or asked for in one pass, since each is read in full on both sides.
const coldPerRun = 20

const coldWorkPage = 200

// coldLinks are the linked libraries of which only the hot set is kept here.
func coldLinks(snapshot *settings.Snapshot) []settings.PeerLibrary {
	return slices.DeleteFunc(slices.Clone(snapshot.PeerLibraries()), func(link settings.PeerLibrary) bool {
		peer, found := snapshot.Peer(link.PeerID)
		return !found || peer.State != settings.PeerActive || !link.Cold || !link.Direction.Pulls() || link.Files == settings.PeerFilesNone
	})
}

// enqueueCold asks for one pass, only where cold storage is on.
func (p *process) enqueueCold(ctx context.Context) (jobs.EnqueueResult, error) {
	if len(coldLinks(p.cache.Snapshot())) == 0 {
		return jobs.EnqueueResult{}, nil
	}
	return p.queue.Enqueue(ctx, jobs.Request{Type: coldJobType, ActionKey: "federation:cold", Priority: jobs.PriorityNormal, Repeat: true})
}

type coldJob struct{ p *process }

// Run implements jobs.Handler.
func (j coldJob) Run(ctx context.Context, _ jobs.Job) error {
	var failed []error
	for _, link := range coldLinks(j.p.cache.Snapshot()) {
		if err := j.p.coldPass(ctx, link); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// coldUnits judges every work of one library against the rules of a link, the size limit over all of them.
func (p *process) coldUnits(ctx context.Context, link settings.PeerLibrary) ([]coldstorage.ColdUnit, error) {
	store := library.NewCold(p.library)
	now := clock.NewSystem().Now()
	var units []coldstorage.ColdUnit
	for after := int64(0); ; {
		works, err := store.Works(ctx, link.CategoryID, after, coldWorkPage)
		if err != nil {
			return nil, err
		}
		for _, id := range works {
			after = id
			work, err := store.Work(ctx, link.CategoryID, id)
			if err != nil {
				return nil, err
			}
			units = append(units, coldstorage.JudgeCold(id, work, link, now)...)
		}
		if len(works) < coldWorkPage {
			break
		}
	}
	coldstorage.LimitCold(units, link.ColdLimit)
	return units, nil
}

func (p *process) coldPass(ctx context.Context, link settings.PeerLibrary) error {
	if err := p.coldForget(ctx, link); err != nil {
		return err
	}
	var asked error
	if p.federation.Online(link.PeerID) {
		asked = p.coldNeverArrived(ctx, link, func(ctx context.Context, item instancelink.Item) []federation.PeerHaving {
			return p.federation.AskHave(ctx, item)
		})
	}
	units, err := p.coldUnits(ctx, link)
	if err != nil {
		return err
	}
	arrivals, err := p.coldApply(ctx, units)
	if err != nil {
		return err
	}
	failed := []error{asked}
	// An item's parts are asked for together: one transfer of an item runs at a time.
	hunt := peerHunt{p: p}
	for _, itemID := range arrivals.items {
		if err := hunt.arrive(ctx, itemID, link.PeerID, arrivals.refs[itemID]); err != nil {
			failed = append(failed, err)
		}
	}
	removed := 0
	for _, file := range coldstorage.ColdLeaving(units) {
		if removed == coldPerRun {
			break
		}
		kept, err := p.coldLeave(ctx, link, units, file)
		if err != nil {
			failed = append(failed, fmt.Errorf("cold storage: file %d: %w", file.MediaObjectID, err))
		}
		if kept != "" {
			p.logger.Debug("cold storage keeps a file", slog.Int64("media_object_id", file.MediaObjectID), slog.String("reason", string(kept)))
			continue
		}
		removed++
	}
	return errors.Join(failed...)
}

// coldApply switches every unit to where the rules have it and answers the parts to ask for, at most coldPerRun.
func (p *process) coldApply(ctx context.Context, units []coldstorage.ColdUnit) (coldArrivals, error) {
	arrivals := coldArrivals{refs: map[int64][]string{}}
	for _, unit := range units {
		switch {
		case !unit.Cold:
		case unit.Hot && len(unit.Files) > 0:
			// It is back: monitored as it was, and no longer away.
			if err := p.coldMonitor(ctx, unit, unit.WasMonitored); err != nil {
				return arrivals, err
			}
			if err := library.NewCold(p.library).Back(ctx, unit.ItemID, unit.Ref); err != nil {
				return arrivals, err
			}
		case unit.Hot && arrivals.count < coldPerRun:
			// Wanted here again while it arrives: a part switched off would not be fetched.
			if err := p.coldMonitor(ctx, unit, true); err != nil {
				return arrivals, err
			}
			arrivals.add(unit)
		case !unit.Hot && unit.Monitored:
			// Switched on again by a sync or a sweep: it is still away.
			if err := p.coldMonitor(ctx, unit, false); err != nil {
				return arrivals, err
			}
		}
	}
	return arrivals, nil
}

// coldArrivals are the parts a pass asks the paired instance for, by item.
type coldArrivals struct {
	items []int64
	refs  map[int64][]string
	count int
}

func (a *coldArrivals) add(unit coldstorage.ColdUnit) {
	if a.refs[unit.ItemID] == nil {
		a.items = append(a.items, unit.ItemID)
	}
	a.refs[unit.ItemID] = append(a.refs[unit.ItemID], unit.Ref)
	a.count++
}

// offered keeps of one peer's answer the files holding any of the parts named; "" is an item that is one whole.
func offered(answers []federation.PeerHaving, peerID int64, refs []string) []federation.PeerHaving {
	var out []federation.PeerHaving
	for _, answer := range answers {
		if answer.PeerID != peerID {
			continue
		}
		files := slices.Clone(answer.Files)
		answer.Files = slices.DeleteFunc(files, func(file instancelink.HeldFile) bool {
			if len(file.Parts) == 0 {
				return !slices.Contains(refs, "")
			}
			return !slices.ContainsFunc(file.Parts, func(part string) bool { return slices.Contains(refs, part) })
		})
		out = append(out, answer)
	}
	return out
}

// coldSettle switches what of a work is away and not here: wanted where the rules bring it, off where they leave it.
func (p *process) coldSettle(ctx context.Context, link settings.PeerLibrary, workID int64) error {
	work, err := library.NewCold(p.library).Work(ctx, link.CategoryID, workID)
	if err != nil {
		return err
	}
	units := coldstorage.JudgeCold(workID, work, link, clock.NewSystem().Now())
	// On before off: an item left without a wanted part is switched off with its last one.
	for _, hot := range []bool{true, false} {
		for _, unit := range units {
			if !unit.Cold || len(unit.Files) > 0 || unit.Hot != hot {
				continue
			}
			if err := p.coldMonitor(ctx, unit, hot); err != nil {
				return err
			}
		}
	}
	return nil
}

const coldAskPage = 200

// coldNeverArrived records what the peer holds, this instance never had and the rules do not want, so that it reads as
// kept there and not as missing.
func (p *process) coldNeverArrived(ctx context.Context, link settings.PeerLibrary, ask func(context.Context, instancelink.Item) []federation.PeerHaving) error {
	store := library.NewCold(p.library)
	hunt := peerHunt{p: p}
	for after := int64(0); ; {
		ids, err := store.NeverArrived(ctx, link.CategoryID, link.PeerID, after, coldAskPage)
		if err != nil {
			return err
		}
		for _, id := range ids {
			after = id
			item, found, err := library.NewPeers(p.library).PeerItem(ctx, id)
			if err != nil {
				return err
			}
			if !found {
				continue
			}
			answers := ask(ctx, instancelink.Item{MediaType: item.MediaType, ExternalIDs: item.ExternalIDs, MediaRef: item.MediaRef})
			if _, _, err := hunt.keptAway(ctx, id, link, answers); err != nil {
				return err
			}
		}
		if len(ids) < coldAskPage {
			return nil
		}
	}
}

// coldForget gives up what the peer no longer has: a title neither side holds is missing.
func (p *process) coldForget(ctx context.Context, link settings.PeerLibrary) error {
	store := library.NewCold(p.library)
	for {
		gone, err := store.Gone(ctx, link.CategoryID, link.PeerID, coldAskPage)
		if err != nil {
			return err
		}
		for _, one := range gone {
			parts, err := library.NewDesired(p.library).PartsByRef(ctx, one.WorkID)
			if err != nil {
				return err
			}
			unit := coldstorage.ColdUnit{WorkID: one.WorkID, ItemID: one.ItemID, Ref: one.Ref, PartID: parts[one.Ref].ID}
			if err := p.coldMonitor(ctx, unit, one.WasMonitored); err != nil {
				return err
			}
			if err := store.Back(ctx, one.ItemID, one.Ref); err != nil {
				return err
			}
		}
		if len(gone) < coldAskPage {
			return nil
		}
	}
}

// coldMonitor switches what a unit stands for: its part, or the whole item where it has none.
func (p *process) coldMonitor(ctx context.Context, unit coldstorage.ColdUnit, monitored bool) error {
	desired := library.NewDesired(p.library)
	if unit.PartID == 0 || unit.Ref == "" {
		return desired.SetItemMonitored(ctx, unit.ItemID, monitored)
	}
	if err := desired.SetPartsMonitored(ctx, unit.WorkID, []int64{unit.PartID}, monitored); err != nil {
		return err
	}
	item, err := desired.Get(ctx, unit.ItemID)
	if err != nil {
		return err
	}
	// An item that is no season keeps its own flag: switched with its last part, or it would read as wanted and empty.
	if !monitored && item.RequiredCount.Int64 > 0 {
		return nil
	}
	return desired.SetItemMonitored(ctx, unit.ItemID, monitored)
}

func (p *process) coldLeave(ctx context.Context, link settings.PeerLibrary, units []coldstorage.ColdUnit, file library.ColdFile) (coldstorage.ColdBusy, error) {
	root, found := p.cache.Snapshot().RootFolder(file.RootFolderID)
	if !found {
		return coldstorage.KeptNoCopy, nil
	}
	name := path.Join(root.Path, file.RelPath)
	var holding []coldstorage.ColdUnit
	for _, unit := range units {
		if slices.ContainsFunc(unit.Files, func(one library.ColdFile) bool { return one.MediaObjectID == file.MediaObjectID }) {
			holding = append(holding, unit)
		}
	}
	store := library.NewCold(p.library)
	steps := coldstorage.Steps{
		Use: func(ctx context.Context) (coldstorage.ColdUse, error) { return p.coldUse(ctx, file, name, holding) },
		Copy: func(ctx context.Context) (coldstorage.PeerCopy, bool, error) {
			item, found, err := library.NewPeers(p.library).PeerItem(ctx, file.ItemID)
			if err != nil || !found {
				return coldstorage.PeerCopy{}, false, err
			}
			for _, answer := range p.federation.AskHave(ctx, instancelink.Item{MediaType: item.MediaType, ExternalIDs: item.ExternalIDs, MediaRef: item.MediaRef}) {
				if answer.PeerID != link.PeerID {
					continue
				}
				for _, held := range answer.Files {
					if held.Size == file.Size && held.QuickHash == file.QuickHash {
						return coldstorage.PeerCopy{Root: held.RootFolderID, MediaObject: held.MediaObjectID, Size: held.Size, QuickHash: held.QuickHash}, true, nil
					}
				}
			}
			return coldstorage.PeerCopy{}, false, nil
		},
		State: func(ctx context.Context, peerRoot int64) (settings.PeerPathState, error) {
			paths, err := p.cache.PeerPaths(ctx, link.PeerID)
			if err != nil {
				return "", err
			}
			for _, one := range paths {
				if one.PeerRootID == peerRoot {
					return one.State, nil
				}
			}
			return settings.PeerPathUnknown, nil
		},
		Ours: func(context.Context) (coldstorage.Digest, error) {
			opened, err := p.fsys.Open(name)
			if err != nil {
				return coldstorage.Digest{}, err
			}
			defer func() { _ = opened.Close() }()
			sum := sha256.New()
			size, err := io.Copy(sum, opened)
			return coldstorage.Digest{Size: size, Sum: hex.EncodeToString(sum.Sum(nil))}, err
		},
		Theirs: func(ctx context.Context, mediaObject int64) (coldstorage.Digest, error) {
			size, sum, err := p.federation.Digest(ctx, link.PeerID, mediaObject)
			return coldstorage.Digest{Size: size, Sum: sum}, err
		},
		Record: func(ctx context.Context) error {
			now := clock.NewSystem().Now().Unix()
			for _, unit := range holding {
				// Unmonitored first, so nothing searches for it in between.
				if err := p.coldMonitor(ctx, unit, false); err != nil {
					return err
				}
				if err := store.Leave(ctx, []library.ColdPart{{ItemID: unit.ItemID, Ref: unit.Ref, Size: unit.Size, AddedAt: unit.AddedAt, WasMonitored: unit.Monitored}}, now); err != nil {
					return err
				}
			}
			return nil
		},
		Recycle: func(ctx context.Context) error {
			recycling := settingsview.RecyclingFor(settingsview.Categories{Cache: p.cache}, []int64{link.CategoryID})
			return p.fileRemover().RecycleFor(ctx, file.MediaObjectID, recycling, library.ReasonColdStorage, 0)
		},
		Undo: func(ctx context.Context) error {
			for _, unit := range holding {
				if err := p.coldMonitor(ctx, unit, unit.Monitored); err != nil {
					return err
				}
				if err := store.Back(ctx, unit.ItemID, unit.Ref); err != nil {
					return err
				}
			}
			return nil
		},
	}
	return coldstorage.Leave(ctx, file, steps, clock.NewSystem().Now)
}

// coldUse reads what is using a file: a conversion, a media server's viewer, a second name of its bytes.
func (p *process) coldUse(ctx context.Context, file library.ColdFile, name string, holding []coldstorage.ColdUnit) (coldstorage.ColdUse, error) {
	var use coldstorage.ColdUse
	converting, err := library.NewCold(p.library).Converting(ctx, file.MediaObjectID)
	if err != nil {
		return use, err
	}
	info, err := p.fsys.Stat(name)
	if err != nil {
		return use, err
	}
	use.Converting, use.Names = converting, info.Nlink
	for _, unit := range holding {
		use.LastPlayed = max(use.LastPlayed, unit.LastPlayed)
	}
	use.Playing, err = p.playingNow(ctx, path.Base(name))
	return use, err
}

// playingNow asks every connected media server that can say; one that cannot be asked stops the removal.
func (p *process) playingNow(ctx context.Context, fileName string) (bool, error) {
	servers, err := p.cache.MediaServers(ctx)
	if err != nil {
		return false, err
	}
	for _, server := range servers {
		if !server.Enabled {
			continue
		}
		credential, err := p.cache.DecryptedMediaServerCredential(ctx, server.ID)
		if err != nil {
			return false, err
		}
		client, err := p.mediaServerClients(server.Kind, server.BaseURL, server.Username, credential)
		if err != nil {
			return false, err
		}
		player, ok := client.(mediaserver.NowPlayer)
		if !ok {
			continue
		}
		paths, err := player.Playing(ctx)
		if err != nil {
			return false, fmt.Errorf("media server %s: %w", server.Name, err)
		}
		// By name: the server knows the file under its own folders.
		if slices.ContainsFunc(paths, func(one string) bool { return path.Base(one) == fileName }) {
			return true, nil
		}
	}
	return false, nil
}

// arrive fetches the parts of an item the rules bring back from the paired instance, and nothing else of it.
func (h peerHunt) arrive(ctx context.Context, itemID, peerID int64, refs []string) error {
	item, found, err := library.NewPeers(h.p.library).PeerItem(ctx, itemID)
	if err != nil || !found {
		return err
	}
	answers := h.p.federation.AskHave(ctx, instancelink.Item{MediaType: item.MediaType, ExternalIDs: item.ExternalIDs, MediaRef: item.MediaRef})
	_, _, err = h.fetch(ctx, itemID, offered(answers, peerID, refs))
	return err
}

// stored says whether an item is left with a paired instance, so nothing fetches or searches for it on its own: it is
// recorded as such, or the peer of a cold-storage pair holds parts of it this instance has not. What of those belongs
// here is brought by cold storage's own pass.
func (h peerHunt) stored(ctx context.Context, itemID int64, origin dispatch.GrabOrigin, answers []federation.PeerHaving) (bool, []federation.PeerHaving, error) {
	cold := library.NewCold(h.p.library)
	recorded, err := cold.Is(ctx, itemID)
	if err != nil {
		return false, nil, err
	}
	if origin == dispatch.GrabUser {
		return false, answers, nil
	}
	if recorded {
		return true, nil, nil
	}
	item, err := library.NewDesired(h.p.library).Get(ctx, itemID)
	if err != nil {
		return false, nil, err
	}
	links := coldLinks(h.p.cache.Snapshot())
	at := slices.IndexFunc(links, func(link settings.PeerLibrary) bool { return link.CategoryID == item.CategoryID })
	if at < 0 {
		return false, answers, nil
	}
	held, rest, err := h.keptAway(ctx, itemID, links[at], answers)
	if err != nil {
		return false, nil, err
	}
	if held {
		if _, err := h.p.enqueueCold(ctx); err != nil {
			return false, nil, err
		}
	}
	return held, rest, nil
}

// keptAway records every part the paired instance holds of an item and this one does not, and settles the work by the
// rules; it says whether there is such a part, and answers without that peer's files.
func (h peerHunt) keptAway(ctx context.Context, itemID int64, link settings.PeerLibrary, answers []federation.PeerHaving) (bool, []federation.PeerHaving, error) {
	cold := library.NewCold(h.p.library)
	item, err := library.NewDesired(h.p.library).Get(ctx, itemID)
	if err != nil {
		return false, nil, err
	}
	own, err := library.NewPeers(h.p.library).ItemFiles(ctx, itemID)
	if err != nil {
		return false, nil, err
	}
	work, err := cold.Work(ctx, link.CategoryID, item.WorkID)
	if err != nil {
		return false, nil, err
	}
	here := map[string]bool{}
	for _, file := range own {
		if len(file.Parts) == 0 {
			here[""] = true
		}
		for _, ref := range file.Parts {
			here[ref] = true
		}
	}
	recorded := map[string]bool{}
	for _, part := range work.Cold {
		if part.ItemID == itemID {
			recorded[part.Ref] = true
		}
	}
	monitored := map[string]bool{}
	for _, piece := range work.Pieces {
		monitored[piece.Ref] = piece.Monitored
	}
	held := false
	var fresh []library.ColdPart
	rest := slices.Clone(answers)
	for index, answer := range rest {
		if answer.PeerID != link.PeerID {
			continue
		}
		for _, file := range answer.Files {
			refs := file.Parts
			if len(refs) == 0 {
				refs = []string{""}
			}
			for _, ref := range refs {
				if here[ref] {
					continue
				}
				held = true
				if recorded[ref] {
					continue
				}
				recorded[ref] = true
				wanted, known := monitored[ref]
				if !known {
					wanted = item.Monitored != 0
				}
				fresh = append(fresh, library.ColdPart{ItemID: itemID, Ref: ref, Size: file.Size, AddedAt: file.AddedAt, WasMonitored: wanted})
			}
		}
		rest[index].Files = nil
	}
	if len(fresh) == 0 {
		return held, rest, nil
	}
	if err := cold.Record(ctx, fresh, clock.NewSystem().Now().Unix()); err != nil {
		return false, nil, err
	}
	return held, rest, h.p.coldSettle(ctx, link, item.WorkID)
}

// coldView is cold storage as the web interface asks about it.
type coldView struct{ p *process }

const coldPreviewTitles = 200

// Preview implements apiserver.ColdStorage.
func (v coldView) Preview(ctx context.Context, link settings.PeerLibrary) (leave, arrive apiserver.ColdSet, err error) {
	units, err := v.p.coldUnits(ctx, link)
	if err != nil {
		return leave, arrive, err
	}
	titles := map[int64]string{}
	add := func(set *apiserver.ColdSet, unit coldstorage.ColdUnit, size int64) error {
		set.Files++
		set.Bytes += size
		if len(set.Titles) == coldPreviewTitles {
			return nil
		}
		if _, known := titles[unit.WorkID]; !known {
			head, err := library.NewWorks(v.p.library).Headline(ctx, unit.WorkID)
			if err != nil {
				return err
			}
			titles[unit.WorkID] = head.Work.CanonicalTitle
		}
		set.Titles = append(set.Titles, apiserver.ColdTitle{Title: titles[unit.WorkID], Ref: unit.Ref, Size: size})
		return nil
	}
	for _, file := range coldstorage.ColdLeaving(units) {
		at := slices.IndexFunc(units, func(unit coldstorage.ColdUnit) bool {
			return slices.ContainsFunc(unit.Files, func(one library.ColdFile) bool { return one.MediaObjectID == file.MediaObjectID })
		})
		if err := add(&leave, units[at], file.Size); err != nil {
			return leave, arrive, err
		}
	}
	for _, unit := range units {
		if unit.Cold && unit.Hot && len(unit.Files) == 0 {
			if err := add(&arrive, unit, unit.Size); err != nil {
				return leave, arrive, err
			}
		}
	}
	return leave, arrive, nil
}

// Pinned implements apiserver.ColdStorage.
func (v coldView) Pinned(ctx context.Context, workID int64) (bool, error) {
	return library.NewCold(v.p.library).Pinned(ctx, workID)
}

// SetPinned implements apiserver.ColdStorage; a pinned work's parts are brought back by the next pass.
func (v coldView) SetPinned(ctx context.Context, workID int64, pinned bool) error {
	if _, err := library.NewWorks(v.p.library).Headline(ctx, workID); err != nil {
		return err
	}
	if err := library.NewCold(v.p.library).SetPinned(ctx, workID, pinned); err != nil {
		return err
	}
	_, err := v.p.enqueueCold(ctx)
	return err
}
