package metacache

import (
	"encoding/json"
	"strings"
	"time"
)

// maxNothingBytes bounds what is read as an empty answer: one that found nothing is short, a record is not.
const maxNothingBytes = 4 << 10

// Lifetime is how long body is served before the provider is asked again: fresh, but an answer holding nothing only
// as long as a 404, so one bad query does not stick. A fresh of zero means for good.
func Lifetime(body string, fresh time.Duration) time.Duration {
	if !Nothing(body) || (fresh > 0 && fresh < NotFoundFresh) {
		return fresh
	}
	return NotFoundFresh
}

// Nothing reports whether a JSON answer found nothing: all of it blank, or an envelope whose lists are all empty. A
// record with an identity of its own is something, however many of its lists are empty.
func Nothing(body string) bool {
	if len(body) > maxNothingBytes {
		return false
	}
	var value any
	if json.Unmarshal([]byte(body), &value) != nil {
		return false
	}
	if blank(value) {
		return true
	}
	var seen contents
	seen.read("", value)
	return seen.emptyLists > 0 && !seen.something
}

// blank is null, an empty list, or an object holding only blank values.
func blank(value any) bool {
	switch held := value.(type) {
	case nil:
		return true
	case []any:
		return len(held) == 0
	case map[string]any:
		for _, inner := range held {
			if !blank(inner) {
				return false
			}
		}
		return true
	}
	return false
}

// envelopeFields name what a provider says about an answer rather than in it: paging, status, timestamps, the echoed query.
var envelopeFields = map[string]bool{
	"total": true, "totalresults": true, "totalpages": true, "totalitems": true, "totalrecords": true, "totalhits": true,
	"numfound": true, "numfoundexact": true, "page": true, "pages": true, "currentpage": true, "lastpage": true,
	"perpage": true, "pagesize": true, "hasnextpage": true, "hasmore": true, "next": true, "previous": true, "prev": true,
	"first": true, "last": true, "self": true, "offset": true, "limit": true, "start": true, "rows": true,
	"created": true, "updated": true, "timestamp": true, "took": true, "status": true, "statuscode": true,
	"result": true, "success": true, "message": true, "query": true, "q": true, "search": true,
}

// envelope also takes the counts and offsets a provider names after its list, as in "release-group-count".
func envelope(field string) bool {
	field = strings.ToLower(strings.NewReplacer("-", "", "_", "").Replace(field))
	return envelopeFields[field] || strings.HasSuffix(field, "count") || strings.HasSuffix(field, "offset")
}

type contents struct {
	emptyLists int
	something  bool
}

func (c *contents) read(field string, value any) {
	switch held := value.(type) {
	case nil:
	case []any:
		if len(held) == 0 {
			c.emptyLists++
		} else {
			c.something = true
		}
	case map[string]any:
		for name, inner := range held {
			c.read(name, inner)
		}
	default:
		if held != "" && held != false && held != 0.0 && !envelope(field) {
			c.something = true
		}
	}
}
