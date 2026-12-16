package library

import (
	"context"
	"database/sql"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// aliasSourceLocalized marks an alias that is the spelling a person had before their name followed the metadata language.
const aliasSourceLocalized = "localized"

// LocalizeName gives a person the provider's spelling of their name in the metadata language and keeps the old spelling
// as an alias, so a search by either finds them; a name a person typed is never replaced.
func (p People) LocalizeName(ctx context.Context, personID int64, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	return p.store.Write(ctx, store.PrioBulk, func(ctx context.Context, tx *sql.Tx) error {
		queries := librarydb.New(tx)
		person, err := queries.GetPerson(ctx, personID)
		if err != nil || person.NameLocked != 0 || person.Name == name {
			return err
		}
		if err := queries.AddPersonAlias(ctx, librarydb.AddPersonAliasParams{
			PersonID: personID, Alias: person.Name, Normalized: normalizedAlias(person.Name), Source: aliasSourceLocalized,
		}); err != nil {
			return err
		}
		return queries.RenamePersonFromProvider(ctx, librarydb.RenamePersonFromProviderParams{Name: name, ID: personID})
	})
}
