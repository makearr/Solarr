// Package aliasfile reads and writes lists of other names: Solarr's JSON and CSV formats and the published title dumps.
// Pure: it takes a reader and hands on entries.
package aliasfile

import (
	"cmp"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Entry is one other name of one thing: a work, a part of a work or a person.
type Entry struct {
	// Type is the media type ("movie", "tv", "music", ...).
	Type string `json:"type"`
	// Entity is work, part or person; empty is work.
	Entity string `json:"entity,omitempty"`
	// Name is the name the library knows it by; needed when no id is given.
	Name string `json:"name,omitempty"`
	// Provider and ID name it at a metadata source.
	Provider string `json:"provider,omitempty"`
	ID       string `json:"id,omitempty"`
	// Part is the part's reference in the work, such as s01e02.
	Part       string  `json:"part,omitempty"`
	Alias      string  `json:"alias"`
	Language   string  `json:"language,omitempty"`
	Kind       string  `json:"kind,omitempty"`
	Confidence float64 `json:"confidence,omitempty"`
}

// The entities an entry names.
const (
	EntityWork   = "work"
	EntityPart   = "part"
	EntityPerson = "person"
	// The organisation entities, the same words as organisation kinds.
	EntityStudio    = "studio"
	EntityLabel     = "label"
	EntityPublisher = "publisher"
	EntityNetwork   = "network"
)

// The problem codes of a line that was not taken.
const (
	ProblemNoAlias    = "missing_alias"
	ProblemNoName     = "missing_name_or_id"
	ProblemNoType     = "missing_type"
	ProblemEntity     = "unknown_entity"
	ProblemNoPart     = "missing_part"
	ProblemConfidence = "bad_confidence"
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

// MaxBytes bounds the size of one list.
const MaxBytes = 64 << 20

// MaxEntries bounds the entries of one list.
const MaxEntries = 500_000

const (
	// maxDumpEntries bounds what is taken of a published dump, already narrowed to what the library holds.
	maxDumpEntries = 1_000_000
	maxProblems    = 100
	maxText        = 500
	// formatName and formatVersion head a JSON list.
	formatName    = "solarr-aliases"
	formatVersion = 1
)

// Errors of a whole list.
var (
	ErrTooLarge = errors.New("aliasfile: more than the size limit")
	ErrTooMany  = errors.New("aliasfile: more entries than the limit")
	ErrFormat   = errors.New("aliasfile: not a list of this format")
)

var csvColumns = []string{"type", "entity", "name", "provider", "id", "part", "alias", "language", "kind", "confidence"}

type reader struct {
	report Report
	take   func(Entry)
	// limit is the most entries taken, MaxEntries when zero.
	limit int
}

func (r *reader) entry(line int, entry Entry) error {
	if code := check(&entry); code != "" {
		r.skip(line, code)
		return nil
	}
	if r.report.Entries >= cmp.Or(r.limit, MaxEntries) {
		return ErrTooMany
	}
	r.report.Entries++
	r.take(entry)
	return nil
}

func (r *reader) skip(line int, code string) {
	r.report.Skipped++
	if len(r.report.Problems) < maxProblems {
		r.report.Problems = append(r.report.Problems, Problem{Line: line, Code: code})
	}
}

// check trims an entry, fills its defaults and answers the code of what is wrong with it, "" when nothing is.
func check(e *Entry) string {
	for _, field := range []*string{&e.Type, &e.Entity, &e.Name, &e.Provider, &e.ID, &e.Part, &e.Alias, &e.Language, &e.Kind} {
		if !utf8.ValidString(*field) {
			return ProblemEncoding
		}
		if *field = strings.TrimSpace(*field); len(*field) > maxText {
			return ProblemTooLong
		}
	}
	e.Type, e.Entity, e.Provider = strings.ToLower(e.Type), strings.ToLower(e.Entity), strings.ToLower(e.Provider)
	if e.Entity == "" {
		e.Entity = EntityWork
	}
	if e.Kind == "" {
		e.Kind = "alias"
	}
	if e.Confidence == 0 {
		e.Confidence = 1
	}
	switch {
	case e.Alias == "":
		return ProblemNoAlias
	case e.Type == "":
		return ProblemNoType
	case !slices.Contains([]string{EntityWork, EntityPart, EntityPerson, EntityStudio, EntityLabel, EntityPublisher, EntityNetwork}, e.Entity):
		return ProblemEntity
	case e.Name == "" && (e.Provider == "" || e.ID == ""):
		return ProblemNoName
	case e.Entity == EntityPart && e.Part == "":
		return ProblemNoPart
	case e.Confidence < 0 || e.Confidence > 1:
		return ProblemConfidence
	}
	return ""
}

// ReadJSON reads {"format":"solarr-aliases","version":1,"aliases":[...]}.
func ReadJSON(source io.Reader, take func(Entry)) (Report, error) {
	r := &reader{take: take}
	decoder := json.NewDecoder(source)
	if err := expect(decoder, json.Delim('{')); err != nil {
		return r.report, err
	}
	named, listed := false, false
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return r.report, fmt.Errorf("%w: %w", ErrFormat, err)
		}
		switch key {
		case "format":
			var format string
			if err := decoder.Decode(&format); err != nil || format != formatName {
				return r.report, ErrFormat
			}
			named = true
		case "aliases":
			if err := expect(decoder, json.Delim('[')); err != nil {
				return r.report, err
			}
			for number := 1; decoder.More(); number++ {
				var raw json.RawMessage
				if err := decoder.Decode(&raw); err != nil {
					return r.report, fmt.Errorf("%w: entry %d: %w", ErrFormat, number, err)
				}
				var entry Entry
				if err := json.Unmarshal(raw, &entry); err != nil {
					r.skip(number, ProblemRow)
					continue
				}
				if err := r.entry(number, entry); err != nil {
					return r.report, err
				}
			}
			if err := expect(decoder, json.Delim(']')); err != nil {
				return r.report, err
			}
			listed = true
		default:
			var ignored json.RawMessage
			if err := decoder.Decode(&ignored); err != nil {
				return r.report, fmt.Errorf("%w: %w", ErrFormat, err)
			}
		}
	}
	if !named || !listed {
		return r.report, ErrFormat
	}
	return r.report, nil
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

// ReadCSV reads a header row naming the columns, then one entry per row; unknown columns are ignored.
func ReadCSV(source io.Reader, take func(Entry)) (Report, error) {
	r := &reader{take: take}
	rows := csv.NewReader(source)
	rows.FieldsPerRecord = -1
	header, err := rows.Read()
	if err != nil {
		return r.report, fmt.Errorf("%w: %w", ErrFormat, err)
	}
	column := map[string]int{}
	for index, name := range header {
		column[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "\ufeff")))] = index
	}
	if _, ok := column["alias"]; !ok {
		return r.report, ErrFormat
	}
	for {
		row, err := rows.Read()
		if errors.Is(err, io.EOF) {
			return r.report, nil
		}
		var parse *csv.ParseError
		if errors.As(err, &parse) {
			r.skip(parse.StartLine, ProblemRow)
			continue
		}
		if err != nil {
			return r.report, fmt.Errorf("aliasfile: read: %w", err)
		}
		line, _ := rows.FieldPos(0)
		value := func(name string) string {
			if index, ok := column[name]; ok && index < len(row) {
				return row[index]
			}
			return ""
		}
		entry := Entry{Type: value("type"), Entity: value("entity"), Name: value("name"), Provider: value("provider"), ID: value("id"),
			Part: value("part"), Alias: value("alias"), Language: value("language"), Kind: value("kind")}
		if text := strings.TrimSpace(value("confidence")); text != "" {
			confidence, err := strconv.ParseFloat(text, 64)
			if err != nil || confidence == 0 {
				r.skip(line, ProblemConfidence)
				continue
			}
			entry.Confidence = confidence
		}
		if err := r.entry(line, entry); err != nil {
			return r.report, err
		}
	}
}

// Writer writes a list in either format, one entry at a time.
type Writer struct {
	out   io.Writer
	rows  *csv.Writer
	count int
}

// NewWriter starts a list; format is "json" or "csv".
func NewWriter(out io.Writer, format string) (*Writer, error) {
	w := &Writer{out: out}
	if format == "csv" {
		w.rows = csv.NewWriter(out)
		return w, w.rows.Write(csvColumns)
	}
	_, err := fmt.Fprintf(out, "{\"format\":%q,\"version\":%d,\"aliases\":[", formatName, formatVersion)
	return w, err
}

// Write adds one entry.
func (w *Writer) Write(e Entry) error {
	w.count++
	if w.rows != nil {
		confidence := ""
		if e.Confidence != 0 && e.Confidence != 1 {
			confidence = strconv.FormatFloat(e.Confidence, 'f', -1, 64)
		}
		return w.rows.Write([]string{e.Type, e.Entity, e.Name, e.Provider, e.ID, e.Part, e.Alias, e.Language, e.Kind, confidence})
	}
	data, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("aliasfile: encode: %w", err)
	}
	separator := ","
	if w.count == 1 {
		separator = ""
	}
	_, err = fmt.Fprintf(w.out, "%s\n%s", separator, data)
	return err
}

// Close ends the list.
func (w *Writer) Close() error {
	if w.rows != nil {
		w.rows.Flush()
		return w.rows.Error()
	}
	_, err := io.WriteString(w.out, "\n]}\n")
	return err
}
