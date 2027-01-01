package namelist

import (
	"context"
	"crypto/sha256"
	_ "embed" // the shipped list
	"encoding/hex"
	"fmt"

	"github.com/makearr/Solarr/internal/db/settings"
)

//go:embed default.csv
var defaultList []byte

//go:embed default_blocks.csv
var defaultBlocks []byte

func (s Service) shipped(purpose string) []byte {
	switch {
	case purpose == settings.PurposeBlock && s.ShippedBlocks != nil:
		return s.ShippedBlocks
	case purpose == settings.PurposeBlock:
		return defaultBlocks
	case s.Shipped != nil:
		return s.Shipped
	}
	return defaultList
}

// Outdated answers a purpose's built-in list when it is on and this build carries other bytes than it last read, so a
// start after an upgrade need not wait for the list's next turn.
func (s Service) Outdated(ctx context.Context, purpose string) (settings.NameList, bool, error) {
	lists, err := s.Lists.NameLists(ctx)
	if err != nil {
		return settings.NameList{}, false, fmt.Errorf("namelist: built-in list: %w", err)
	}
	sum := sha256.Sum256(s.shipped(purpose))
	for _, list := range lists {
		if list.Purpose == purpose && list.Kind == settings.NameListDefault {
			return list, list.Enabled && list.ETag != hex.EncodeToString(sum[:]), nil
		}
	}
	return settings.NameList{}, false, nil
}
