package listfilter_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/makearr/Solarr/internal/platform/listfilter"
)

var fields = map[string]listfilter.Field{
	"name":      {Kind: listfilter.Text},
	"series":    {Kind: listfilter.Number},
	"monitored": {Kind: listfilter.Bool},
	"role":      {Kind: listfilter.Enum, Choices: []string{"actor", "director"}},
}

func TestParse_AcceptsKnownFieldsAndReportsEveryProblem(t *testing.T) {
	got, err := listfilter.Parse(`[{"field":"series","op":"gt","value":"3"},{"field":"role","op":"is","value":"actor"}]`, fields)
	if err != nil || len(got) != 2 {
		t.Fatalf("Parse = %+v, %v", got, err)
	}
	_, err = listfilter.Parse(`[{"field":"nope","op":"is","value":"x"},{"field":"series","op":"contains","value":"x"},{"field":"series","op":"gt","value":"many"},{"field":"role","op":"is","value":"cook"},{"field":"monitored","op":"is","value":"maybe"}]`, fields)
	if err == nil {
		t.Fatal("want problems")
	}
	for _, want := range []string{`condition 1: "nope"`, `condition 2: "series" does not take "contains"`, `condition 3: "many" is not a number`, `condition 4: "cook" is not one of actor, director`, `condition 5: "maybe"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not say %q", err, want)
		}
	}
	if none, err := listfilter.Parse("", fields); none != nil || err != nil {
		t.Errorf("empty = %+v, %v", none, err)
	}
}

func TestCondition_SQL(t *testing.T) {
	cases := []struct {
		condition listfilter.Condition
		kind      listfilter.Kind
		sql       string
		args      []any
	}{
		{listfilter.Condition{Field: "name", Op: "contains", Value: "50%_Cent"}, listfilter.Text, `LOWER(p.name) LIKE ? ESCAPE '\'`, []any{`%50\%\_cent%`}},
		{listfilter.Condition{Field: "name", Op: "contains", Value: "Kat Kiss"}, listfilter.Text, `LOWER(p.name) LIKE ? ESCAPE '\' AND LOWER(p.name) LIKE ? ESCAPE '\'`, []any{"%kat%", "%kiss%"}},
		{listfilter.Condition{Field: "name", Op: "contains", Value: "Kat "}, listfilter.Text, `(LOWER(p.name) LIKE ? ESCAPE '\' OR LOWER(p.name) LIKE ? ESCAPE '\')`, []any{"%kat %", "%kat"}},
		{listfilter.Condition{Field: "name", Op: "not_contains", Value: "Kat Kiss"}, listfilter.Text, `NOT (LOWER(p.name) LIKE ? ESCAPE '\' AND LOWER(p.name) LIKE ? ESCAPE '\')`, []any{"%kat%", "%kiss%"}},
		{listfilter.Condition{Field: "name", Op: "is_not", Value: "Bob"}, listfilter.Text, `LOWER(p.name) <> ?`, []any{"bob"}},
		{listfilter.Condition{Field: "series", Op: "ge", Value: "3"}, listfilter.Number, `(p.n) >= ?`, []any{3.0}},
		{listfilter.Condition{Field: "monitored", Op: "is", Value: "false"}, listfilter.Bool, `NOT (p.m)`, nil},
		{listfilter.Condition{Field: "role", Op: "is_not", Value: "actor"}, listfilter.Enum, `(p.r) <> ?`, []any{"actor"}},
	}
	for _, c := range cases {
		expression := map[listfilter.Kind]string{listfilter.Text: "p.name", listfilter.Number: "p.n", listfilter.Bool: "p.m", listfilter.Enum: "p.r"}[c.kind]
		sql, args := c.condition.SQL(c.kind, expression)
		if sql != c.sql || !reflect.DeepEqual(args, c.args) {
			t.Errorf("%+v: SQL = %q %v, want %q %v", c.condition, sql, args, c.sql, c.args)
		}
	}
}

// SEC-10: a text value is bounded in bytes and words, and a whole filter in size.
func TestParse_BoundsTextAndTheWholeFilter(t *testing.T) {
	filter := func(value string) string { return `[{"field":"name","op":"contains","value":"` + value + `"}]` }
	if _, err := listfilter.Parse(filter(strings.Repeat("a", 200)), fields); err != nil {
		t.Errorf("200 bytes: %v", err)
	}
	if _, err := listfilter.Parse(filter(strings.Repeat("a ", 7)+"a"), fields); err != nil {
		t.Errorf("8 words: %v", err)
	}
	if _, err := listfilter.Parse(filter(strings.Repeat("a", 201)), fields); err == nil || err.Error() != "condition 1: the text is at most 200 bytes" {
		t.Errorf("201 bytes: %v", err)
	}
	if _, err := listfilter.Parse(filter(strings.Repeat("a ", 8)+"a"), fields); err == nil || err.Error() != "condition 1: the text is at most 8 words" {
		t.Errorf("9 words: %v", err)
	}
	if _, err := listfilter.Parse(filter(strings.Repeat(" ", 9000)), fields); err == nil || err.Error() != "a filter is at most 8192 bytes" {
		t.Errorf("9000 bytes: %v", err)
	}
}

func TestDateSQL_ReadsDaysAroundToday(t *testing.T) {
	fields := map[string]listfilter.Field{"next": {Kind: listfilter.Date}}
	today := time.Date(2026, 3, 10, 23, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		op, value, sql string
		arguments      []any
	}{
		{"before", "2026-04-01", "((d) <> '' AND (d) < ?)", []any{"2026-04-01"}},
		{"after", "2026-04-01", "(d) > ?", []any{"2026-04-01"}},
		{"in_next", "7", "(d) BETWEEN ? AND ?", []any{"2026-03-10", "2026-03-17"}},
		{"not_in_next", "7", "(d) NOT BETWEEN ? AND ?", []any{"2026-03-10", "2026-03-17"}},
		{"in_last", "10", "(d) BETWEEN ? AND ?", []any{"2026-02-28", "2026-03-10"}},
		{"not_in_last", "0", "(d) NOT BETWEEN ? AND ?", []any{"2026-03-10", "2026-03-10"}},
	} {
		conditions, err := listfilter.Parse(`[{"field":"next","op":"`+tc.op+`","value":"`+tc.value+`"}]`, fields)
		if err != nil {
			t.Fatalf("%s: %v", tc.op, err)
		}
		if sql, arguments := conditions[0].DateSQL("d", today); sql != tc.sql || !reflect.DeepEqual(arguments, tc.arguments) {
			t.Errorf("%s = %q %v, want %q %v", tc.op, sql, arguments, tc.sql, tc.arguments)
		}
	}
	for _, bad := range [][2]string{{"before", "7"}, {"after", "soon"}, {"in_next", "-1"}, {"in_next", "2026-01-01"}, {"in_last", "99999"}, {"eq", "1"}} {
		if _, err := listfilter.Parse(`[{"field":"next","op":"`+bad[0]+`","value":"`+bad[1]+`"}]`, fields); err == nil {
			t.Errorf("%v was taken", bad)
		}
	}
}
