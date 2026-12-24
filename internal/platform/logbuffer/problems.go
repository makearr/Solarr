package logbuffer

import (
	"cmp"
	"context"
	"hash/fnv"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
)

// problemsKept bounds the groups; the one seen longest ago makes room.
const problemsKept = 200

// Problem is every warning or error of one fingerprint since the process started.
type Problem struct {
	ID    string
	Count int
	First Record
	// Latest is the newest line, and Level the worst one seen.
	Latest Record
	Level  string
	// Shape is the error text with what differs between occurrences taken out.
	Shape string
	// Reviewed lasts until the problem happens again.
	Reviewed bool
}

var variable = []struct {
	pattern *regexp.Regexp
	with    string
}{
	{regexp.MustCompile(`[a-z][a-z0-9+.-]*://[^\s"']+`), "<url>"},
	{regexp.MustCompile(`"[^"]*"|'[^']*'`), "<text>"},
	{regexp.MustCompile(`(^|[\s=(:])(/[^\s:,)]+)+`), "$1<path>"},
	{regexp.MustCompile(`\b[0-9a-fA-F]{8,}\b|\d+(\.\d+)*`), "<n>"},
}

// shape strips ids, numbers, addresses, paths and quoted names, so one fault over many files is one problem.
func shape(text string) string {
	for _, each := range variable {
		text = each.pattern.ReplaceAllString(text, each.with)
	}
	return text
}

func (b *buffer) noteLocked(record Record, failure string) {
	of := shape(failure)
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(shape(record.Message) + "\x00" + of))
	id := strconv.FormatUint(hash.Sum64(), 16)
	problem := b.problems[id]
	if problem == nil {
		if len(b.problems) >= problemsKept {
			var oldest *Problem
			for _, each := range b.problems {
				if oldest == nil || each.Latest.Time.Before(oldest.Latest.Time) {
					oldest = each
				}
			}
			delete(b.problems, oldest.ID)
		}
		if b.problems == nil {
			b.problems = map[string]*Problem{}
		}
		problem = &Problem{ID: id, First: record, Level: record.Level, Shape: of}
		b.problems[id] = problem
	}
	problem.Count++
	problem.Latest, problem.Reviewed = record, false
	if record.Level == slog.LevelError.String() {
		problem.Level = record.Level
	}
}

// Problems answers the groups, the most recently seen first.
func (r *Ring) Problems() []Problem {
	r.buf.mu.RLock()
	defer r.buf.mu.RUnlock()
	out := make([]Problem, 0, len(r.buf.problems))
	for _, each := range r.buf.problems {
		out = append(out, *each)
	}
	slices.SortFunc(out, func(a, b Problem) int {
		return cmp.Or(b.Latest.Time.Compare(a.Latest.Time), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// Review marks a problem seen; false when there is none of that id.
func (r *Ring) Review(id string) bool {
	r.buf.mu.Lock()
	defer r.buf.mu.Unlock()
	problem, found := r.buf.problems[id]
	if found {
		problem.Reviewed = true
	}
	return found
}

type contextKey struct{}

// With adds an attribute to every line logged with the returned context, such as a job or request id.
func With(ctx context.Context, attr slog.Attr) context.Context {
	held, _ := ctx.Value(contextKey{}).([]slog.Attr)
	return context.WithValue(ctx, contextKey{}, append(slices.Clip(held), attr))
}
