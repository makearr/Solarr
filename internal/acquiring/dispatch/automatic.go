package dispatch

import (
	"context"
	"fmt"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
)

// Automatic is the tail every media type's automatic grab shares: unless a download for the item is already on its
// way, search (or judge a feed), then send the best accepted release, or hold it when the origin may wait. A media type
// supplies only its own search.
type Automatic struct {
	Dispatch Dispatch
	// FreeSpace answers the free bytes of a library's roots and whether they are measured; nil leaves automatic grabs
	// ungated (ADR-12).
	FreeSpace func(categoryID int64) (free int64, measured bool)
	// Name prefixes errors: "movie", "tv".
	Name string
}

// Run searches itemID and sends the best release. search answers the decisions it recorded, best first.
func (a Automatic) Run(
	ctx context.Context, itemID int64, origin GrabOrigin, at time.Time, search func(ctx context.Context) ([]library.DecisionDetail, error),
) (Best, error) {
	// Downloads of parts of the item leave room for others; the whole item on its way leaves none.
	if _, whole, err := a.Dispatch.Acquisitions.InFlightParts(ctx, itemID); err != nil {
		return Best{}, fmt.Errorf("%s: grab item %d: %w", a.Name, itemID, err)
	} else if whole {
		return Best{AlreadyInFlight: true}, nil
	}
	if held, err := a.aboveRating(ctx, itemID, origin); err != nil || held {
		return Best{AboveRating: held}, err
	}
	if peers := a.Dispatch.Peers; peers != nil {
		if wait, err := peers.Ask(ctx, itemID, origin); err != nil || wait {
			return Best{PeerWait: wait}, err
		}
	}
	decisions, err := search(ctx)
	if err != nil {
		return Best{}, err
	}
	return a.Send(ctx, itemID, decisions, origin, at)
}

// Send sends the best accepted of decisions, which are best first, within what the library has room for.
func (a Automatic) Send(ctx context.Context, itemID int64, decisions []library.DecisionDetail, origin GrabOrigin, at time.Time) (Best, error) {
	if held, err := a.aboveRating(ctx, itemID, origin); err != nil || held {
		return Best{AboveRating: held}, err
	}
	if held, err := a.heldAsUpgrade(ctx, itemID, origin, at); err != nil || held {
		return Best{UpgradeHeld: held}, err
	}
	room, err := a.headroom(ctx, itemID, origin)
	if err != nil {
		return Best{}, fmt.Errorf("%s: grab item %d: %w", a.Name, itemID, err)
	}
	if origin != GrabUser {
		failed, err := a.Dispatch.Acquisitions.LargestFailedBytes(ctx, itemID, at.Add(-retryWindow).Unix())
		if err != nil {
			return Best{}, fmt.Errorf("%s: grab item %d: %w", a.Name, itemID, err)
		}
		room.RetryCeiling = failed * retryGrowthFactor
	}
	best, err := a.Dispatch.SendBest(ctx, itemID, decisions, room, origin, at)
	if err != nil {
		return best, fmt.Errorf("%s: grab item %d: %w", a.Name, itemID, err)
	}
	return best, nil
}

// aboveRating says an automatic grab is for a work its library's maximum rating does not admit; a person's own grab
// is never held.
func (a Automatic) aboveRating(ctx context.Context, itemID int64, origin GrabOrigin) (bool, error) {
	if origin == GrabUser || a.Dispatch.Admits == nil {
		return false, nil
	}
	categoryID, age, err := a.Dispatch.Desired.ItemRating(ctx, itemID)
	if err != nil {
		return false, fmt.Errorf("%s: grab item %d: %w", a.Name, itemID, err)
	}
	return !a.Dispatch.Admits(categoryID, age), nil
}

// heldAsUpgrade says the item is complete and its upgrade has to wait (section 9.2); a feed's release gets no way round
// the hysteresis a search is planned by, and a person's own grab is never held.
func (a Automatic) heldAsUpgrade(ctx context.Context, itemID int64, origin GrabOrigin, at time.Time) (bool, error) {
	if origin == GrabUser || a.Dispatch.Upgrades == nil {
		return false, nil
	}
	item, err := a.Dispatch.Desired.Get(ctx, itemID)
	if err != nil {
		return false, fmt.Errorf("%s: grab item %d: %w", a.Name, itemID, err)
	}
	if item.State != stateUpgradable {
		return false, nil
	}
	minAge, maxPerWindow, window := a.Dispatch.Upgrades(item.CategoryID)
	arrivedAt, imports, err := a.Dispatch.Acquisitions.UpgradeHistory(ctx, itemID, at.Add(-window).Unix())
	if err != nil {
		return false, fmt.Errorf("%s: grab item %d: %w", a.Name, itemID, err)
	}
	return (arrivedAt > 0 && at.Sub(time.Unix(arrivedAt, 0)) < minAge) || (maxPerWindow > 0 && imports >= maxPerWindow), nil
}

// stateUpgradable is the cutoff check's state for a complete item below its cutoff.
const stateUpgradable = "UPGRADABLE"

// headroom is how much an automatic grab for itemID may bring in; a person's own grab is never gated.
func (a Automatic) headroom(ctx context.Context, itemID int64, origin GrabOrigin) (Headroom, error) {
	if origin == GrabUser || a.FreeSpace == nil {
		return Headroom{}, nil
	}
	item, err := a.Dispatch.Desired.Get(ctx, itemID)
	if err != nil {
		return Headroom{}, err
	}
	free, measured := a.FreeSpace(item.CategoryID)
	return a.Dispatch.HeadroomFor(ctx, item.CategoryID, origin, free, measured)
}
