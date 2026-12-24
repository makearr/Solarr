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

// Why two people were merged.
const (
	PersonMergeByHand     = "manual"
	PersonMergeSameName   = "same_name"
	PersonMergeSameHuman  = "two_sources"
	PersonMergeByWikidata = "wikidata"
)

// errMergeRefused stops an automatic merge a person has undone before.
var errMergeRefused = errors.New("library: this merge was undone")

// personMergeKept is how many merges the log holds.
const personMergeKept = 1000

// PersonMerge is one merge into a person that can still be undone.
type PersonMerge struct {
	ID, MergedAt int64
	Name, Reason string
}

// PersonUnmergeLine is what an undo does with one kind of row, named by its table: Skipped ones changed since the merge.
type PersonUnmergeLine struct {
	Table             string
	Restored, Skipped int
}

// personRows are the rows of one table that named the merged person: those the merge moved to the kept one, and those it
// folded away because the kept one already had their like.
type personRows struct {
	Table, Column string
	Moved, Folded []map[string]any
}

type personSnapshot struct {
	Person map[string]any
	Tables []personRows
	// Works are the ids the person led, with the sort name each carried.
	Works []map[string]any
	// Nulled are rows that only lost their reference when the person went.
	Nulled []int64
	// AliasAdded says the merge gave the kept person the merged name; Followed that it made them followed.
	AliasAdded, Followed bool
}

// personColumns name a person by kind and id instead of a person_id column.
var personColumns = []struct{ table, kind, id string }{
	{"artwork", "subject_type", "subject_id"},
	{"favorite", "subject_type", "subject_id"},
	{"subscription", "subject_type", "subject_id"},
	{"tag_assignment", "subject_type", "subject_id"},
	{"arr_link", "local_kind", "local_id"},
}

// personDerived hold nothing a merge could lose: they are refilled or re-asked.
var personDerived = []string{"person_library", "person_refresh", "person_merge_log", "person_merge_refused", "arr_import_item"}

// mergeArtistLogged is mergeArtist that records what it moves. An automatic merge a person once undid is errMergeRefused.
func mergeArtistLogged(ctx context.Context, tx *sql.Tx, now int64, merge ArtistMerge, reason string) error {
	winner, loser := merge.WinnerID, merge.LoserID
	if reason != PersonMergeByHand {
		refused, err := mergeRefused(ctx, tx, winner, loser)
		if err != nil {
			return err
		}
		if refused {
			return errMergeRefused
		}
	}
	snapshot, before, err := snapshotPerson(ctx, tx, winner, loser, merge.LoserName)
	if err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}
	// A person's own merge overrides an earlier undo; the kept one inherits what was refused of the merged one.
	for _, statement := range []string{
		// The merged person's forgotten ids stay forgotten; a merge says the rest is one person again.
		`UPDATE OR IGNORE person_external_refused SET person_id = ?1 WHERE person_id = ?2`,
		`DELETE FROM person_external_refused WHERE person_id = ?1 AND EXISTS (SELECT 1 FROM person_external_id x
			WHERE x.person_id = ?2 AND x.provider = person_external_refused.provider AND x.external_id = person_external_refused.external_id)`,
		`DELETE FROM person_merge_refused WHERE (person_id = ?1 AND other_id = ?2) OR (person_id = ?2 AND other_id = ?1)`,
		`UPDATE OR IGNORE person_merge_refused SET person_id = ?1 WHERE person_id = ?2`,
		`UPDATE OR IGNORE person_merge_refused SET other_id = ?1 WHERE other_id = ?2`,
	} {
		if _, err := tx.ExecContext(ctx, statement, winner, loser); err != nil {
			return err
		}
	}
	if err := mergeArtist(ctx, librarydb.New(tx), merge); err != nil {
		return err
	}
	if err := classifyMoved(ctx, tx, &snapshot, before, winner); err != nil {
		return fmt.Errorf("classify: %w", err)
	}
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		return fmt.Errorf("encode snapshot: %w", err)
	}
	logged, err := tx.ExecContext(ctx, `INSERT INTO person_merge_log (drop_id, keep_id, drop_name, reason, merged_at, snapshot) VALUES (?, ?, ?, ?, ?, ?)`,
		loser, winner, merge.LoserName, reason, now, string(encoded))
	if err != nil {
		return fmt.Errorf("log the merge: %w", err)
	}
	id, err := logged.LastInsertId()
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM person_merge_log WHERE id <= ?`, id-personMergeKept)
	return err
}

// mergeRefused is true for two people a merge was undone between, or one of whom holds an id the other forgot.
func mergeRefused(ctx context.Context, tx *sql.Tx, a, b int64) (bool, error) {
	var count int64
	err := tx.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM person_merge_refused WHERE (person_id = ?1 AND other_id = ?2) OR (person_id = ?2 AND other_id = ?1))
		+ (SELECT COUNT(*) FROM person_external_refused r JOIN person_external_id x ON x.provider = r.provider AND x.external_id = r.external_id
			WHERE (r.person_id = ?1 AND x.person_id = ?2) OR (r.person_id = ?2 AND x.person_id = ?1))`, a, b).Scan(&count)
	return count > 0, err
}

// personTables are the tables holding rows of a person, with the column naming them: every one with a person_id, found
// from the schema so a table added later is covered, and those naming a person by kind.
func personTables(ctx context.Context, tx *sql.Tx) ([]personRows, error) {
	rows, err := tx.QueryContext(ctx, `SELECT m.name FROM sqlite_master m WHERE m.type = 'table' AND m.name NOT LIKE 'sqlite_%'
		AND EXISTS (SELECT 1 FROM pragma_table_info(m.name) WHERE name = 'person_id') ORDER BY m.name`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var tables []personRows
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		if !slices.Contains(personDerived, name) {
			tables = append(tables, personRows{Table: name, Column: "person_id"})
		}
	}
	for _, subject := range personColumns {
		tables = append(tables, personRows{Table: subject.table, Column: subject.id})
	}
	return tables, rows.Err()
}

// rowsOfPerson reads one table's rows naming the person.
func rowsOfPerson(ctx context.Context, tx *sql.Tx, table personRows, personID int64) ([]map[string]any, error) {
	rows, err := readRows(ctx, tx, table.Table, table.Column, personID)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", table.Table, err)
	}
	for _, subject := range personColumns {
		if subject.table == table.Table {
			rows = slices.DeleteFunc(rows, func(row map[string]any) bool { return row[subject.kind] != "person" })
		}
	}
	return rows, nil
}

func encodedRow(row map[string]any) string {
	encoded, _ := json.Marshal(row)
	return string(encoded)
}

// snapshotPerson records the merged person before the merge; before are the kept person's rows, by table, as they were.
func snapshotPerson(ctx context.Context, tx *sql.Tx, winner, loser int64, loserName string) (personSnapshot, map[string]map[string]bool, error) {
	var snapshot personSnapshot
	person, err := readRows(ctx, tx, "person", "id", loser)
	if err != nil || len(person) != 1 {
		return snapshot, nil, errors.Join(sql.ErrNoRows, err)
	}
	snapshot.Person = person[0]
	kept, err := readRows(ctx, tx, "person", "id", winner)
	if err != nil || len(kept) != 1 {
		return snapshot, nil, errors.Join(sql.ErrNoRows, err)
	}
	snapshot.Followed = person[0]["monitored"] == int64(1) && kept[0]["monitored"] != int64(1)
	var aliases int64
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM person_alias WHERE person_id = ? AND alias = ?`, winner, loserName).Scan(&aliases); err != nil {
		return snapshot, nil, err
	}
	snapshot.AliasAdded = aliases == 0
	tables, err := personTables(ctx, tx)
	if err != nil {
		return snapshot, nil, err
	}
	before := map[string]map[string]bool{}
	for _, table := range tables {
		rows, err := rowsOfPerson(ctx, tx, table, loser)
		if err != nil {
			return snapshot, nil, err
		}
		if len(rows) == 0 {
			continue
		}
		held, err := rowsOfPerson(ctx, tx, table, winner)
		if err != nil {
			return snapshot, nil, err
		}
		before[table.Table] = map[string]bool{}
		for _, row := range held {
			before[table.Table][encodedRow(row)] = true
		}
		// All in Folded until the merge has shown which of them it moved.
		table.Folded = rows
		snapshot.Tables = append(snapshot.Tables, table)
	}
	led, err := tx.QueryContext(ctx, `SELECT id, lead_person_sort_name FROM work WHERE lead_person_id = ?`, loser)
	if err != nil {
		return snapshot, nil, err
	}
	defer func() { _ = led.Close() }()
	for led.Next() {
		var id int64
		var sortName sql.NullString
		if err := led.Scan(&id, &sortName); err != nil {
			return snapshot, nil, err
		}
		work := map[string]any{"id": id, "lead_person_sort_name": nil}
		if sortName.Valid {
			work["lead_person_sort_name"] = sortName.String
		}
		snapshot.Works = append(snapshot.Works, work)
	}
	if err := led.Err(); err != nil {
		return snapshot, nil, err
	}
	nulled, err := readRows(ctx, tx, "arr_import_item", "person_id", loser)
	if err != nil {
		return snapshot, nil, err
	}
	for _, row := range nulled {
		if id, ok := row["id"].(int64); ok {
			snapshot.Nulled = append(snapshot.Nulled, id)
		}
	}
	return snapshot, before, nil
}

func renamedTo(row map[string]any, column string, personID int64) map[string]any {
	moved := make(map[string]any, len(row))
	for name, value := range row {
		moved[name] = value
	}
	moved[column] = personID
	return moved
}

// classifyMoved splits each table's rows into those now standing under the kept person and those the merge dropped.
func classifyMoved(ctx context.Context, tx *sql.Tx, snapshot *personSnapshot, before map[string]map[string]bool, winner int64) error {
	for index := range snapshot.Tables {
		table := &snapshot.Tables[index]
		held, err := rowsOfPerson(ctx, tx, *table, winner)
		if err != nil {
			return err
		}
		now := map[string]bool{}
		for _, row := range held {
			now[encodedRow(row)] = true
		}
		rows := table.Folded
		table.Folded = nil
		for _, row := range rows {
			if key := encodedRow(renamedTo(row, table.Column, winner)); now[key] && !before[table.Table][key] {
				table.Moved = append(table.Moved, row)
			} else {
				table.Folded = append(table.Folded, row)
			}
		}
	}
	return nil
}

// errPreview rolls a previewed undo back.
var errPreview = errors.New("library: preview")

// PersonMerges are the merges into a person that can still be undone, newest first.
func (p People) PersonMerges(ctx context.Context, personID int64) ([]PersonMerge, error) {
	rows, err := p.store.Read().QueryContext(ctx,
		`SELECT id, merged_at, drop_name, reason FROM person_merge_log WHERE keep_id = ? AND reverted_at IS NULL ORDER BY id DESC`, personID)
	if err != nil {
		return nil, fmt.Errorf("library: merges into person %d: %w", personID, err)
	}
	defer func() { _ = rows.Close() }()
	var merges []PersonMerge
	for rows.Next() {
		var merge PersonMerge
		if err := rows.Scan(&merge.ID, &merge.MergedAt, &merge.Name, &merge.Reason); err != nil {
			return nil, fmt.Errorf("library: scan person merge: %w", err)
		}
		merges = append(merges, merge)
	}
	return merges, rows.Err()
}

// UnmergePerson undoes one logged merge into keepID: the merged person comes back under their id with what the merge moved
// or folded. A row that is no longer as the merge left it stays and is counted as skipped. The pair is not merged
// automatically again. With preview nothing changes and the lines say what would.
func (p People) UnmergePerson(ctx context.Context, keepID, logID int64, preview bool) ([]PersonUnmergeLine, error) {
	var lines []PersonUnmergeLine
	err := p.store.Write(ctx, store.PrioInteractive, func(ctx context.Context, tx *sql.Tx) error {
		var dropID int64
		var dropName, encoded string
		err := tx.QueryRowContext(ctx, `SELECT drop_id, drop_name, snapshot FROM person_merge_log WHERE id = ? AND keep_id = ? AND reverted_at IS NULL`,
			logID, keepID).Scan(&dropID, &dropName, &encoded)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrUnmergeRefused
		}
		if err != nil {
			return err
		}
		var kept, taken int64
		if err := tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM person WHERE id = ?), (SELECT COUNT(*) FROM person WHERE id = ?)`,
			keepID, dropID).Scan(&kept, &taken); err != nil || kept == 0 || taken > 0 {
			return errors.Join(ErrUnmergeRefused, err)
		}
		snapshot, err := decodePersonSnapshot(encoded)
		if err != nil {
			return err
		}
		if lines, err = restorePerson(ctx, tx, snapshot, keepID, dropID, dropName); err != nil {
			return err
		}
		if preview {
			return errPreview
		}
		if err := refreshPeople(ctx, librarydb.New(tx), []int64{keepID, dropID}); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO person_merge_refused (person_id, other_id) VALUES (?, ?)`, keepID, dropID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE person_merge_log SET reverted_at = ? WHERE id = ?`, p.store.Now().Unix(), logID)
		return err
	})
	if err != nil && !errors.Is(err, errPreview) {
		return nil, fmt.Errorf("library: undo merge %d into person %d: %w", logID, keepID, err)
	}
	return lines, nil
}

func decodePersonSnapshot(encoded string) (personSnapshot, error) {
	var snapshot personSnapshot
	decoder := json.NewDecoder(strings.NewReader(encoded))
	decoder.UseNumber()
	if err := decoder.Decode(&snapshot); err != nil {
		return snapshot, fmt.Errorf("decode snapshot: %w", err)
	}
	wholeNumbers(snapshot.Person)
	for _, work := range snapshot.Works {
		wholeNumbers(work)
	}
	for _, table := range snapshot.Tables {
		for _, row := range slices.Concat(table.Moved, table.Folded) {
			wholeNumbers(row)
		}
	}
	return snapshot, nil
}

func restorePerson(ctx context.Context, tx *sql.Tx, snapshot personSnapshot, keepID, dropID int64, dropName string) ([]PersonUnmergeLine, error) {
	if err := insertRow(ctx, tx, "person", snapshot.Person); err != nil {
		return nil, fmt.Errorf("person: %w", err)
	}
	var lines []PersonUnmergeLine
	count := func(table string, changed int64) {
		index := slices.IndexFunc(lines, func(line PersonUnmergeLine) bool { return line.Table == table })
		if index < 0 {
			lines, index = append(lines, PersonUnmergeLine{Table: table}), len(lines)
		}
		if changed > 0 {
			lines[index].Restored++
		} else {
			lines[index].Skipped++
		}
	}
	for _, table := range snapshot.Tables {
		for _, row := range table.Moved {
			changed, err := moveBack(ctx, tx, table, renamedTo(row, table.Column, keepID), dropID)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", table.Table, err)
			}
			count(table.Table, changed)
		}
		for _, row := range table.Folded {
			changed, err := insertAgain(ctx, tx, table.Table, row)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", table.Table, err)
			}
			count(table.Table, changed)
		}
	}
	for _, work := range snapshot.Works {
		result, err := tx.ExecContext(ctx, `UPDATE work SET lead_person_id = ?, lead_person_sort_name = ? WHERE id = ? AND lead_person_id = ?`,
			dropID, work["lead_person_sort_name"], work["id"], keepID)
		if err != nil {
			return nil, err
		}
		changed, err := result.RowsAffected()
		if err != nil {
			return nil, err
		}
		count("work", changed)
	}
	for _, id := range snapshot.Nulled {
		if _, err := tx.ExecContext(ctx, `UPDATE arr_import_item SET person_id = ? WHERE id = ? AND person_id IS NULL`, dropID, id); err != nil {
			return nil, err
		}
	}
	if snapshot.AliasAdded {
		if _, err := tx.ExecContext(ctx, `DELETE FROM person_alias WHERE person_id = ? AND alias = ? AND source = 'merge'`, keepID, dropName); err != nil {
			return nil, err
		}
	}
	if snapshot.Followed {
		if _, err := tx.ExecContext(ctx, `UPDATE person SET monitored = 0 WHERE id = ?`, keepID); err != nil {
			return nil, err
		}
	}
	return lines, nil
}

// moveBack gives the kept person's row, when it is still exactly as the merge left it, back to the merged person.
func moveBack(ctx context.Context, tx *sql.Tx, table personRows, row map[string]any, dropID int64) (int64, error) {
	conditions := make([]string, 0, len(row))
	values := []any{dropID}
	for column, value := range row {
		conditions = append(conditions, column+" IS ?")
		values = append(values, value)
	}
	result, err := tx.ExecContext(ctx, `UPDATE OR IGNORE `+table.Table+` SET `+table.Column+` = ? WHERE `+strings.Join(conditions, " AND "), values...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// insertAgain restores a folded row unless something it names is gone or its place has been taken.
func insertAgain(ctx context.Context, tx *sql.Tx, table string, row map[string]any) (int64, error) {
	references, err := foreignKeysOf(ctx, tx, table)
	if err != nil {
		return 0, err
	}
	for _, reference := range references {
		if row[reference.from] == nil {
			continue
		}
		var found int64
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+reference.parent+` WHERE `+reference.to+` = ?`, row[reference.from]).Scan(&found); err != nil {
			return 0, err
		}
		if found == 0 {
			return 0, nil
		}
	}
	names := make([]string, 0, len(row))
	values := make([]any, 0, len(row))
	for name, value := range row {
		names = append(names, name)
		values = append(values, value)
	}
	result, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO `+table+` (`+strings.Join(names, ", ")+`) VALUES (?`+strings.Repeat(", ?", len(names)-1)+`)`, values...)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
