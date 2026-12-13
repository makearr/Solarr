package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/db/store"
	"github.com/makearr/Solarr/internal/db/store/gen/librarydb"
)

// ErrUnmergeRefused is an unmerge of a merge that is not in the log, was already undone, or whose kept work is gone.
var ErrUnmergeRefused = errors.New("library: this merge cannot be undone")

// snapshotTable is the rows of one table that belonged to the dropped work, as column maps.
type snapshotTable struct {
	Table   string
	Columns []string
	Key     []string
	Rows    []map[string]any
}

type workSnapshot struct {
	Work   map[string]any
	Tables []snapshotTable
	// KeepHad are the rows the kept work already owned in each table where work_id is part of the key, as encoded keys:
	// a moved row cannot be told from one of these afterwards.
	KeepHad map[string][]string
}

// MergeWorkRevertibly is MergeWork that first records every row the dropped work owns (any table with a work_id column,
// found from the schema, so a table added later is covered), so UnmergeWork can put the work back. It answers the
// log entry's id.
func (i Identity) MergeWorkRevertibly(ctx context.Context, dropID, keepID int64, reason string) (WorkMerge, int64, error) {
	var logID int64
	var merged WorkMerge
	err := i.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		snapshot, title, err := snapshotWork(ctx, tx, dropID, keepID)
		if err != nil {
			return err
		}
		encoded, err := json.Marshal(snapshot)
		if err != nil {
			return fmt.Errorf("encode snapshot: %w", err)
		}
		answer, err := tx.ExecContext(ctx,
			`INSERT INTO work_merge_log (drop_id, keep_id, drop_title, reason, merged_at, snapshot) VALUES (?, ?, ?, ?, ?, ?)`,
			dropID, keepID, title, reason, i.store.Now().Unix(), string(encoded))
		if err != nil {
			return fmt.Errorf("log the merge: %w", err)
		}
		if logID, err = answer.LastInsertId(); err != nil {
			return err
		}
		merged, err = i.mergeWorkIn(ctx, tx, dropID, keepID)
		return err
	})
	if err != nil {
		return WorkMerge{}, 0, fmt.Errorf("library: merge work %d into %d: %w", dropID, keepID, err)
	}
	return merged, logID, nil
}

// UnmergeWork undoes one logged merge: the dropped work comes back under its id with every row it owned (rows the merge
// moved go back to it, rows it folded into the kept work's own are restored beside them), and the title alias the merge
// added to the kept work is removed.
func (i Identity) UnmergeWork(ctx context.Context, logID int64) (int64, error) {
	var restored int64
	err := i.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		var dropID, keepID int64
		var title, encoded string
		var reverted sql.NullInt64
		err := tx.QueryRowContext(ctx, `SELECT drop_id, keep_id, drop_title, reverted_at, snapshot FROM work_merge_log WHERE id = ?`, logID).
			Scan(&dropID, &keepID, &title, &reverted, &encoded)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && reverted.Valid) {
			return ErrUnmergeRefused
		}
		if err != nil {
			return err
		}
		var kept int64
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM work WHERE id = ?`, keepID).Scan(&kept); err != nil || kept == 0 {
			return errors.Join(ErrUnmergeRefused, err)
		}
		var taken int64
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM work WHERE id = ?`, dropID).Scan(&taken); err != nil || taken > 0 {
			return errors.Join(ErrUnmergeRefused, err)
		}
		snapshot, err := decodeSnapshot(encoded)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `PRAGMA defer_foreign_keys = ON`); err != nil {
			return err
		}
		if err := insertRow(ctx, tx, "work", snapshot.Work); err != nil {
			return fmt.Errorf("work: %w", err)
		}
		for _, table := range snapshot.Tables {
			for _, row := range table.Rows {
				if err := restoreRow(ctx, tx, table, row, dropID, keepID, snapshot.KeepHad[table.Table]); err != nil {
					return fmt.Errorf("%s: %w", table.Table, err)
				}
				restored++
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM work_title WHERE work_id = ? AND source = 'merge' AND title = ?`, keepID, title); err != nil {
			return fmt.Errorf("title alias: %w", err)
		}
		_, err = tx.ExecContext(ctx, `UPDATE work_merge_log SET reverted_at = ? WHERE id = ?`, i.store.Now().Unix(), logID)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("library: unmerge %d: %w", logID, err)
	}
	return restored, nil
}

// workTables are the tables with a work_id column, with their columns and primary key, read from the schema.
func workTables(ctx context.Context, tx *sql.Tx) ([]snapshotTable, error) {
	names, err := workTableNames(ctx, tx)
	if err != nil {
		return nil, err
	}
	tables := make([]snapshotTable, len(names))
	for at, name := range names {
		tables[at] = snapshotTable{Table: name}
		if err := readColumns(ctx, tx, &tables[at]); err != nil {
			return nil, err
		}
	}
	return tables, nil
}

func workTableNames(ctx context.Context, tx *sql.Tx) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT m.name FROM sqlite_master m
		WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite_%' AND m.name <> 'work_merge_log' AND m.name <> 'work'
		  AND EXISTS (SELECT 1 FROM pragma_table_info(m.name) WHERE name = 'work_id') ORDER BY m.name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

func readColumns(ctx context.Context, tx *sql.Tx, table *snapshotTable) error {
	rows, err := tx.QueryContext(ctx, `SELECT name, pk FROM pragma_table_info(?) ORDER BY cid`, table.Table)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name string
		var pk int
		if err := rows.Scan(&name, &pk); err != nil {
			return err
		}
		table.Columns = append(table.Columns, name)
		if pk > 0 {
			table.Key = append(table.Key, name)
		}
	}
	return rows.Err()
}

func snapshotWork(ctx context.Context, tx *sql.Tx, workID, keepID int64) (workSnapshot, string, error) {
	snapshot := workSnapshot{KeepHad: map[string][]string{}}
	row, err := readRows(ctx, tx, "work", "id", workID)
	if err != nil || len(row) != 1 {
		return snapshot, "", errors.Join(sql.ErrNoRows, err)
	}
	snapshot.Work = row[0]
	title, _ := row[0]["canonical_title"].(string)
	tables, err := workTables(ctx, tx)
	if err != nil {
		return snapshot, "", err
	}
	for _, table := range tables {
		rows, err := readRows(ctx, tx, table.Table, "work_id", workID)
		if err != nil {
			return snapshot, "", fmt.Errorf("%s: %w", table.Table, err)
		}
		if len(rows) == 0 {
			continue
		}
		table.Rows = rows
		snapshot.Tables = append(snapshot.Tables, table)
		if slices.Contains(table.Key, "work_id") {
			held, err := readRows(ctx, tx, table.Table, "work_id", keepID)
			if err != nil {
				return snapshot, "", fmt.Errorf("%s: %w", table.Table, err)
			}
			for _, one := range held {
				snapshot.KeepHad[table.Table] = append(snapshot.KeepHad[table.Table], keyOf(table, one, "work_id"))
			}
		}
	}
	if err := addChildRows(ctx, tx, &snapshot); err != nil {
		return snapshot, "", err
	}
	return snapshot, title, nil
}

// addChildRows follows foreign keys from the snapshotted tables to the tables that hang off their rows (the files a
// wanted item holds, the parts an edition has), so what a merge folded away or repointed can be restored too.
func addChildRows(ctx context.Context, tx *sql.Tx, snapshot *workSnapshot) error {
	have := map[string]bool{}
	for _, table := range snapshot.Tables {
		have[table.Table] = true
	}
	for at := 0; at < len(snapshot.Tables); at++ {
		parent := snapshot.Tables[at]
		if len(parent.Key) != 1 {
			continue
		}
		var ids []int64
		for _, row := range parent.Rows {
			if id, ok := row[parent.Key[0]].(int64); ok {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			continue
		}
		children, err := childTables(ctx, tx, parent.Table, parent.Key[0])
		if err != nil {
			return err
		}
		for _, child := range children {
			if have[child.Table] {
				continue
			}
			var rows []map[string]any
			for _, id := range ids {
				found, err := readRows(ctx, tx, child.Table, child.column, id)
				if err != nil {
					return fmt.Errorf("%s: %w", child.Table, err)
				}
				rows = append(rows, found...)
			}
			if len(rows) == 0 {
				continue
			}
			have[child.Table] = true
			child.Rows = rows
			snapshot.Tables = append(snapshot.Tables, child.snapshotTable)
		}
	}
	return nil
}

type childTable struct {
	snapshotTable
	column string
}

// childTables are the tables with a foreign key to parent(key), with their columns and primary key.
func childTables(ctx context.Context, tx *sql.Tx, parent, key string) ([]childTable, error) {
	rows, err := tx.QueryContext(ctx, `SELECT m.name, f."from" FROM sqlite_master m, pragma_foreign_key_list(m.name) f
		WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite_%' AND m.name <> 'work_merge_log' AND f."table" = ? AND f."to" = ? ORDER BY m.name`, parent, key)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var found []childTable
	for rows.Next() {
		var child childTable
		if err := rows.Scan(&child.Table, &child.column); err != nil {
			return nil, err
		}
		found = append(found, child)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for at := range found {
		if err := readColumns(ctx, tx, &found[at].snapshotTable); err != nil {
			return nil, err
		}
	}
	return found, nil
}

// readRows reads the table's rows whose column equals value as column maps.
func readRows(ctx context.Context, tx *sql.Tx, table, column string, value int64) ([]map[string]any, error) {
	rows, err := tx.QueryContext(ctx, `SELECT * FROM `+table+` WHERE `+column+` = ?`, value)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for rows.Next() {
		values := make([]any, len(names))
		pointers := make([]any, len(names))
		for at := range values {
			pointers[at] = &values[at]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, err
		}
		entry := make(map[string]any, len(names))
		for at, name := range names {
			if blob, ok := values[at].([]byte); ok {
				values[at] = string(blob)
			}
			entry[name] = values[at]
		}
		out = append(out, entry)
	}
	return out, rows.Err()
}

func insertRow(ctx context.Context, tx *sql.Tx, table string, row map[string]any) error {
	names := make([]string, 0, len(row))
	marks := make([]string, 0, len(row))
	values := make([]any, 0, len(row))
	for name, value := range row {
		names = append(names, name)
		marks = append(marks, "?")
		values = append(values, value)
	}
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO `+table+` (`+strings.Join(names, ", ")+`) VALUES (`+strings.Join(marks, ", ")+`)`, values...)
	return err
}

func keyOf(table snapshotTable, row map[string]any, except string) string {
	var parts []string
	for _, key := range table.Key {
		if key != except {
			parts = append(parts, fmt.Sprint(row[key]))
		}
	}
	return strings.Join(parts, "\x00")
}

// restoreRow puts a row back under the dropped work: where the merge only moved it, by pointing it back (never one the
// kept work held before); where the merge folded it away, by inserting it again without replacing anything.
func restoreRow(ctx context.Context, tx *sql.Tx, table snapshotTable, row map[string]any, dropID, keepID int64, keepHad []string) error {
	if len(table.Key) > 0 {
		owner := dropID
		if slices.Contains(table.Key, "work_id") {
			if slices.Contains(keepHad, keyOf(table, row, "work_id")) {
				return insertRow(ctx, tx, table.Table, row)
			}
			owner = keepID
		}
		if !slices.Contains(table.Key, "work_id") {
			if err := putBack(ctx, tx, table, row); err != nil {
				return err
			}
			return insertRow(ctx, tx, table.Table, row)
		}
		conditions := []string{"work_id = ?"}
		values := []any{dropID, owner}
		for _, key := range table.Key {
			if key == "work_id" {
				continue
			}
			conditions = append(conditions, key+" = ?")
			values = append(values, row[key])
		}
		if _, err := tx.ExecContext(ctx, `UPDATE `+table.Table+` SET work_id = ? WHERE `+strings.Join(conditions, " AND "), values...); err != nil {
			return err
		}
	}
	return insertRow(ctx, tx, table.Table, row)
}

// AbsorbedMerge is one merge into a work that can still be undone.
type AbsorbedMerge struct {
	ID, DroppedWorkID, MergedAt int64
	Title, Reason               string
}

// MergesInto lists the merges into the work that were not undone, newest first.
func (i Identity) MergesInto(ctx context.Context, keepID int64) ([]AbsorbedMerge, error) {
	rows, err := librarydb.New(i.store.Read()).ListWorkMergesInto(ctx, keepID)
	if err != nil {
		return nil, fmt.Errorf("library: merges into work %d: %w", keepID, err)
	}
	out := make([]AbsorbedMerge, len(rows))
	for at, row := range rows {
		out[at] = AbsorbedMerge{ID: row.ID, DroppedWorkID: row.DropID, Title: row.DropTitle, Reason: row.Reason, MergedAt: row.MergedAt}
	}
	return out, nil
}

// decodeSnapshot reads a logged snapshot with whole numbers kept whole: decoded as floats, an id of a million or more
// would print as 1e+06 and no longer match the key it was logged under.
func decodeSnapshot(encoded string) (workSnapshot, error) {
	var snapshot workSnapshot
	decoder := json.NewDecoder(strings.NewReader(encoded))
	decoder.UseNumber()
	if err := decoder.Decode(&snapshot); err != nil {
		return snapshot, fmt.Errorf("decode snapshot: %w", err)
	}
	whole := func(row map[string]any) {
		for column, value := range row {
			number, isNumber := value.(json.Number)
			if !isNumber {
				continue
			}
			if integer, err := number.Int64(); err == nil {
				row[column] = integer
			} else if fraction, err := number.Float64(); err == nil {
				row[column] = fraction
			}
		}
	}
	whole(snapshot.Work)
	for _, table := range snapshot.Tables {
		for _, row := range table.Rows {
			whole(row)
		}
	}
	return snapshot, nil
}

// putBack sets every column outside the primary key of a row the merge may have repointed back to what it was.
func putBack(ctx context.Context, tx *sql.Tx, table snapshotTable, row map[string]any) error {
	var sets, conditions []string
	var setValues, keyValues []any
	for _, column := range table.Columns {
		if slices.Contains(table.Key, column) {
			conditions = append(conditions, column+" = ?")
			keyValues = append(keyValues, row[column])
			continue
		}
		sets = append(sets, column+" = ?")
		setValues = append(setValues, row[column])
	}
	if len(sets) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE `+table.Table+` SET `+strings.Join(sets, ", ")+` WHERE `+strings.Join(conditions, " AND "), append(setValues, keyValues...)...)
	return err
}
