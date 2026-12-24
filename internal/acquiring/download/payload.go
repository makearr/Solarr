package download

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"strings"
)

// PayloadFile is one file a release says it holds: a claim until the file is here.
type PayloadFile struct {
	Path string
	Size int64
}

// The bounds of a file list read from a stranger's torrent or NZB; a longer or deeper one is not read at all.
const (
	maxPayloadFiles = 20000
	maxPayloadPath  = 1024
)

// Payload reads what a torrent or NZB says it holds. complete is false when some file's name could not be read, so
// only what a listed file is can be trusted, never what is absent. A magnet link or unreadable bytes list nothing.
func Payload(protocol string, release []byte) (files []PayloadFile, complete bool) {
	switch protocol {
	case "torrent":
		return torrentFiles(release)
	case "usenet":
		return nzbFiles(release)
	}
	return nil, false
}

// dictionary walks one bencoded dictionary, handing each key and the bytes of its value to visit.
func dictionary(data []byte, visit func(key string, value []byte) bool) bool {
	if len(data) == 0 || data[0] != 'd' {
		return false
	}
	position := 1
	for position < len(data) && data[position] != 'e' {
		key, next, err := readString(data, position)
		if err != nil {
			return false
		}
		end, err := skipValue(data, next)
		if err != nil || !visit(key, data[next:end]) {
			return false
		}
		position = end
	}
	return position < len(data)
}

func bencodedString(value []byte) (string, bool) {
	if len(value) == 0 || value[0] < '0' || value[0] > '9' {
		return "", false
	}
	text, end, err := readString(value, 0)
	return text, err == nil && end == len(value)
}

func bencodedInt(value []byte) int64 {
	var out int64
	for _, c := range value {
		if c >= '0' && c <= '9' && out < 1<<55 {
			out = out*10 + int64(c-'0')
		}
	}
	return out
}

func torrentFiles(release []byte) ([]PayloadFile, bool) {
	if _, magnet := magnetLink(release); magnet {
		return nil, false
	}
	start, end, err := infoSpan(release)
	if err != nil {
		return nil, false
	}
	var name string
	var length int64
	var list, tree []byte
	if !dictionary(release[start:end], func(key string, value []byte) bool {
		switch key {
		case "name":
			name, _ = bencodedString(value)
		case "length":
			length = bencodedInt(value)
		case "files":
			list = value
		case "file tree":
			tree = value
		}
		return true
	}) {
		return nil, false
	}
	switch {
	case list != nil:
		return listedFiles(list)
	case tree != nil:
		var files []PayloadFile
		if !treeFiles(tree, "", maxNesting, &files) {
			return nil, false
		}
		return files, true
	case name != "" && len(name) <= maxPayloadPath:
		return []PayloadFile{{Path: name, Size: length}}, true
	}
	return nil, false
}

// listedFiles reads a v1 torrent's "files" list.
func listedFiles(list []byte) ([]PayloadFile, bool) {
	if len(list) == 0 || list[0] != 'l' {
		return nil, false
	}
	var files []PayloadFile
	position := 1
	for position < len(list) && list[position] != 'e' {
		end, err := skipValue(list, position)
		if err != nil || len(files) >= maxPayloadFiles {
			return nil, false
		}
		var file PayloadFile
		ok := dictionary(list[position:end], func(key string, value []byte) bool {
			switch key {
			case "length":
				file.Size = bencodedInt(value)
			case "path":
				joined, ok := pathList(value)
				file.Path = joined
				return ok
			}
			return true
		})
		if !ok || file.Path == "" {
			return nil, false
		}
		files = append(files, file)
		position = end
	}
	return files, true
}

func pathList(value []byte) (string, bool) {
	if len(value) == 0 || value[0] != 'l' {
		return "", false
	}
	var parts []string
	length, position := 0, 1
	for position < len(value) && value[position] != 'e' {
		part, next, err := readString(value, position)
		if err != nil {
			return "", false
		}
		if length += len(part) + 1; length > maxPayloadPath {
			return "", false
		}
		parts = append(parts, part)
		position = next
	}
	return strings.Join(parts, "/"), true
}

// treeFiles reads a v2 torrent's "file tree": a file is the dictionary under the empty key.
func treeFiles(tree []byte, parent string, levels int, files *[]PayloadFile) bool {
	if levels == 0 {
		return false
	}
	return dictionary(tree, func(key string, value []byte) bool {
		if key == "" {
			var size int64
			dictionary(value, func(field string, found []byte) bool {
				if field == "length" {
					size = bencodedInt(found)
				}
				return true
			})
			*files = append(*files, PayloadFile{Path: parent, Size: size})
			return len(*files) <= maxPayloadFiles
		}
		joined := path.Join(parent, key)
		return len(joined) <= maxPayloadPath && treeFiles(value, joined, levels-1, files)
	})
}

// nzbFiles reads each file's name from its subject, where posters quote it.
func nzbFiles(release []byte) ([]PayloadFile, bool) {
	decoder := xml.NewDecoder(bytes.NewReader(release))
	decoder.Strict = false
	decoder.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) { return input, nil }
	var files []PayloadFile
	complete, read := true, 0
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return files, complete && read > 0
		}
		if err != nil {
			return nil, false
		}
		element, ok := token.(xml.StartElement)
		if !ok || element.Name.Local != "file" {
			continue
		}
		if read++; read > maxPayloadFiles {
			return nil, false
		}
		var file struct {
			Subject  string `xml:"subject,attr"`
			Segments []struct {
				Bytes int64 `xml:"bytes,attr"`
			} `xml:"segments>segment"`
		}
		if err := decoder.DecodeElement(&file, &element); err != nil {
			return nil, false
		}
		name := subjectName(file.Subject)
		if name == "" {
			complete = false
			continue
		}
		var size int64
		for _, segment := range file.Segments {
			size += segment.Bytes
		}
		files = append(files, PayloadFile{Path: name, Size: size})
	}
}

// subjectName is the quoted file name of a yEnc subject; "" when the subject quotes none.
func subjectName(subject string) string {
	open := strings.IndexByte(subject, '"')
	closing := strings.LastIndexByte(subject, '"')
	if open < 0 || closing <= open+1 || closing-open > maxPayloadPath {
		return ""
	}
	return strings.TrimSpace(subject[open+1 : closing])
}
