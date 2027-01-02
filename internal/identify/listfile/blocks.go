package listfile

import (
	"cmp"
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"strings"
)

// Block is one name a release may not carry.
type Block struct {
	// Type is the media type it applies to; empty is every one.
	Type string `json:"type,omitempty" yaml:"type,omitempty"`
	// Match is how Value is read: source, word, group or pattern.
	Match string `json:"match" yaml:"match"`
	Value string `json:"value" yaml:"value"`
	// Name groups entries a profile accepts together ("upscaled"); empty is the value itself.
	Name string `json:"name,omitempty" yaml:"name,omitempty"`
	// Category is source, fake, group, version or junk.
	Category string `json:"category,omitempty" yaml:"category,omitempty"`
	Note     string `json:"note,omitempty" yaml:"note,omitempty"`
	// Source and Licence say where a shipped entry comes from.
	Source  string `json:"source,omitempty" yaml:"source,omitempty"`
	Licence string `json:"licence,omitempty" yaml:"licence,omitempty"`
	// Allow switches the entry off wherever else it is listed; only a person's own entry does.
	Allow bool `json:"allow,omitempty" yaml:"allow,omitempty"`
}

// How an entry's value is compared.
const (
	// MatchSource is the source a release name claims ("cam").
	MatchSource = "source"
	// MatchWord is whole words, any separator between them.
	MatchWord = "word"
	// MatchGroup is the release group.
	MatchGroup = "group"
	// MatchPattern is an RE2 expression over what follows the title.
	MatchPattern = "pattern"
)

// What an entry is about.
const (
	CategorySource  = "source"
	CategoryFake    = "fake"
	CategoryGroup   = "group"
	CategoryVersion = "version"
	CategoryJunk    = "junk"
)

var (
	// Categories are every category, in the order a page lists them.
	Categories = []string{CategorySource, CategoryFake, CategoryGroup, CategoryVersion, CategoryJunk}
	// Matches are the ways a value is compared.
	Matches = []string{MatchSource, MatchWord, MatchGroup, MatchPattern}
	// Sources are the claimed sources an entry of match "source" may name.
	Sources = []string{"cam", "telesync", "telecine", "workprint", "screener", "regional", "brdisk", "dvdr"}
)

// MaxBlocks bounds the entries of one block list: every one is held in memory.
const MaxBlocks = 5_000

// maxPattern keeps a pattern short enough to run over every release.
const maxPattern = 200

const blockFormat = "solarr-blocks"

var blockColumns = []string{"type", "match", "value", "name", "category", "note", "source", "licence", "allow"}

// CheckBlock trims an entry, fills its defaults and answers the code of what is wrong with it, "" when nothing is.
func CheckBlock(b *Block) string {
	if code := clean(&b.Type, &b.Match, &b.Value, &b.Name, &b.Category, &b.Note, &b.Source, &b.Licence); code != "" {
		return code
	}
	b.Type, b.Match, b.Category = strings.ToLower(b.Type), strings.ToLower(cmp.Or(b.Match, MatchWord)), strings.ToLower(b.Category)
	if b.Type == "any" {
		b.Type = ""
	}
	if b.Category == "" {
		switch b.Match {
		case MatchSource:
			b.Category = CategorySource
		case MatchGroup:
			b.Category = CategoryGroup
		default:
			b.Category = CategoryVersion
		}
	}
	switch {
	case b.Value == "":
		return ProblemNoValue
	case !slices.Contains(Matches, b.Match):
		return ProblemMatch
	case !slices.Contains(Categories, b.Category):
		return ProblemCategory
	case b.Match == MatchSource:
		if b.Value = strings.ToLower(b.Value); !slices.Contains(Sources, b.Value) {
			return ProblemSource
		}
	case b.Match == MatchPattern:
		if len(b.Value) > maxPattern {
			return ProblemTooLong
		}
		if _, err := regexp.Compile("(?i)" + b.Value); err != nil {
			return ProblemPattern
		}
	}
	return ""
}

type blockReader struct {
	tally
	take func(Block)
}

func (r *blockReader) entry(line int, block Block) error {
	if code := CheckBlock(&block); code != "" {
		r.skip(line, code)
		return nil
	}
	if err := r.admit(); err != nil {
		return err
	}
	r.take(block)
	return nil
}

// ReadBlocksJSON reads {"format":"solarr-blocks","version":1,"entries":[...]}.
func ReadBlocksJSON(source io.Reader, take func(Block)) (Report, error) {
	r := &blockReader{take: take, tally: tally{limit: MaxBlocks}}
	err := readJSON(source, blockFormat, "entries", func(number int, raw json.RawMessage) error {
		var block Block
		if err := json.Unmarshal(raw, &block); err != nil {
			r.skip(number, ProblemRow)
			return nil //nolint:nilerr // a bad line is counted, the read goes on
		}
		return r.entry(number, block)
	})
	return r.report, err
}

// ReadBlocksCSV reads a header row naming the columns, then one entry per row; lines starting with # are notes.
func ReadBlocksCSV(source io.Reader, take func(Block)) (Report, error) {
	r := &blockReader{take: take, tally: tally{limit: MaxBlocks}}
	err := readCSV(source, "value", func(line int) { r.skip(line, ProblemRow) }, func(line int, value func(string) string) error {
		if strings.HasPrefix(value("type"), "#") {
			return nil
		}
		return r.entry(line, Block{Type: value("type"), Match: value("match"), Value: value("value"), Name: value("name"),
			Category: value("category"), Note: value("note"), Source: value("source"), Licence: value("licence"),
			Allow: slices.Contains([]string{"1", "true", "yes"}, strings.ToLower(strings.TrimSpace(value("allow"))))})
	})
	return r.report, err
}

// NewBlockWriter starts a block list; format is "json" or "csv".
func NewBlockWriter(out io.Writer, format string) (*Writer[Block], error) {
	return newWriter(out, format, blockFormat, "entries", blockColumns, func(b Block) []string {
		allow := ""
		if b.Allow {
			allow = "yes"
		}
		return []string{b.Type, b.Match, b.Value, b.Name, b.Category, b.Note, b.Source, b.Licence, allow}
	})
}
