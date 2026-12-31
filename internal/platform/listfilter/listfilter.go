// Package listfilter is the custom filter of a list: conditions of field, operator and value that a person builds and
// saves, parsed once from the request and turned into SQL by the reader that owns the field.
package listfilter

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Kind is what a field holds, which decides the operators it takes.
type Kind string

// The field kinds.
const (
	Text   Kind = "text"
	Number Kind = "number"
	Bool   Kind = "bool"
	Enum   Kind = "enum"
	// Date takes a day ("2006-01-02") or a number of days around today.
	Date Kind = "date"
)

// Field declares one filterable field of a list; Choices are the values of an Enum, Valid those of an Enum whose values
// are the library's own (a quality profile's id) and so not known here.
type Field struct {
	Kind    Kind
	Choices []string
	Valid   func(value string) bool
}

// Condition is one rule of a filter; all rules of a filter must hold.
type Condition struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

var operators = map[Kind][]string{
	Text:   {"contains", "not_contains", "is", "is_not", "starts_with"},
	Number: {"eq", "ne", "gt", "ge", "lt", "le"},
	Bool:   {"is"},
	Enum:   {"is", "is_not"},
	Date:   {"before", "after", "in_next", "not_in_next", "in_last", "not_in_last"},
}

// maxDays bounds a relative date, well past any airing.
const maxDays = 36500

// maxConditions bounds one filter: a list is not a query language.
const maxConditions = 12

// A text value is a few words: each word becomes a predicate, and a whole filter stays small.
const (
	maxTextBytes  = 200
	maxTextWords  = 8
	maxFilterSize = 8 << 10
)

// Parse reads the conditions a request carries as a JSON array; empty is no filter. Every problem is reported at once,
// naming the condition, so a person can fix a saved filter that no longer fits.
func Parse(raw string, fields map[string]Field) ([]Condition, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	if len(raw) > maxFilterSize {
		return nil, fmt.Errorf("a filter is at most %d bytes", maxFilterSize)
	}
	var conditions []Condition
	if err := json.Unmarshal([]byte(raw), &conditions); err != nil {
		return nil, fmt.Errorf("the filter is not a list of conditions: %w", err)
	}
	if len(conditions) > maxConditions {
		return nil, fmt.Errorf("a filter has at most %d conditions", maxConditions)
	}
	var problems []string
	for index, condition := range conditions {
		field, known := fields[condition.Field]
		switch {
		case !known:
			problems = append(problems, fmt.Sprintf("condition %d: %q is not a field of this list", index+1, condition.Field))
			continue
		case !slices.Contains(operators[field.Kind], condition.Op):
			problems = append(problems, fmt.Sprintf("condition %d: %q does not take %q", index+1, condition.Field, condition.Op))
			continue
		}
		switch field.Kind {
		case Number:
			if number, err := strconv.ParseFloat(condition.Value, 64); err != nil || math.IsNaN(number) || math.IsInf(number, 0) {
				problems = append(problems, fmt.Sprintf("condition %d: %q is not a number", index+1, condition.Value))
			}
		case Bool:
			if condition.Value != "true" && condition.Value != "false" {
				problems = append(problems, fmt.Sprintf("condition %d: %q is not true or false", index+1, condition.Value))
			}
		case Enum:
			if field.Valid != nil {
				if !field.Valid(condition.Value) {
					problems = append(problems, fmt.Sprintf("condition %d: %q is not a value of %s", index+1, condition.Value, condition.Field))
				}
			} else if !slices.Contains(field.Choices, condition.Value) {
				problems = append(problems, fmt.Sprintf("condition %d: %q is not one of %s", index+1, condition.Value, strings.Join(field.Choices, ", ")))
			}
		case Date:
			if condition.Op == "before" || condition.Op == "after" {
				if _, err := time.Parse(time.DateOnly, condition.Value); err != nil {
					problems = append(problems, fmt.Sprintf("condition %d: %q is not a date", index+1, condition.Value))
				}
			} else if days, err := strconv.Atoi(condition.Value); err != nil || days < 0 || days > maxDays {
				problems = append(problems, fmt.Sprintf("condition %d: %q is not a number of days", index+1, condition.Value))
			}
		case Text:
			if len(condition.Value) > maxTextBytes {
				problems = append(problems, fmt.Sprintf("condition %d: the text is at most %d bytes", index+1, maxTextBytes))
			} else if len(strings.Fields(condition.Value)) > maxTextWords {
				problems = append(problems, fmt.Sprintf("condition %d: the text is at most %d words", index+1, maxTextWords))
			}
		}
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	return conditions, nil
}

// SQL is the condition as a predicate over a column or expression, with its arguments; a Bool field is read as a
// truth value of the expression, so "photo is false" is NOT (expression).
func (c Condition) SQL(kind Kind, expression string) (string, []any) {
	switch kind {
	case Text:
		lower := "LOWER(" + expression + ")"
		value := asciiLower(c.Value)
		switch c.Op {
		case "contains":
			return containsWords(lower, value)
		case "not_contains":
			sql, args := containsWords(lower, value)
			return "NOT (" + sql + ")", args
		case "starts_with":
			return lower + " LIKE ? ESCAPE '\\'", []any{escapeLike(value) + "%"}
		case "is":
			return lower + " = ?", []any{value}
		default:
			return lower + " <> ?", []any{value}
		}
	case Number:
		number, _ := strconv.ParseFloat(c.Value, 64)
		symbol := map[string]string{"eq": "=", "ne": "<>", "gt": ">", "ge": ">=", "lt": "<", "le": "<="}[c.Op]
		return "(" + expression + ") " + symbol + " ?", []any{number}
	case Bool:
		if c.Value == "true" {
			return "(" + expression + ")", nil
		}
		return "NOT (" + expression + ")", nil
	default:
		if c.Op == "is_not" {
			return "(" + expression + ") <> ?", []any{c.Value}
		}
		return "(" + expression + ") = ?", []any{c.Value}
	}
}

// DateSQL is a Date condition over an expression that is a day ("2006-01-02") or empty for none, which only a negated
// relative condition holds of.
func (c Condition) DateSQL(expression string, today time.Time) (string, []any) {
	switch c.Op {
	case "before":
		return "((" + expression + ") <> '' AND (" + expression + ") < ?)", []any{c.Value}
	case "after":
		return "(" + expression + ") > ?", []any{c.Value}
	}
	days, _ := strconv.Atoi(c.Value)
	from, to := today, today.AddDate(0, 0, days)
	if strings.HasSuffix(c.Op, "in_last") {
		from, to = today.AddDate(0, 0, -days), today
	}
	within := "(" + expression + ") BETWEEN ? AND ?"
	if strings.HasPrefix(c.Op, "not_") {
		within = "(" + expression + ") NOT BETWEEN ? AND ?"
	}
	return within, []any{from.Format(time.DateOnly), to.Format(time.DateOnly)}
}

// containsWords needs every word somewhere in the text, in any order; a trailing space means the last word is finished
// ("kat " is not "kate").
func containsWords(lower, value string) (string, []any) {
	words := strings.Fields(value)
	finished := strings.HasSuffix(value, " ")
	if len(words) <= 1 && !finished {
		return lower + " LIKE ? ESCAPE '\\'", []any{"%" + escapeLike(value) + "%"}
	}
	var parts []string
	var args []any
	for index, word := range words {
		escaped := escapeLike(word)
		if finished && index == len(words)-1 {
			parts = append(parts, "("+lower+" LIKE ? ESCAPE '\\' OR "+lower+" LIKE ? ESCAPE '\\')")
			args = append(args, "%"+escaped+" %", "%"+escaped)
			continue
		}
		parts = append(parts, lower+" LIKE ? ESCAPE '\\'")
		args = append(args, "%"+escaped+"%")
	}
	if len(parts) == 0 {
		return "1 = 1", nil
	}
	return strings.Join(parts, " AND "), args
}

func escapeLike(text string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(text)
}

// asciiLower lowers the way SQLite's LOWER does, A-Z only: lowering "É" here alone would make "Édith" match nothing.
func asciiLower(text string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, text)
}
