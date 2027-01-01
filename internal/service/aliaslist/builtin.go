package aliaslist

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

func (s Service) shipped() []byte {
	if s.Shipped != nil {
		return s.Shipped
	}
	return defaultList
}

// Outdated answers the built-in list when it is on and this build carries other bytes than it last read, so a start
// after an upgrade need not wait for the list's next turn.
func (s Service) Outdated(ctx context.Context) (int64, bool, error) {
	lists, err := s.Lists.AliasLists(ctx)
	if err != nil {
		return 0, false, fmt.Errorf("aliaslist: built-in list: %w", err)
	}
	sum := sha256.Sum256(s.shipped())
	for _, list := range lists {
		if list.Kind == settings.AliasListDefault {
			return list.ID, list.Enabled && list.ETag != hex.EncodeToString(sum[:]), nil
		}
	}
	return 0, false, nil
}
