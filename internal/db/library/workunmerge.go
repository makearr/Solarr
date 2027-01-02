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
	"github.com/makearr/Solarr/internal/identify/samework"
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
	Work map[string]any
	// Keep is the kept work's row before the merge filled it; nil in a log written before it was recorded.
	Keep   map[string]any
	Tables []snapshotTable
	// KeepHad are the rows the kept work already owned in each table where work_id is part of the key, as encoded keys:
	// a moved row cannot be told from one of these afterwards.
	KeepHad map[string][]string
	// KeepFiles are the files the kept work's own items held; nil in a log written before they were recorded.
	KeepFiles []int64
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
		for _, table := range snapshot.Tables {
			if err := dropDangling(ctx, tx, table); err != nil {
				return fmt.Errorf("%s: %w", table.Table, err)
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM work_title WHERE work_id = ? AND source = 'merge' AND title = ?`, keepID, title); err != nil {
			return fmt.Errorf("title alias: %w", err)
		}
		if err := returnItemFiles(ctx, tx, dropID, keepID, snapshot.KeepFiles); err != nil {
			return fmt.Errorf("kept items: %w", err)
		}
		if err := returnFacts(ctx, tx, snapshot, dropID, keepID); err != nil {
			return fmt.Errorf("kept facts: %w", err)
		}
		for _, workID := range []int64{dropID, keepID} {
			if err := recomputeWorkItemsTx(ctx, librarydb.New(tx), workID, i.store.Now()); err != nil {
				return fmt.Errorf("recount work %d: %w", workID, err)
			}
		}
		// Undone is a person saying these are two works: neither the pass nor a refresh folds them again.
		if err := refuseMerge(ctx, librarydb.New(tx), dropID, keepID, i.store.Now().Unix()); err != nil {
			return fmt.Errorf("remember they are two: %w", err)
		}
		_, err = tx.ExecContext(ctx, `UPDATE work_merge_log SET reverted_at = ? WHERE id = ?`, i.store.Now().Unix(), logID)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("library: unmerge %d: %w", logID, err)
	}
	return restored, nil
}

// mergedColumns are the kept work's columns a merge may fill from the dropped one.
var mergedColumns = []string{"canonical_title", "sort_title", "year", "runtime_ms", "original_language", "lead_person_id", "description"}

// returnFacts gives the kept work back its own columns where they still hold the dropped record's, and takes off the
// hearts, tags and re-spelled credits the merge added.
func returnFacts(ctx context.Context, tx *sql.Tx, snapshot workSnapshot, dropID, keepID int64) error {
	if snapshot.Keep == nil {
		return nil
	}
	current, err := readRows(ctx, tx, "work", "id", keepID)
	if err != nil || len(current) != 1 {
		return errors.Join(sql.ErrNoRows, err)
	}
	for _, column := range mergedColumns {
		now, before := current[0][column], snapshot.Keep[column]
		if now == before || now != snapshot.Work[column] {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE work SET `+column+` = ? WHERE id = ?`, before, keepID); err != nil {
			return err
		}
	}
	for _, table := range snapshot.Tables {
		if table.Table != "tag_assignment" && table.Table != "favorite" {
			continue
		}
		for _, row := range table.Rows {
			if slices.Contains(snapshot.KeepHad[table.Table], keyOf(table, row, "subject_id")) {
				continue
			}
			conditions, values := []string{"subject_id = ?"}, []any{keepID}
			for _, key := range table.Key {
				if key != "subject_id" {
					conditions, values = append(conditions, key+" = ?"), append(values, row[key])
				}
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM `+table.Table+` WHERE `+strings.Join(conditions, " AND "), values...); err != nil {
				return err
			}
		}
	}
	queries := librarydb.New(tx)
	dropped, err := queries.ListWorkCreditsNamed(ctx, dropID)
	if err != nil {
		return err
	}
	kept, err := queries.ListWorkCreditsNamed(ctx, keepID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(snapshot.Tables, func(table snapshotTable) bool { return table.Table == "credit" })
	if i < 0 {
		return nil
	}
	credits := snapshot.Tables[i]
	for _, credit := range kept {
		row := map[string]any{"person_id": credit.PersonID, "work_id": keepID, "edition_id": int64(0), "part_id": int64(0), "role": credit.Role, "character": credit.Character}
		added := !slices.Contains(snapshot.KeepHad["credit"], keyOf(credits, row, "work_id")) &&
			slices.ContainsFunc(dropped, func(other librarydb.ListWorkCreditsNamedRow) bool {
				return other.PersonID != credit.PersonID && other.Role == credit.Role && samework.SamePerson(other.Name, credit.Name)
			})
		if !added {
			continue
		}
		if err := queries.DeleteWorkCredit(ctx, librarydb.DeleteWorkCreditParams{
			PersonID: credit.PersonID, WorkID: keepID, Role: credit.Role, Character: credit.Character,
		}); err != nil {
			return err
		}
	}
	return nil
}

// dropDangling takes back the restored rows that name something deleted since the merge (a file, a tag): one of them
// would refuse the whole undo at its commit.
func dropDangling(ctx context.Context, tx *sql.Tx, table snapshotTable) error {
	references, err := foreignKeysOf(ctx, tx, table.Table)
	if err != nil {
		return err
	}
	conditions := make([]string, len(table.Key))
	for at, key := range table.Key {
		conditions[at] = key + " = ?"
	}
	for _, reference := range references {
		change := "DELETE FROM " + table.Table
		if reference.onDelete == "SET NULL" {
			change = "UPDATE " + table.Table + " SET " + reference.from + " = NULL"
		}
		change += " WHERE " + strings.Join(conditions, " AND ") + " AND " + reference.from + " IS NOT NULL AND " + reference.from +
			" NOT IN (SELECT " + reference.to + " FROM " + reference.parent + " WHERE " + reference.to + " = ?)"
		for _, row := range table.Rows {
			if row[reference.from] == nil {
				continue
			}
			values := make([]any, 0, len(table.Key)+1)
			for _, key := range table.Key {
				values = append(values, row[key])
			}
			if _, err := tx.ExecContext(ctx, change, append(values, row[reference.from])...); err != nil {
				return err
			}
		}
	}
	return nil
}

type foreignKey struct{ parent, from, to, onDelete string }

func foreignKeysOf(ctx context.Context, tx *sql.Tx, table string) ([]foreignKey, error) {
	rows, err := tx.QueryContext(ctx, `SELECT "table", "from", "to", on_delete FROM pragma_foreign_key_list(?) WHERE "to" IS NOT NULL`, table)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var keys []foreignKey
	for rows.Next() {
		var key foreignKey
		if err := rows.Scan(&key.parent, &key.from, &key.to, &key.onDelete); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

// returnItemFiles takes the files the merge folded into the kept work's own items off them again.
func returnItemFiles(ctx context.Context, tx *sql.Tx, dropID, keepID int64, keepFiles []int64) error {
	if keepFiles == nil {
		return nil
	}
	held, err := json.Marshal(keepFiles)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM desired_item_file
WHERE desired_item_id IN (SELECT id FROM desired_item WHERE work_id = ?)
  AND media_object_id IN (SELECT f.media_object_id FROM desired_item_file f JOIN desired_item d ON d.id = f.desired_item_id WHERE d.work_id = ?)
  AND media_object_id NOT IN (SELECT value FROM json_each(?))`, keepID, dropID, string(held))
	return err
}

// itemFilesOf are the files a work's wanted items hold, never nil.
func itemFilesOf(ctx context.Context, tx *sql.Tx, workID int64) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT f.media_object_id FROM desired_item_file f
JOIN desired_item d ON d.id = f.desired_item_id WHERE d.work_id = ? ORDER BY f.media_object_id`, workID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	files := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		files = append(files, id)
	}
	return files, rows.Err()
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
	kept, err := readRows(ctx, tx, "work", "id", keepID)
	if err != nil || len(kept) != 1 {
		return snapshot, "", errors.Join(sql.ErrNoRows, err)
	}
	snapshot.Keep = kept[0]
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
	if err := addSubjectRows(ctx, tx, &snapshot, workID); err != nil {
		return snapshot, "", err
	}
	// The kept work's own hearts and tags are among KeepHad: the merge copies the dropped work's beside them.
	var held workSnapshot
	if err := addSubjectRows(ctx, tx, &held, keepID); err != nil {
		return snapshot, "", err
	}
	for _, table := range held.Tables {
		for _, row := range table.Rows {
			snapshot.KeepHad[table.Table] = append(snapshot.KeepHad[table.Table], keyOf(table, row, "subject_id"))
		}
	}
	if snapshot.KeepFiles, err = itemFilesOf(ctx, tx, keepID); err != nil {
		return snapshot, "", err
	}
	return snapshot, title, nil
}

// subjectTables name a work by a kind and an id instead of a work_id column.
var subjectTables = []struct{ table, kind, id string }{
	{"favorite", "subject_type", "subject_id"},
	{"tag_assignment", "subject_type", "subject_id"},
	{"arr_link", "local_kind", "local_id"},
}

// addSubjectRows records what names the work without a foreign key: its hearts, its tags and the *Arr items it is.
func addSubjectRows(ctx context.Context, tx *sql.Tx, snapshot *workSnapshot, workID int64) error {
	for _, subject := range subjectTables {
		table := snapshotTable{Table: subject.table}
		if err := readColumns(ctx, tx, &table); err != nil {
			return err
		}
		rows, err := readRows(ctx, tx, subject.table, subject.id, workID)
		if err != nil {
			return fmt.Errorf("%s: %w", subject.table, err)
		}
		for _, row := range rows {
			if row[subject.kind] == "work" {
				table.Rows = append(table.Rows, row)
			}
		}
		if len(table.Rows) > 0 {
			snapshot.Tables = append(snapshot.Tables, table)
		}
	}
	return nil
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
	wholeNumbers(snapshot.Work)
	for _, table := range snapshot.Tables {
		for _, row := range table.Rows {
			wholeNumbers(row)
		}
	}
	return snapshot, nil
}

// wholeNumbers gives a decoded row its integers back.
func wholeNumbers(row map[string]any) {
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
