package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/makearr/Solarr/internal/jobs"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/remoteimage"
)

// patientImages is the background picture cache of a picture sweep that also remembers which pictures failed
// (picturesweep.Patience), in jobs.db under the sweep's name.
type patientImages struct {
	*remoteimage.Backfill
	retries *jobs.ItemRetries
	clock   clock.Clock
}

func (p *process) patientImages() patientImages {
	return patientImages{Backfill: p.backfillImages(), retries: jobs.NewItemRetries(p.jobs), clock: clock.NewSystem()}
}

// addressItem is the ledger's key for a picture address: long URLs would only bloat the table.
func addressItem(address string) string {
	sum := sha256.Sum256([]byte(address))
	return hex.EncodeToString(sum[:12])
}

func addressItems(addresses []string) []string {
	items := make([]string, len(addresses))
	for index, address := range addresses {
		items[index] = addressItem(address)
	}
	return items
}

// Waiting implements picturesweep.Patience.
func (i patientImages) Waiting(ctx context.Context, scope string) (func(string) bool, error) {
	waiting, err := i.retries.Waiting(ctx, scope, i.clock.Now())
	if err != nil {
		return nil, err
	}
	return func(address string) bool { _, wait := waiting[addressItem(address)]; return wait }, nil
}

// Failed implements picturesweep.Patience.
func (i patientImages) Failed(ctx context.Context, scope string, addresses []string) error {
	return i.retries.Failed(ctx, scope, addressItems(addresses), i.clock.Now())
}

// Fetched implements picturesweep.Patience.
func (i patientImages) Fetched(ctx context.Context, scope string, addresses []string) error {
	return i.retries.Succeeded(ctx, scope, addressItems(addresses))
}
