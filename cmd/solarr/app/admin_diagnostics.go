package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/makearr/Solarr/internal/api/apiserver"
	"github.com/makearr/Solarr/internal/db/store"
)

// checkLimit bounds one database's check: five of them stay well inside the server's write timeout.
const checkLimit = 6 * time.Second

const quickCheck = "PRAGMA quick_check(1)"

// databaseInspector satisfies apiserver.DatabaseInspector over the open databases.
type databaseInspector struct {
	stores []*store.Store
	limit  time.Duration
	check  string
}

func (p *process) databaseFacts() databaseInspector {
	return databaseInspector{stores: []*store.Store{p.library, p.settings, p.jobs, p.statistics, p.metadata}, limit: checkLimit, check: quickCheck}
}

func (d databaseInspector) Databases(ctx context.Context) []apiserver.DatabaseFacts {
	var out []apiserver.DatabaseFacts
	for _, each := range d.stores {
		if each != nil {
			out = append(out, d.facts(ctx, each))
		}
	}
	return out
}

func (d databaseInspector) facts(ctx context.Context, each *store.Store) apiserver.DatabaseFacts {
	ctx, cancel := context.WithTimeout(ctx, d.limit)
	defer cancel()
	facts := apiserver.DatabaseFacts{Name: each.Name()}
	err := each.Read().QueryRowContext(ctx, "SELECT page_count * page_size FROM pragma_page_count(), pragma_page_size()").Scan(&facts.Bytes)
	if err == nil {
		err = each.Read().QueryRowContext(ctx, d.check).Scan(&facts.Check)
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		facts.Check = fmt.Sprintf("not finished in %g s", d.limit.Seconds())
	case err != nil:
		facts.Check = err.Error()
	}
	return facts
}
