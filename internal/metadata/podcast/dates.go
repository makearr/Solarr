package podcast

import (
	"strings"
	"time"
)

// publishedDay is the day an RSS date names, in the zone it states: RFC 822 with or without the weekday, a few
// spellings feeds use; empty for one it cannot read.
func publishedDay(text string) string {
	text = strings.TrimSpace(text)
	for _, layout := range []string{time.RFC1123Z, time.RFC1123, "Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST", "2 Jan 2006 15:04:05 -0700", time.RFC3339} {
		if parsed, err := time.Parse(layout, text); err == nil {
			return parsed.Format("2006-01-02")
		}
	}
	return ""
}
