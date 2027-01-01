package subtitlefile

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Content is what a text subtitle's own lines show.
type Content struct {
	Cues int
	// Described counts the cues that describe a sound in brackets or name a speaker.
	Described int
	// End is when the last cue ends.
	End time.Duration
}

var (
	cueTimes = regexp.MustCompile(`(?:\d+:)?\d{1,2}:\d{2}[,.]\d{1,3}\s*-->\s*((?:\d+:)?\d{1,2}:\d{2}[,.]\d{1,3})`)
	// styling is what a cue carries besides its words.
	styling = regexp.MustCompile(`<[^>]*>|\{[^}]*\}`)
	// described is a bracketed sound description, or a speaker's name in capitals before a colon.
	described = regexp.MustCompile(`[\[(][^\[\]()]{2,}[\])]|(?m)^\s*(?:-\s*)?\p{Lu}[\p{Lu} .'\d]{1,20}:`)
)

// Read counts the cues of an SRT, WebVTT or ASS text; a picture format answers none.
func Read(data []byte) Content {
	var content Content
	add := func(text string, end time.Duration) {
		content.Cues++
		content.End = max(content.End, end)
		if described.MatchString(styling.ReplaceAllString(text, "")) {
			content.Described++
		}
	}
	lines := strings.Split(string(bytes.ReplaceAll(data, []byte("\r"), nil)), "\n")
	for index := 0; index < len(lines); index++ {
		line := lines[index]
		// An ASS line carries its two times and nine fields before the words.
		if rest, found := strings.CutPrefix(line, "Dialogue:"); found {
			if fields := strings.SplitN(rest, ",", 10); len(fields) == 10 {
				add(strings.ReplaceAll(fields[9], `\N`, "\n"), clockTime(fields[2]))
			}
			continue
		}
		times := cueTimes.FindStringSubmatch(line)
		if times == nil {
			continue
		}
		var text []string
		for index+1 < len(lines) && strings.TrimSpace(lines[index+1]) != "" {
			index++
			text = append(text, lines[index])
		}
		add(strings.Join(text, "\n"), clockTime(times[1]))
	}
	return content
}

// clockTime reads "1:02:03,450" and its shorter forms; zero when it is none.
func clockTime(text string) time.Duration {
	var seconds float64
	for _, part := range strings.Split(strings.ReplaceAll(strings.TrimSpace(text), ",", "."), ":") {
		value, err := strconv.ParseFloat(part, 64)
		if err != nil {
			return 0
		}
		seconds = seconds*60 + value
	}
	return time.Duration(seconds * float64(time.Second))
}
