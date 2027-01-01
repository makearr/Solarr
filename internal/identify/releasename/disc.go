package releasename

import (
	"regexp"
	"strconv"
	"strings"
)

// discFolderRe is a folder naming one disc of a set: "CD1", "Disc 2", "Disk-3", "Vol. 4", "DVD1", "Digital Media 01",
// "Side A", each optionally followed by a title ("CD1 - Live", "CD 1, Opening Night") (section 11.9).
var discFolderRe = regexp.MustCompile(`(?i)^(cd|dis[ck]|dvd|bd|blu-?ray|vol(?:ume)?|digital media|side)\.?\s*[-_#]?\s*(\d{1,2}|[a-d])(?:\s*[-:,(\[].*)?$`)

// DiscFolder reads the medium ("cd", "vol") and the disc a folder name stands for ("CD2 - Live" is "cd" 2, "Side B" is
// "side" 2); false for any other name.
func DiscFolder(name string) (medium string, number int, ok bool) {
	found := discFolderRe.FindStringSubmatch(name)
	if found == nil {
		return "", 0, false
	}
	medium = strings.ToLower(found[1])
	if number, err := strconv.Atoi(found[2]); err == nil {
		return medium, number, true
	}
	return medium, int(strings.ToLower(found[2])[0]-'a') + 1, true
}
