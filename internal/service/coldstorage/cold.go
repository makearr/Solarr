// Package coldstorage judges what of a library is kept here when a paired instance holds everything.
package coldstorage

import (
	"cmp"
	"slices"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
)

// recentlyPlayed is how long after a play a file is taken to be open still.
const recentlyPlayed = 6 * time.Hour

const day = 24 * time.Hour

// ColdUnit is one part of a work as the hot-set rules see it, with its files here or none when it stays away.
type ColdUnit struct {
	WorkID, ItemID int64
	Ref            string
	// PartID is the part this is, 0 for a work that is one whole.
	PartID        int64
	Files         []library.ColdFile
	Size, AddedAt int64
	// Cold says the unit is recorded as staying with the paired instance.
	Cold, Monitored, WasMonitored bool
	LastPlayed                    int64
	// Hot is kept here; Protected is never given up to the size limit.
	Hot, Protected bool
}

// JudgeCold says what of one work is in the hot set: pinned, in progress, the next episodes of what is being watched,
// and what was added recently; what was watched leaves after some days.
func JudgeCold(workID int64, work library.ColdWork, rules settings.PeerLibrary, now time.Time) []ColdUnit {
	pieces := map[string]library.ColdPiece{}
	for _, piece := range work.Pieces {
		pieces[piece.Ref] = piece
	}
	watched := map[int64]library.ColdWatch{}
	for _, watch := range work.Watch {
		watched[watch.PartID] = watch
	}
	type key struct {
		item int64
		ref  string
	}
	units := map[key]*ColdUnit{}
	var order []key
	unit := func(item int64, ref string) *ColdUnit {
		at := key{item, ref}
		if units[at] == nil {
			units[at] = &ColdUnit{WorkID: workID, ItemID: item, Ref: ref, PartID: pieces[ref].ID}
			order = append(order, at)
		}
		return units[at]
	}
	for _, file := range work.Files {
		one := unit(file.ItemID, file.Ref)
		one.Files = append(one.Files, file)
		one.Size += file.Size
		one.AddedAt = max(one.AddedAt, file.AddedAt)
		one.Monitored = file.Monitored
		if piece, found := pieces[file.Ref]; found && file.Ref != "" {
			one.Monitored = piece.Monitored
		}
	}
	for _, part := range work.Cold {
		one := unit(part.ItemID, part.Ref)
		one.Cold, one.WasMonitored = true, part.WasMonitored
		if len(one.Files) == 0 {
			one.Size, one.AddedAt = part.Size, part.AddedAt
			one.Monitored = pieces[part.Ref].Monitored && part.Ref != ""
		}
	}
	next := nextPieces(work, watched, rules.ColdNext)
	judged := make([]ColdUnit, 0, len(order))
	for _, at := range order {
		one := *units[at]
		watch := watched[one.PartID]
		one.LastPlayed = watch.LastPlayed
		age := func(stamp int64) time.Duration { return now.Sub(time.Unix(stamp, 0)) }
		switch {
		case work.Pinned, watch.Started:
			one.Hot, one.Protected = true, true
		case next[one.PartID] && one.PartID != 0:
			one.Hot = true
		case watch.Played:
			one.Hot = age(watch.LastPlayed) < time.Duration(rules.ColdWatchedDays)*day
		default:
			one.Hot = age(one.AddedAt) < time.Duration(rules.ColdNewDays)*day
		}
		judged = append(judged, one)
	}
	return judged
}

// nextPieces are the first unplayed parts after the last one anybody watched.
func nextPieces(work library.ColdWork, watched map[int64]library.ColdWatch, count int) map[int64]bool {
	last := -1
	for at, piece := range work.Pieces {
		if watch := watched[piece.ID]; watch.Played || watch.Started {
			last = at
		}
	}
	next := map[int64]bool{}
	if last < 0 {
		return next
	}
	for _, piece := range work.Pieces[last+1:] {
		if len(next) >= count {
			break
		}
		if !watched[piece.ID].Played {
			next[piece.ID] = true
		}
	}
	return next
}

// LimitCold drops the oldest of the hot set until it fits the size limit; pinned and started ones stay.
func LimitCold(units []ColdUnit, limitGB int) {
	if limitGB <= 0 {
		return
	}
	total := int64(0)
	var candidates []int
	for at, unit := range units {
		if !unit.Hot {
			continue
		}
		total += unit.Size
		if !unit.Protected {
			candidates = append(candidates, at)
		}
	}
	slices.SortStableFunc(candidates, func(a, b int) int { return cmp.Compare(units[a].AddedAt, units[b].AddedAt) })
	for _, at := range candidates {
		if total <= int64(limitGB)*1_000_000_000 {
			return
		}
		units[at].Hot = false
		total -= units[at].Size
	}
}

// ColdLeaving are the files no hot unit holds, oldest first; one file may hold several parts.
func ColdLeaving(units []ColdUnit) []library.ColdFile {
	kept := map[int64]bool{}
	for _, unit := range units {
		if unit.Hot {
			for _, file := range unit.Files {
				kept[file.MediaObjectID] = true
			}
		}
	}
	var leaving []library.ColdFile
	seen := map[int64]bool{}
	for _, unit := range units {
		for _, file := range unit.Files {
			if !kept[file.MediaObjectID] && !seen[file.MediaObjectID] {
				seen[file.MediaObjectID] = true
				leaving = append(leaving, file)
			}
		}
	}
	slices.SortStableFunc(leaving, func(a, b library.ColdFile) int { return cmp.Compare(a.AddedAt, b.AddedAt) })
	return leaving
}

// ColdBusy says why a file must not leave now, or nothing.
type ColdBusy string

// The reasons a file stays for now.
const (
	ColdConverting ColdBusy = "converting"
	ColdPlaying    ColdBusy = "playing"
	ColdSeeding    ColdBusy = "seeding"
)

// ColdUse is what is known of a file being in use.
type ColdUse struct {
	Converting, Playing bool
	// Names is how many names the file's bytes have: a second one is a download still seeding, or another user of them.
	Names      uint64
	LastPlayed int64
}

// Busy judges a file's use.
func (u ColdUse) Busy(now time.Time) ColdBusy {
	switch {
	case u.Converting:
		return ColdConverting
	case u.Playing, now.Sub(time.Unix(u.LastPlayed, 0)) < recentlyPlayed:
		return ColdPlaying
	case u.Names != 1:
		return ColdSeeding
	}
	return ""
}
