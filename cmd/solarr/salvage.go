package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/config"
	"github.com/makearr/Solarr/internal/platform/fsx"
	"github.com/makearr/Solarr/migrations"
)

// runSalvage rebuilds a damaged library.db from what can still be read; serve does the same by itself when no backup
// will do. The server must be stopped.
func runSalvage(args []string, out, errOut io.Writer) error {
	flags := flag.NewFlagSet("salvage", flag.ContinueOnError)
	flags.SetOutput(errOut)
	configPath := flags.String("config", defaultConfigPath(), "path to config.yml")
	if err := flags.Parse(args); err != nil {
		return err
	}
	fsys := fsx.NewOS()
	loaded, err := config.Load(fsys, *configPath)
	if err != nil {
		return err
	}
	if err := config.CheckDirectories(fsys, loaded).OrNil(); err != nil {
		return err
	}
	report, err := store.Salvage(context.Background(), clock.NewSystem(), store.Config{
		Name: "library", Path: filepath.Join(loaded.Paths.DBDir, "library.db"), FS: fsys, Logger: slog.New(slog.DiscardHandler),
		BusyTimeout: loaded.Database.BusyTimeout.AsDuration(), PageSize: loaded.Database.PageSize, CacheSizeKB: loaded.Database.CacheSizeKB,
	}, filepath.Join(loaded.Paths.DBDir, "recovery"), func(ctx context.Context, s *store.Store, scratch string) error {
		owner, err := migrations.Library()
		if err != nil {
			return err
		}
		return store.Migrate(ctx, s, scratch, owner)
	})
	if err != nil {
		return err
	}
	for _, table := range report.Tables {
		if table.Damaged {
			expected := "unknown"
			if table.Expected >= 0 {
				expected = fmt.Sprint(table.Expected)
			}
			if _, err := fmt.Fprintf(out, "%s: kept %d of %s rows\n", table.Name, table.Copied, expected); err != nil {
				return err
			}
		}
	}
	lost, uncounted := report.Lost()
	more := ""
	if uncounted {
		more = " (and more that cannot be counted)"
	}
	_, err = fmt.Fprintf(out, "library.db rebuilt, %d rows lost%s; the damaged files are kept in %s\n", lost, more, report.Kept)
	return err
}
