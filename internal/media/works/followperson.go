package works

import (
	"context"
	"strings"

	"github.com/makearr/Solarr/internal/identify/titlekey"
)

// LinkablePeople is the people store as linking a person by name needs it.
type LinkablePeople interface {
	Name(ctx context.Context, personID int64) (string, error)
	AddExternalID(ctx context.Context, personID int64, provider, externalID string) error
}

// NamedPerson is one person a source's search found.
type NamedPerson struct{ ID, Name string }

// LinkByName gives a person no source knew by id the one the search finds under exactly their name, so a follow works
// for anyone a library credits; several of the name are not guessed between.
func LinkByName(
	ctx context.Context, people LinkablePeople, personID int64, provider string,
	search func(ctx context.Context, name string) ([]NamedPerson, error),
) (string, bool, error) {
	name, err := people.Name(ctx, personID)
	if err != nil || strings.TrimSpace(name) == "" {
		return "", false, err
	}
	hits, err := search(ctx, name)
	if err != nil {
		return "", false, err
	}
	var same []string
	for _, hit := range hits {
		if titlekey.Fold(hit.Name, titlekey.Compact) == titlekey.Fold(name, titlekey.Compact) {
			same = append(same, hit.ID)
		}
	}
	if len(same) != 1 {
		return "", false, nil
	}
	if err := people.AddExternalID(ctx, personID, provider, same[0]); err != nil {
		return "", false, err
	}
	return same[0], true, nil
}
