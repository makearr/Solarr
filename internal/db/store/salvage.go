package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// ErrHealthy refuses a salvage of a database that passes its check: a healthy database is never replaced.
var ErrHealthy = errors.New("store: the database is healthy, nothing to salvage")

// ErrNothingSalvaged means not one row could be read, so the damaged database stays where it is.
var ErrNothingSalvaged = errors.New("store: no row could be read from the damaged database")

// ErrSalvageSpace means the disk cannot hold the copies and the new database a salvage writes.
var ErrSalvageSpace = errors.New("store: not enough free space to salvage")

// salvageCopies is what an attempt writes, in sizes of the damaged files: the kept copy, the working copy, the new database.
const salvageCopies = 3

// SalvagedTable is what one table kept. Expected is -1 when the damaged database could not count its own rows.
type SalvagedTable struct {
	Name             string
	Copied, Expected int64
	// Damaged says reading the table failed somewhere, so rows may be missing even when the count is unknown.
	Damaged bool
	// Removed is the rows read but dropped because what they belong to was lost.
	Removed int64
}

// SalvageReport says what a salvage kept and where the untouched damaged files are.
type SalvageReport struct {
	Database string
	// Kept holds the damaged database and its log files as they were.
	Kept string
	// Replaced is where the damaged database went when the salvaged one took its place.
	Replaced string
	Tables   []SalvagedTable
}

// Lost sums the rows known to be gone, and says whether any table's loss cannot be counted.
func (r SalvageReport) Lost() (rows int64, uncounted bool) {
	for _, table := range r.Tables {
		switch {
		case table.Expected >= table.Copied:
			rows += table.Expected - table.Copied
		default:
			rows += table.Removed
			uncounted = uncounted || table.Damaged
		}
	}
	return rows, uncounted
}

const (
	salvagingSuffix = ".salvaging"
	salvagePage     = 200
)

// Migrator brings an empty database to the current schema; scratch takes the copy a migration run makes first.
type Migrator func(ctx context.Context, s *Store, scratch string) error

// Rebuilder fills the tables derived from others, which the copy leaves stale because triggers do not run during it.
type Rebuilder func(ctx context.Context, s *Store) error

// Salvage rebuilds a damaged database that no backup can replace: the damaged files are kept raw under recoveryDir, a
// fresh database is built by migrate, every readable row is copied into it, rebuild (which may be nil) restores what is
// derived from them, and only then does it take the place of the damaged one. The database must not be open.
func Salvage(ctx context.Context, c clock.Clock, config Config, recoveryDir string, migrate Migrator, rebuild Rebuilder) (report SalvageReport, err error) {
	config = config.withDefaults()
	report = SalvageReport{Database: config.Name}

	switch err := probeExisting(ctx, config); {
	case err == nil:
		return report, fmt.Errorf("store %s: %w", config.Name, ErrHealthy)
	case !errors.Is(err, ErrCorrupt):
		return report, err
	}

	_, statErr := config.FS.Stat(recoveryDir)
	createdRecoveryDir := errors.Is(statErr, fs.ErrNotExist)
	report.Kept, err = unusedFolder(config.FS, recoveryDir, strings.ReplaceAll(c.Now().UTC().Format("2006-01-02T15:04:05Z"), ":", "-"))
	if err != nil {
		return report, err
	}
	work := filepath.Join(report.Kept, "work")
	// A restart loop must not fill the disk: working copies always go, and a failed attempt leaves nothing behind.
	defer func() {
		_, _ = fsx.RemoveTree(config.FS, work)
		if err == nil {
			return
		}
		// Without the database in place the kept copy may be the only one.
		if _, stat := config.FS.Stat(config.Path); stat != nil {
			return
		}
		_, _ = fsx.RemoveTree(config.FS, report.Kept)
		report.Kept = ""
		if createdRecoveryDir {
			_ = config.FS.Remove(recoveryDir)
		}
	}()
	if err := config.FS.MkdirAll(work, 0o700); err != nil {
		return report, fmt.Errorf("store %s: create %s: %w", config.Name, work, err)
	}
	if err := checkSalvageSpace(config, report.Kept); err != nil {
		return report, err
	}
	name := filepath.Base(config.Path)
	for _, suffix := range append([]string{""}, walSuffixes...) {
		for _, directory := range []string{report.Kept, work} {
			if err := copyIfPresent(config.FS, config.Path+suffix, filepath.Join(directory, name+suffix)); err != nil {
				return report, fmt.Errorf("store %s: keep the damaged files: %w", config.Name, err)
			}
		}
	}

	fresh := config
	fresh.Path += salvagingSuffix
	if err := removeDatabase(config.FS, fresh.Path); err != nil {
		return report, err
	}
	defer func() { _ = removeDatabase(config.FS, fresh.Path) }()
	if err := buildEmpty(ctx, c, fresh, filepath.Join(work, "empty"), migrate); err != nil {
		return report, fmt.Errorf("store %s: build the empty database: %w", config.Name, err)
	}

	tables, err := copyRows(ctx, filepath.Join(work, name), fresh.Path)
	report.Tables = tables
	if err != nil {
		return report, fmt.Errorf("store %s: salvage: %w", config.Name, err)
	}
	var copied int64
	for _, table := range tables {
		copied += table.Copied
	}
	if copied == 0 {
		return report, fmt.Errorf("store %s: %w", config.Name, ErrNothingSalvaged)
	}
	if rebuild != nil {
		if err := rebuildDerived(ctx, c, fresh, rebuild); err != nil {
			return report, fmt.Errorf("store %s: rebuild derived tables: %w", config.Name, err)
		}
	}
	if err := VerifyFile(ctx, config.FS, config.Name, fresh.Path); err != nil {
		return report, fmt.Errorf("store %s: the salvaged database is not sound: %w", config.Name, err)
	}

	report.Replaced, err = swapIn(c, config, fresh.Path)
	if err != nil {
		return report, err
	}
	for _, table := range tables {
		if table.Damaged || table.Removed > 0 {
			config.Logger.Warn("salvaged table lost rows", slog.String("database", config.Name),
				slog.String("table", table.Name), slog.Int64("copied", table.Copied), slog.Int64("expected", table.Expected),
				slog.Int64("removed_without_parent", table.Removed))
		}
	}
	return report, nil
}

// unusedFolder is parent/stamp, numbered when an attempt of the same second already took it.
func unusedFolder(fsys fsx.FS, parent, stamp string) (string, error) {
	path := filepath.Join(parent, stamp)
	for n := 2; ; n++ {
		_, err := fsys.Stat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return path, nil
		}
		if err != nil {
			return "", fmt.Errorf("store: check %q: %w", path, err)
		}
		path = filepath.Join(parent, stamp+"-"+strconv.Itoa(n))
	}
}

func checkSalvageSpace(config Config, directory string) error {
	var size int64
	for _, suffix := range append([]string{""}, walSuffixes...) {
		info, err := config.FS.Stat(config.Path + suffix)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("store %s: size of the damaged files: %w", config.Name, err)
		}
		size += info.Size
	}
	_, free, err := config.FS.DiskUsage(directory)
	if err != nil {
		return fmt.Errorf("store %s: free space in %q: %w", config.Name, directory, err)
	}
	if need := size * salvageCopies; free < need {
		return fmt.Errorf("store %s: %w: %d bytes are needed in %q and %d are free", config.Name, ErrSalvageSpace,
			need, directory, free)
	}
	return nil
}

func rebuildDerived(ctx context.Context, c clock.Clock, config Config, rebuild Rebuilder) error {
	opened, err := Open(ctx, c, config)
	if err != nil {
		return err
	}
	err = rebuild(ctx, opened)
	return errors.Join(err, opened.Close())
}

// probeExisting is probe with the full check, and a missing database is an error rather than a fresh install.
func probeExisting(ctx context.Context, config Config) error {
	if _, err := config.FS.Stat(config.Path); err != nil {
		return fmt.Errorf("store %s: %w", config.Name, err)
	}
	return probe(ctx, config, true)
}

func copyIfPresent(fsys fsx.FS, from, to string) error {
	source, err := fsys.Open(from)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = source.Close() }()
	return fsx.WriteAtomicSecret(fsys, to, func(w io.Writer) error {
		_, err := io.Copy(w, source)
		return err
	})
}

func removeDatabase(fsys fsx.FS, path string) error {
	if err := fsys.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("store: remove %q: %w", path, err)
	}
	return removeLog(fsys, path)
}

func buildEmpty(ctx context.Context, c clock.Clock, config Config, scratch string, migrate Migrator) error {
	if err := config.FS.MkdirAll(scratch, 0o700); err != nil {
		return err
	}
	opened, err := Open(ctx, c, config)
	if err != nil {
		return err
	}
	err = migrate(ctx, opened, scratch)
	return errors.Join(err, opened.Close())
}

// copyRows fills the empty database at to with what can be read from the one at from. Triggers are dropped meanwhile,
// so a copied row is not counted twice by the bookkeeping they keep, and put back afterwards.
func copyRows(ctx context.Context, from, to string) ([]SalvagedTable, error) {
	source, err := sql.Open(driverName, fileURI(from))
	if err != nil {
		return nil, err
	}
	defer func() { _ = source.Close() }()
	source.SetMaxOpenConns(1)
	target, err := sql.Open(driverName, fileURI(to))
	if err != nil {
		return nil, err
	}
	defer func() { _ = target.Close() }()
	// One connection, so the pragma holds for every statement: rows arrive in no order a foreign key could follow.
	target.SetMaxOpenConns(1)
	if _, err := target.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
		return nil, err
	}

	triggers, err := pairs(ctx, target, "SELECT name, sql FROM sqlite_master WHERE type = 'trigger'")
	if err != nil {
		return nil, err
	}
	for _, trigger := range triggers {
		if _, err := target.ExecContext(ctx, "DROP TRIGGER "+quoted(trigger[0])); err != nil {
			return nil, err
		}
	}
	tables, err := pairs(ctx, target, `SELECT name, CASE WHEN wr THEN 'without rowid' ELSE '' END FROM pragma_table_list
		WHERE schema = 'main' AND type = 'table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\' AND name <> 'schema_migrations' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	var copied []SalvagedTable
	for _, table := range tables {
		result, err := copyTable(ctx, source, target, table[0], table[1] != "")
		if err != nil {
			return copied, fmt.Errorf("table %s: %w", table[0], err)
		}
		copied = append(copied, result)
	}
	if err := raiseHighWater(ctx, target); err != nil {
		return copied, fmt.Errorf("keep lost ids unused: %w", err)
	}
	removed, err := dropDangling(ctx, target)
	if err != nil {
		return copied, fmt.Errorf("resolve references to lost rows: %w", err)
	}
	for i := range copied {
		copied[i].Removed = removed[copied[i].Name]
		copied[i].Copied -= copied[i].Removed
	}
	for _, trigger := range triggers {
		if _, err := target.ExecContext(ctx, trigger[1]); err != nil {
			return copied, err
		}
	}
	_, err = target.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)")
	return copied, err
}

func pairs(ctx context.Context, db *sql.DB, query string, arguments ...any) ([][2]string, error) {
	rows, err := db.QueryContext(ctx, query, arguments...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out [][2]string
	for rows.Next() {
		var pair [2]string
		if err := rows.Scan(&pair[0], &pair[1]); err != nil {
			return nil, err
		}
		out = append(out, pair)
	}
	return out, rows.Err()
}

func quoted(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

// columns lists a table's stored columns; generated and hidden ones are not written.
func columns(ctx context.Context, db *sql.DB, table string) ([]string, error) {
	found, err := pairs(ctx, db, "SELECT name, '' FROM pragma_table_xinfo(?) WHERE hidden = 0 ORDER BY cid", table)
	names := make([]string, 0, len(found))
	for _, column := range found {
		names = append(names, column[0])
	}
	return names, err
}

// copyTable copies the columns both databases have. A table the damaged one lacks or cannot describe keeps the rows the
// migrations seeded. Only a failure to write the new database is an error; a failure to read the old one is a loss.
func copyTable(ctx context.Context, source, target *sql.DB, table string, withoutRowid bool) (SalvagedTable, error) {
	result := SalvagedTable{Name: table, Expected: -1}
	wanted, err := columns(ctx, target, table)
	if err != nil {
		return result, err
	}
	present, err := columns(ctx, source, table)
	if err != nil || len(present) == 0 {
		result.Damaged = err != nil
		return result, nil //nolint:nilerr // an unreadable table is a loss to report, not a reason to stop
	}
	var shared []string
	for _, column := range wanted {
		if slices.Contains(present, column) {
			shared = append(shared, quoted(column))
		}
	}
	// A count is often answered from an index the damage spared.
	var expected int64
	if err := source.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+quoted(table)).Scan(&expected); err == nil {
		result.Expected = expected
	}
	if _, err := target.ExecContext(ctx, "DELETE FROM "+quoted(table)); err != nil {
		return result, err
	}
	insert := "INSERT OR REPLACE INTO " + quoted(table) + " (" + strings.Join(shared, ", ") + ") VALUES (" +
		strings.TrimSuffix(strings.Repeat("?, ", len(shared)), ", ") + ")"

	writer := &rowWriter{target: target, insert: insert}
	if withoutRowid {
		err = readBothWays(ctx, source, table, shared, writer)
	} else {
		err = readByRowid(ctx, source, table, shared, writer)
	}
	if err == nil {
		err = writer.flush(ctx)
	}
	if err != nil {
		return result, err
	}
	if err := target.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+quoted(table)).Scan(&result.Copied); err != nil {
		return result, err
	}
	result.Damaged = writer.damaged || (result.Expected >= 0 && result.Copied < result.Expected)
	return result, nil
}

// rowWriter inserts read rows in chunks, one transaction each.
type rowWriter struct {
	target  *sql.DB
	insert  string
	pending [][]any
	damaged bool
}

func (w *rowWriter) add(ctx context.Context, row []any) error {
	w.pending = append(w.pending, row)
	if len(w.pending) < salvagePage {
		return nil
	}
	return w.flush(ctx)
}

func (w *rowWriter) flush(ctx context.Context) error {
	if len(w.pending) == 0 {
		return nil
	}
	tx, err := w.target.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, row := range w.pending {
		if _, err := tx.ExecContext(ctx, w.insert, row...); err != nil {
			return err
		}
	}
	w.pending = w.pending[:0]
	return tx.Commit()
}

// readPage hands every row the query answers to visit until the rows end or reading fails; readErr is that failure.
func readPage(ctx context.Context, db *sql.DB, width int, query string, arguments []any, visit func([]any) error) (read int, readErr, err error) {
	rows, readErr := db.QueryContext(ctx, query, arguments...)
	if readErr != nil {
		return 0, readErr, ctx.Err()
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		row := make([]any, width)
		pointers := make([]any, width)
		for i := range row {
			pointers[i] = &row[i]
		}
		if readErr := rows.Scan(pointers...); readErr != nil {
			return read, readErr, ctx.Err()
		}
		if err := visit(row); err != nil {
			return read, nil, err
		}
		read++
	}
	return read, rows.Err(), ctx.Err()
}

// readByRowid walks a rowid table upwards and, where a page cannot be read, leaps ahead by growing steps until reading
// works again, then closes in on the first readable row.
func readByRowid(ctx context.Context, source *sql.DB, table string, shared []string, writer *rowWriter) error {
	query := "SELECT rowid, " + strings.Join(shared, ", ") + " FROM " + quoted(table) + " WHERE rowid > ? ORDER BY rowid LIMIT ?"
	const end = int64(1) << 62
	after := -end
	next := func(from int64, limit int, visit func([]any) error) (int, error, error) {
		return readPage(ctx, source, len(shared)+1, query, []any{from, limit}, visit)
	}
	for {
		read, readErr, err := next(after, salvagePage, func(row []any) error {
			id, ok := row[0].(int64)
			if !ok {
				return fmt.Errorf("rowid of %s is no number", table)
			}
			after = id
			return writer.add(ctx, row[1:])
		})
		if err != nil {
			return err
		}
		if readErr == nil {
			if read == 0 {
				return nil
			}
			continue
		}
		writer.damaged = true
		if read > 0 {
			continue
		}
		// Nothing readable right after this row: find how far to leap, then the smallest leap that reads.
		readable := func(from int64) (bool, error) {
			_, readErr, err := next(from, 1, func([]any) error { return nil })
			return readErr == nil, err
		}
		bad, good := after, int64(0)
		found := false
		for step := int64(1); step < end; step *= 2 {
			from := max(after, 0) + step
			ok, err := readable(from)
			if err != nil {
				return err
			}
			if ok {
				good, found = from, true
				break
			}
			bad = from
		}
		if !found {
			return nil
		}
		for good-bad > 1 {
			middle := bad + (good-bad)/2
			ok, err := readable(middle)
			if err != nil {
				return err
			}
			if ok {
				good = middle
			} else {
				bad = middle
			}
		}
		after = good
	}
}

// readBothWays reads a table without rowids from its start and from its end, which reaches the rows on both sides of
// one damaged stretch.
func readBothWays(ctx context.Context, source *sql.DB, table string, shared []string, writer *rowWriter) error {
	keys, err := pairs(ctx, source, "SELECT name, '' FROM pragma_table_info(?) WHERE pk > 0 ORDER BY pk", table)
	if err != nil || len(keys) == 0 {
		writer.damaged = true
		return ctx.Err()
	}
	for _, direction := range []string{" ASC", " DESC"} {
		order := make([]string, len(keys))
		for i, key := range keys {
			order[i] = quoted(key[0]) + direction
		}
		query := "SELECT " + strings.Join(shared, ", ") + " FROM " + quoted(table) + " ORDER BY " + strings.Join(order, ", ")
		_, readErr, err := readPage(ctx, source, len(shared), query, nil, func(row []any) error { return writer.add(ctx, row) })
		if err != nil {
			return err
		}
		if readErr == nil {
			return nil
		}
		writer.damaged = true
	}
	return nil
}

// raiseHighWater keeps the ids of lost rows from being handed out again: the other databases still refer to them.
func raiseHighWater(ctx context.Context, target *sql.DB) error {
	var present int
	if err := target.QueryRowContext(ctx, "SELECT COUNT(*) FROM pragma_table_list WHERE name = 'id_high_water'").
		Scan(&present); err != nil || present == 0 {
		return err
	}
	// Each tracked table's own ids, and every column that refers to them.
	sources, err := pairs(ctx, target, "SELECT name, name || char(0) || 'id' FROM id_high_water UNION ALL "+
		`SELECT f."table", m.name || char(0) || f."from" FROM sqlite_master m, pragma_foreign_key_list(m.name) f
		WHERE m.type = 'table' AND f."table" IN (SELECT name FROM id_high_water)`)
	if err != nil {
		return err
	}
	for _, source := range sources {
		table, column, _ := strings.Cut(source[1], "\x00")
		if _, err := target.ExecContext(ctx, "UPDATE id_high_water SET value = MAX(value, COALESCE((SELECT MAX("+
			quoted(column)+") FROM "+quoted(table)+"), 0)) WHERE name = ?", source[0]); err != nil {
			return err
		}
	}
	return nil
}

// reference is one foreign key that rows break.
type reference struct {
	child, parent string
	id            int
}

// dropDangling resolves every row left referring to a lost one the way the schema says: ON DELETE SET NULL empties the
// column, anything else removes the row. It repeats until nothing dangles, and answers the rows removed per table.
func dropDangling(ctx context.Context, target *sql.DB) (map[string]int64, error) {
	removed := map[string]int64{}
	for {
		broken, err := brokenReferences(ctx, target)
		if err != nil || len(broken) == 0 {
			return removed, err
		}
		var changed int64
		for _, each := range broken {
			dangling, assignments, setNull, err := each.condition(ctx, target)
			if err != nil {
				return removed, err
			}
			if setNull {
				// A row a constraint keeps from being emptied is removed by the next round.
				emptied, err := affected(ctx, target, "UPDATE OR IGNORE "+quoted(each.child)+" SET "+assignments+" WHERE "+dangling)
				if err != nil {
					return removed, err
				}
				if emptied > 0 {
					changed += emptied
					continue
				}
			}
			count, err := affected(ctx, target, "DELETE FROM "+quoted(each.child)+" WHERE "+dangling)
			if err != nil {
				return removed, err
			}
			removed[each.child] += count
			changed += count
		}
		if changed == 0 {
			return removed, fmt.Errorf("%d references stay broken", len(broken))
		}
	}
}

func brokenReferences(ctx context.Context, target *sql.DB) ([]reference, error) {
	rows, err := target.QueryContext(ctx, `SELECT DISTINCT "table", parent, fkid FROM pragma_foreign_key_check`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var broken []reference
	for rows.Next() {
		var found reference
		if err := rows.Scan(&found.child, &found.parent, &found.id); err != nil {
			return nil, err
		}
		broken = append(broken, found)
	}
	return broken, rows.Err()
}

// condition matches the child rows whose parent is gone; rows are matched by value, so tables without rowids work too.
func (r reference) condition(ctx context.Context, target *sql.DB) (dangling, assignments string, setNull bool, err error) {
	columns, err := pairs(ctx, target, `SELECT "from", COALESCE("to", '') FROM pragma_foreign_key_list(?) WHERE id = ?
		ORDER BY seq`, r.child, r.id)
	if err != nil {
		return "", "", false, err
	}
	// A key that names no column refers to the parent's primary key.
	primary, err := pairs(ctx, target, "SELECT name, '' FROM pragma_table_info(?) WHERE pk > 0 ORDER BY pk", r.parent)
	if err != nil {
		return "", "", false, err
	}
	var present, matches, empties []string
	for i, column := range columns {
		to := column[1]
		if to == "" && i < len(primary) {
			to = primary[i][0]
		}
		from := quoted(r.child) + "." + quoted(column[0])
		present = append(present, from+" IS NOT NULL")
		matches = append(matches, "parent."+quoted(to)+" = "+from)
		empties = append(empties, quoted(column[0])+" = NULL")
	}
	var onDelete string
	if err := target.QueryRowContext(ctx, "SELECT on_delete FROM pragma_foreign_key_list(?) WHERE id = ? AND seq = 0",
		r.child, r.id).Scan(&onDelete); err != nil {
		return "", "", false, err
	}
	dangling = strings.Join(present, " AND ") + " AND NOT EXISTS (SELECT 1 FROM " + quoted(r.parent) +
		" AS parent WHERE " + strings.Join(matches, " AND ") + ")"
	return dangling, strings.Join(empties, ", "), onDelete == "SET NULL", nil
}

func affected(ctx context.Context, target *sql.DB, statement string) (int64, error) {
	result, err := target.ExecContext(ctx, statement)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
