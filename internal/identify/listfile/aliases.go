package listfile

import (
	"encoding/json"
	"io"
	"slices"
	"strconv"
	"strings"
)

// Entry is one other name of one thing: a work, a part of a work or a person.
type Entry struct {
	// Type is the media type ("movie", "tv", "music", ...).
	Type string `json:"type" yaml:"type"`
	// Entity is work, part or person; empty is work.
	Entity string `json:"entity,omitempty" yaml:"entity,omitempty"`
	// Name is the name the library knows it by; needed when no id is given.
	Name string `json:"name,omitempty" yaml:"name,omitempty"`
	// Provider and ID name it at a metadata source.
	Provider string `json:"provider,omitempty" yaml:"provider,omitempty"`
	ID       string `json:"id,omitempty" yaml:"id,omitempty"`
	// Part is the part's reference in the work, such as s01e02.
	Part       string  `json:"part,omitempty" yaml:"part,omitempty"`
	Alias      string  `json:"alias" yaml:"alias"`
	Language   string  `json:"language,omitempty" yaml:"language,omitempty"`
	Kind       string  `json:"kind,omitempty" yaml:"kind,omitempty"`
	Confidence float64 `json:"confidence,omitempty" yaml:"confidence,omitempty"`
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

const aliasFormat = "solarr-aliases"

var aliasColumns = []string{"type", "entity", "name", "provider", "id", "part", "alias", "language", "kind", "confidence"}

type reader struct {
	tally
	take func(Entry)
}

func (r *reader) entry(line int, entry Entry) error {
	if code := check(&entry); code != "" {
		r.skip(line, code)
		return nil
	}
	if err := r.admit(); err != nil {
		return err
	}
	r.take(entry)
	return nil
}

// check trims an entry, fills its defaults and answers the code of what is wrong with it, "" when nothing is.
func check(e *Entry) string {
	if code := clean(&e.Type, &e.Entity, &e.Name, &e.Provider, &e.ID, &e.Part, &e.Alias, &e.Language, &e.Kind); code != "" {
		return code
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

// Check is what an entry typed by a person goes through: trimmed, defaulted and refused like a line of a list.
func Check(e *Entry) string { return check(e) }

// ReadJSON reads {"format":"solarr-aliases","version":1,"aliases":[...]}.
func ReadJSON(source io.Reader, take func(Entry)) (Report, error) {
	r := &reader{take: take}
	err := readJSON(source, aliasFormat, "aliases", func(number int, raw json.RawMessage) error {
		var entry Entry
		if err := json.Unmarshal(raw, &entry); err != nil {
			r.skip(number, ProblemRow)
			return nil //nolint:nilerr // a bad line is counted, the read goes on
		}
		return r.entry(number, entry)
	})
	return r.report, err
}

// ReadCSV reads a header row naming the columns, then one entry per row.
func ReadCSV(source io.Reader, take func(Entry)) (Report, error) {
	r := &reader{take: take}
	err := readCSV(source, "alias", func(line int) { r.skip(line, ProblemRow) }, func(line int, value func(string) string) error {
		entry := Entry{Type: value("type"), Entity: value("entity"), Name: value("name"), Provider: value("provider"), ID: value("id"),
			Part: value("part"), Alias: value("alias"), Language: value("language"), Kind: value("kind")}
		if text := strings.TrimSpace(value("confidence")); text != "" {
			confidence, err := strconv.ParseFloat(text, 64)
			if err != nil || confidence == 0 {
				r.skip(line, ProblemConfidence)
				return nil //nolint:nilerr // a bad line is counted, the read goes on
			}
			entry.Confidence = confidence
		}
		return r.entry(line, entry)
	})
	return r.report, err
}

// NewWriter starts an alias list; format is "json" or "csv".
func NewWriter(out io.Writer, format string) (*Writer[Entry], error) {
	return newWriter(out, format, aliasFormat, "aliases", aliasColumns, func(e Entry) []string {
		confidence := ""
		if e.Confidence != 0 && e.Confidence != 1 {
			confidence = strconv.FormatFloat(e.Confidence, 'f', -1, 64)
		}
		return []string{e.Type, e.Entity, e.Name, e.Provider, e.ID, e.Part, e.Alias, e.Language, e.Kind, confidence}
	})
}
