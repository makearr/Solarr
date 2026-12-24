package app

import (
	"context"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/store"
)

// databaseInspector satisfies apiserver.DatabaseInspector over the open databases.
type databaseInspector struct{ stores []*store.Store }

func (p *process) databaseFacts() databaseInspector {
	return databaseInspector{stores: []*store.Store{p.library, p.settings, p.jobs, p.statistics, p.metadata}}
}

func (d databaseInspector) Databases(ctx context.Context) []apiserver.DatabaseFacts {
	var out []apiserver.DatabaseFacts
	for _, each := range d.stores {
		if each == nil {
			continue
		}
		facts := apiserver.DatabaseFacts{Name: each.Name()}
		if err := each.Read().QueryRowContext(ctx,
			"SELECT page_count * page_size FROM pragma_page_count(), pragma_page_size()").Scan(&facts.Bytes); err != nil {
			facts.Check = err.Error()
		} else if err := each.Read().QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&facts.Check); err != nil {
			facts.Check = err.Error()
		}
		out = append(out, facts)
	}
	return out
}
