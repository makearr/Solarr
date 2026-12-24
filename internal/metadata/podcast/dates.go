package podcast

import (
	"strings"
	"time"
)

// dateLayouts are the spellings feeds use; a layout's "2" also reads "02".
var dateLayouts = []string{
	"Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST", "Mon, 2 Jan 2006 15:04 -0700", "Mon, 2 Jan 2006 15:04 MST",
	"2 Jan 2006 15:04:05 -0700", "2 Jan 2006 15:04:05 MST", time.RFC3339,
}

// publishedDay is the day an RSS date names, in the zone it states: RFC 822 with or without the weekday, a few
// spellings feeds use; empty for one it cannot read.
func publishedDay(text string) string {
	text = strings.TrimSpace(text)
	for _, layout := range dateLayouts {
		if parsed, err := time.Parse(layout, text); err == nil {
			return parsed.Format("2006-01-02")
		}
	}
	return ""
}
