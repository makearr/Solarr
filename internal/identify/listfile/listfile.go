// Package listfile reads and writes the lists an administrator brings: other names and blocked names, in Solarr's JSON
// and CSV formats, and the published title dumps. Pure: it takes a reader and hands on entries.
package listfile

import (
	"cmp"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// MaxBytes bounds the size of one list.
const MaxBytes = 64 << 20

// MaxEntries bounds the entries of one list.
const MaxEntries = 500_000

// The problem codes of a line that was not taken.
const (
	ProblemNoAlias    = "missing_alias"
	ProblemNoName     = "missing_name_or_id"
	ProblemNoType     = "missing_type"
	ProblemEntity     = "unknown_entity"
	ProblemNoPart     = "missing_part"
	ProblemConfidence = "bad_confidence"
	ProblemNoValue    = "missing_value"
	ProblemMatch      = "unknown_match"
	ProblemCategory   = "unknown_category"
	ProblemPattern    = "bad_pattern"
	ProblemSource     = "unknown_source"
	ProblemTooLong    = "too_long"
	ProblemEncoding   = "not_utf8"
	ProblemRow        = "bad_row"
)

// Problem is one line (CSV) or entry number (JSON) that was skipped, and why.
type Problem struct {
	Line int    `json:"line"`
	Code string `json:"code"`
}

// Report is what reading a list did.
type Report struct {
	Entries int `json:"entries"`
	Skipped int `json:"skipped"`
	// Problems are the first of the skipped, at most maxProblems.
	Problems []Problem `json:"problems,omitempty"`
}

const (
	// maxDumpEntries bounds what is taken of a published dump, already narrowed to what the library holds.
	maxDumpEntries = 1_000_000
	maxProblems    = 100
	maxText        = 500
	formatVersion  = 1
)

// Errors of a whole list.
var (
	ErrTooLarge = errors.New("listfile: more than the size limit")
	ErrTooMany  = errors.New("listfile: more entries than the limit")
	ErrFormat   = errors.New("listfile: not a list of this format")
)

// tally counts what was taken and what was not.
type tally struct {
	report Report
	// limit is the most entries taken, MaxEntries when zero.
	limit int
}

func (t *tally) admit() error {
	if t.report.Entries >= cmp.Or(t.limit, MaxEntries) {
		return ErrTooMany
	}
	t.report.Entries++
	return nil
}

func (t *tally) skip(line int, code string) {
	t.report.Skipped++
	if len(t.report.Problems) < maxProblems {
		t.report.Problems = append(t.report.Problems, Problem{Line: line, Code: code})
	}
}

// clean trims every field and answers the code of what is wrong with the text, "" when nothing is.
func clean(fields ...*string) string {
	for _, field := range fields {
		if !utf8.ValidString(*field) {
			return ProblemEncoding
		}
		if *field = strings.TrimSpace(*field); len(*field) > maxText {
			return ProblemTooLong
		}
	}
	return ""
}

// readJSON reads {"format":<format>,"version":1,<key>:[...]}, handing each element with its number to each.
func readJSON(source io.Reader, format, key string, each func(number int, raw json.RawMessage) error) error {
	decoder := json.NewDecoder(source)
	if err := expect(decoder, json.Delim('{')); err != nil {
		return err
	}
	named, listed := false, false
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return fmt.Errorf("%w: %w", ErrFormat, err)
		}
		switch token {
		case "format":
			var got string
			if err := decoder.Decode(&got); err != nil || got != format {
				return ErrFormat
			}
			named = true
		case key:
			if err := expect(decoder, json.Delim('[')); err != nil {
				return err
			}
			for number := 1; decoder.More(); number++ {
				var raw json.RawMessage
				if err := decoder.Decode(&raw); err != nil {
					return fmt.Errorf("%w: entry %d: %w", ErrFormat, number, err)
				}
				if err := each(number, raw); err != nil {
					return err
				}
			}
			if err := expect(decoder, json.Delim(']')); err != nil {
				return err
			}
			listed = true
		default:
			var ignored json.RawMessage
			if err := decoder.Decode(&ignored); err != nil {
				return fmt.Errorf("%w: %w", ErrFormat, err)
			}
		}
	}
	if !named || !listed {
		return ErrFormat
	}
	return nil
}

func expect(decoder *json.Decoder, want json.Delim) error {
	got, err := decoder.Token()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrFormat, err)
	}
	if got != want {
		return ErrFormat
	}
	return nil
}

// readCSV reads a header row that must name the required column, then hands each row to each; unknown columns are ignored.
func readCSV(source io.Reader, required string, skip func(line int), each func(line int, value func(string) string) error) error {
	rows := csv.NewReader(source)
	rows.FieldsPerRecord = -1
	header, err := rows.Read()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrFormat, err)
	}
	column := map[string]int{}
	for index, name := range header {
		column[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "\ufeff")))] = index
	}
	if _, ok := column[required]; !ok {
		return ErrFormat
	}
	for {
		row, err := rows.Read()
		if errors.Is(err, io.EOF) {
			return nil
		}
		var parse *csv.ParseError
		if errors.As(err, &parse) {
			skip(parse.StartLine)
			continue
		}
		if err != nil {
			return fmt.Errorf("listfile: read: %w", err)
		}
		line, _ := rows.FieldPos(0)
		if err := each(line, func(name string) string {
			if index, ok := column[name]; ok && index < len(row) {
				return row[index]
			}
			return ""
		}); err != nil {
			return err
		}
	}
}

// Writer writes a list in either format, one entry at a time.
type Writer[E any] struct {
	out   io.Writer
	rows  *csv.Writer
	count int
	row   func(E) []string
}

func newWriter[E any](out io.Writer, format, name, key string, columns []string, row func(E) []string) (*Writer[E], error) {
	w := &Writer[E]{out: out, row: row}
	if format == "csv" {
		w.rows = csv.NewWriter(out)
		return w, w.rows.Write(columns)
	}
	_, err := fmt.Fprintf(out, "{\"format\":%q,\"version\":%d,%q:[", name, formatVersion, key)
	return w, err
}

// Write adds one entry.
func (w *Writer[E]) Write(entry E) error {
	w.count++
	if w.rows != nil {
		return w.rows.Write(w.row(entry))
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("listfile: encode: %w", err)
	}
	separator := ","
	if w.count == 1 {
		separator = ""
	}
	_, err = fmt.Fprintf(w.out, "%s\n%s", separator, data)
	return err
}

// Close ends the list.
func (w *Writer[E]) Close() error {
	if w.rows != nil {
		w.rows.Flush()
		return w.rows.Error()
	}
	_, err := io.WriteString(w.out, "\n]}\n")
	return err
}
