package download

import (
	"bytes"
	"crypto/sha1" //nolint:gosec // BitTorrent's own info hash is SHA-1, an identity and not a security measure
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// ErrNoInfoHash reports bytes that are not a torrent file or a magnet link naming a BitTorrent info hash.
var ErrNoInfoHash = errors.New("download: no info hash in the torrent")

// InfoHash answers the lowercase hex info hash of a torrent file's bytes, or of a magnet link.
func InfoHash(file []byte) (string, error) {
	if magnet, ok := magnetLink(file); ok {
		return magnetHash(magnet)
	}
	start, end, err := infoSpan(file)
	if err != nil {
		return "", err
	}
	if v2Only(file[start:end]) {
		// Clients list a v2-only torrent under the first 20 bytes of the SHA-256 of its info dictionary.
		sum := sha256.Sum256(file[start:end])
		return hex.EncodeToString(sum[:20]), nil
	}
	sum := sha1.Sum(file[start:end]) //nolint:gosec // see above
	return hex.EncodeToString(sum[:]), nil
}

// v2Only says whether an info dictionary is BitTorrent v2 with no v1 part: "meta version" 2 and no "pieces".
// A hybrid torrent has both and is listed by its v1 hash.
func v2Only(info []byte) bool {
	hasPieces, metaV2 := false, false
	position := 1
	for position < len(info) && info[position] != 'e' {
		key, next, err := readString(info, position)
		if err != nil {
			return false
		}
		valueEnd, err := skipValue(info, next)
		if err != nil {
			return false
		}
		switch key {
		case "pieces":
			hasPieces = true
		case "meta version":
			metaV2 = string(info[next:valueEnd]) == "i2e"
		}
		position = valueEnd
	}
	return metaV2 && !hasPieces
}

// magnetLink is the magnet link an indexer sent in place of a torrent file, if it did.
func magnetLink(file []byte) (string, bool) {
	trimmed := bytes.TrimSpace(file)
	if !bytes.HasPrefix(trimmed, []byte("magnet:")) {
		return "", false
	}
	return string(trimmed), true
}

func magnetHash(magnet string) (string, error) {
	parsed, err := url.Parse(magnet)
	if err != nil {
		return "", ErrNoInfoHash
	}
	for _, topic := range parsed.Query()["xt"] {
		btih, found := strings.CutPrefix(strings.ToLower(topic), "urn:btih:")
		if !found {
			continue
		}
		switch len(btih) {
		case 40:
			if _, err := hex.DecodeString(btih); err == nil {
				return btih, nil
			}
		case 32:
			if raw, err := base32.StdEncoding.DecodeString(strings.ToUpper(btih)); err == nil {
				return hex.EncodeToString(raw), nil
			}
		}
	}
	// A v2-only magnet: the multihash is 1220 (SHA-256, 32 bytes) and clients list the first 20 bytes of it.
	for _, topic := range parsed.Query()["xt"] {
		if btmh, found := strings.CutPrefix(strings.ToLower(topic), "urn:btmh:1220"); found && len(btmh) == 64 {
			if _, err := hex.DecodeString(btmh); err == nil {
				return btmh[:40], nil
			}
		}
	}
	return "", ErrNoInfoHash
}

// infoSpan finds the byte range of the top-level "info" value of a bencoded torrent, which is what the hash covers.
func infoSpan(data []byte) (start, end int, err error) {
	if len(data) == 0 || data[0] != 'd' {
		return 0, 0, ErrNoInfoHash
	}
	position := 1
	for position < len(data) && data[position] != 'e' {
		key, next, err := readString(data, position)
		if err != nil {
			return 0, 0, err
		}
		valueEnd, err := skipValue(data, next)
		if err != nil {
			return 0, 0, err
		}
		if key == "info" {
			return next, valueEnd, nil
		}
		position = valueEnd
	}
	return 0, 0, ErrNoInfoHash
}

func readString(data []byte, position int) (string, int, error) {
	colon := position
	for colon < len(data) && data[colon] != ':' {
		colon++
	}
	length, err := strconv.Atoi(string(data[position:min(colon, len(data))]))
	// Compared as what is left, not as colon+1+length: a length near the integer limit would wrap that sum negative.
	if err != nil || colon >= len(data) || length < 0 || length > len(data)-colon-1 {
		return "", 0, ErrNoInfoHash
	}
	return string(data[colon+1 : colon+1+length]), colon + 1 + length, nil
}

// maxNesting bounds how deep a torrent's lists and dictionaries go: the file is a stranger's, and running out of stack
// ends the process.
const maxNesting = 512

func skipValue(data []byte, position int) (int, error) { return skipNested(data, position, maxNesting) }

func skipNested(data []byte, position, levels int) (int, error) {
	if position >= len(data) || levels == 0 {
		return 0, ErrNoInfoHash
	}
	switch c := data[position]; {
	case c == 'i':
		for end := position; end < len(data); end++ {
			if data[end] == 'e' {
				return end + 1, nil
			}
		}
		return 0, ErrNoInfoHash
	case c == 'l' || c == 'd':
		position++
		for position < len(data) && data[position] != 'e' {
			var err error
			if position, err = skipNested(data, position, levels-1); err != nil {
				return 0, err
			}
		}
		if position >= len(data) {
			return 0, ErrNoInfoHash
		}
		return position + 1, nil
	case c >= '0' && c <= '9':
		_, next, err := readString(data, position)
		return next, err
	}
	return 0, ErrNoInfoHash
}

// TorrentContentHash identifies what a torrent downloads, as NZBContentHash does an NZB: the info hash, which every
// indexer listing the same torrent shares. Empty when the bytes name none.
func TorrentContentHash(file []byte) string {
	hash, err := InfoHash(file)
	if err != nil {
		return ""
	}
	return "bt:" + hash
}

// TorrentName answers the name a torrent's content is saved under: the info dictionary's name, or a magnet link's
// display name. Empty when the bytes name none.
func TorrentName(file []byte) string {
	if magnet, ok := magnetLink(file); ok {
		if parsed, err := url.Parse(magnet); err == nil {
			return parsed.Query().Get("dn")
		}
		return ""
	}
	start, end, err := infoSpan(file)
	if err != nil {
		return ""
	}
	info := file[start:end]
	position := 1
	for position < len(info) && info[position] != 'e' {
		key, next, err := readString(info, position)
		if err != nil {
			return ""
		}
		if key == "name" {
			name, _, err := readString(info, next)
			if err != nil {
				return ""
			}
			return name
		}
		if position, err = skipValue(info, next); err != nil {
			return ""
		}
	}
	return ""
}
