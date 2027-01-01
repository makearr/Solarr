package library

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// Work fields of an audiobook's readers, one name a line: who a person wants to hear, and who the held files were
// seen to be read by when imported.
const (
	WorkFieldPreferredNarrators = "preferred_narrators"
	WorkFieldHeldNarrators      = "held_narrators"
	// who read the set a replacement recycled, so a revert of it can say so again.
	workFieldReplacedNarrators = "replaced_held_narrators"
)

// provider keys of the two: a person's own, and what an import saw.
const (
	narratorChoice = "__manual__"
	narratorSeen   = "import"
)

// SetPreferredNarrators records the readers a person wants an audiobook by; none forgets the wish.
func (s Series) SetPreferredNarrators(ctx context.Context, at time.Time, workID int64, names []string) error {
	return s.setNarrators(ctx, at, workID, WorkFieldPreferredNarrators, narratorChoice, names)
}

// SetHeldNarrators records who reads the files an import just placed; none when it could not tell.
func (s Series) SetHeldNarrators(ctx context.Context, at time.Time, workID int64, names []string) error {
	return s.setNarrators(ctx, at, workID, WorkFieldHeldNarrators, narratorSeen, names)
}

// ReplaceHeldNarrators is SetHeldNarrators for an import that replaces the set, keeping who read the old one.
func (s Series) ReplaceHeldNarrators(ctx context.Context, at time.Time, workID int64, names []string) error {
	held, err := s.narratorField(ctx, workID, WorkFieldHeldNarrators)
	if err != nil {
		return err
	}
	if err := s.setNarrators(ctx, at, workID, workFieldReplacedNarrators, narratorSeen, strings.Split(held.String, "\n")); err != nil {
		return err
	}
	return s.SetHeldNarrators(ctx, at, workID, names)
}

// RestoreHeldNarrators takes back who read a replaced set once its files are back; nothing was replaced, nothing changes.
func (s Series) RestoreHeldNarrators(ctx context.Context, at time.Time, workID int64) error {
	replaced, err := s.narratorField(ctx, workID, workFieldReplacedNarrators)
	if err != nil || !replaced.Valid {
		return err
	}
	return s.setNarrators(ctx, at, workID, WorkFieldHeldNarrators, narratorSeen, strings.Split(replaced.String, "\n"))
}

func (s Series) narratorField(ctx context.Context, workID int64, field string) (sql.NullString, error) {
	fields, err := librarydb.New(s.store.Read()).ListWorkFields(ctx, workID)
	if err != nil {
		return sql.NullString{}, fmt.Errorf("library: narrators of work %d: %w", workID, err)
	}
	for _, row := range fields {
		if row.Field == field && row.Provider == narratorSeen {
			return row.Value, nil
		}
	}
	return sql.NullString{}, nil
}

func (s Series) setNarrators(ctx context.Context, at time.Time, workID int64, field, provider string, names []string) error {
	var kept []string
	for _, name := range names {
		if name = strings.Join(strings.Fields(name), " "); name != "" {
			kept = append(kept, name)
		}
	}
	err := s.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		return writeWorkFields(ctx, librarydb.New(tx), workID, librarydb.SetWorkFieldParams{
			WorkID: workID, Field: field, Provider: provider,
			Value: sql.NullString{String: strings.Join(kept, "\n"), Valid: true}, FetchedAt: at.Unix(),
		})
	})
	if err != nil {
		return fmt.Errorf("library: narrators of work %d: %w", workID, err)
	}
	return nil
}

// Narrators are the readers a person wants a work by, and those its files are read by: what an import saw, else the
// narrators the reading's source credits.
func (r SeriesReader) Narrators(ctx context.Context, workID int64, creditRole string) (preferred, held []string, err error) {
	fields, err := librarydb.New(r.store.Read()).ListWorkFields(ctx, workID)
	if err != nil {
		return nil, nil, fmt.Errorf("library: narrators of work %d: %w", workID, err)
	}
	for _, field := range fields {
		if field.Value.String == "" {
			continue
		}
		switch field.Field {
		case WorkFieldPreferredNarrators:
			preferred = strings.Split(field.Value.String, "\n")
		case WorkFieldHeldNarrators:
			held = strings.Split(field.Value.String, "\n")
		}
	}
	if len(held) > 0 {
		return preferred, held, nil
	}
	credits, err := r.credits(ctx, workID)
	if err != nil {
		return nil, nil, err
	}
	for _, credit := range credits {
		if credit.Role == creditRole {
			held = append(held, credit.Name)
		}
	}
	return preferred, held, nil
}
