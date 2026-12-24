package redact

import (
	"slices"
	"strings"
)

const pathMark = "<path>"

// opensPath are the characters a path may follow.
const opensPath = " \t\"'`=([{<>,:|"

var shares = []string{"smb://", "file://", "nfs://"}

// hide strikes out every path of a line. A path holds spaces, so it runs to a boundary rather than to the next one:
// to the end of the line in a structured value, else as free text says.
func (r Redactor) hide(line string, structured bool) string {
	var out strings.Builder
	done := 0
	for i := 0; i < len(line); i++ {
		if !r.startsPath(line, i) {
			continue
		}
		end := len(line)
		switch quote := before(line, i); {
		case structured:
			// The quotes of a quoted scalar stay.
			if (quote == '"' || quote == '\'') && line[end-1] == quote {
				end--
			}
		case quote == '"':
			end = closingQuote(line, i)
		default:
			end = clauseEnd(line, i)
		}
		out.WriteString(line[done:i])
		out.WriteString(pathMark)
		done, i = end, end-1
	}
	out.WriteString(line[done:])
	return out.String()
}

func before(line string, i int) byte {
	if i == 0 {
		return 0
	}
	return line[i-1]
}

// startsPath reports whether a folder Solarr knows, or anything shaped like an absolute path, begins at i.
func (r Redactor) startsPath(line string, i int) bool {
	rest := line[i:]
	if slices.ContainsFunc(r.folders, func(folder string) bool { return strings.HasPrefix(rest, folder) }) {
		return true
	}
	if i > 0 && !strings.ContainsRune(opensPath, rune(line[i-1])) {
		return false
	}
	switch {
	// A share's address is a path and holds spaces like one.
	case slices.ContainsFunc(shares, func(scheme string) bool { return strings.HasPrefix(rest, scheme) }):
		return true
	case strings.HasPrefix(rest, "/"):
		// "a / b" is no path, and "://" belongs to an address.
		return len(rest) > 1 && rest[1] != ' ' && (before(line, i) != ':' || rest[1] != '/')
	case strings.HasPrefix(rest, `\\`):
		return len(rest) > 2 && rest[2] != ' '
	}
	return len(rest) > 2 && rest[1] == ':' && (rest[2] == '\\' || rest[2] == '/' && !strings.HasPrefix(rest[2:], "//")) &&
		(rest[0]|0x20 >= 'a' && rest[0]|0x20 <= 'z')
}

// closingQuote is where the first unescaped double quote after i stands, else the end of the line.
func closingQuote(line string, i int) int {
	escaped := false
	for ; i < len(line); i++ {
		switch {
		case escaped:
			escaped = false
		case line[i] == '\\':
			escaped = true
		case line[i] == '"':
			return i
		}
	}
	return len(line)
}

// clauseEnd is the ": " that ends a path in an error chain: one followed by no further path, since a title may hold it.
func clauseEnd(line string, i int) int {
	for {
		at := strings.Index(line[i:], ": ")
		if at < 0 {
			return len(line)
		}
		end := i + at
		next, _, _ := strings.Cut(line[end+2:], ": ")
		if strings.HasPrefix(next, "input/output error") || !strings.ContainsAny(next, `/\`) {
			return end
		}
		i = end + 2
	}
}

// Attr redacts one "key=value" of a log record. An error reads as free text; anything else is a structured value,
// and one kept under a path's name goes whole, relative or not.
func (r Redactor) Attr(pair string) string {
	key, value, _ := strings.Cut(pair, "=")
	name := strings.ToLower(key[strings.LastIndexByte(key, '.')+1:])
	if name == "error" || name == "err" || name == "panic" {
		return r.Text(pair)
	}
	namesPath := slices.ContainsFunc([]string{"path", "dir", "folder", "file", "root"}, func(suffix string) bool { return strings.HasSuffix(name, suffix) })
	if r.paths && namesPath && strings.ContainsAny(value, `/\`) {
		return key + "=" + pathMark
	}
	return r.Document(pair)
}
