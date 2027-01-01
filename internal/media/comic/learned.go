package comic

import (
	"context"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/learned"
	"github.com/makearr/Solarr/internal/importing/batch"
)

// ungrouped is a numbering rule's group for parts that have none.
const ungrouped = -1

// nameKeys are the parts a file's name and folders number it, without its embedded metadata.
func nameKeys(relPath string, manga bool) []library.PartKey {
	return PartKeys(claimsOfPath(relPath, Facts{}), manga)
}

// numberingKey names the files a lesson speaks for: one series title's, numbered as one kind.
func numberingKey(relPath, kind string) string {
	for _, claim := range claimsOfPath(relPath, Facts{}) {
		if series := learned.NameKey(claim.Series); series != "" {
			return MediaType + ":" + kind + ":" + series
		}
	}
	return ""
}

func wholeNumber(key library.PartKey) (kind string, number int, ok bool) {
	kind, printed, _ := strings.Cut(key.MediaRef, ":")
	number, err := strconv.Atoi(printed)
	return kind, number, err == nil
}

func partKey(kind string, number int) library.PartKey {
	printed := strconv.Itoa(number)
	key := library.PartKey{MediaRef: kind + ":" + printed}
	if kind == PartChapter {
		key.AltScheme, key.AltRef = AltSchemeChapter, printed
	}
	return key
}

// statedKeys are the numbers a person typed, of the kind the file's name reads.
func statedKeys(read []library.PartKey, numbers []int, manga bool) []library.PartKey {
	kind := PartIssue
	if manga {
		kind = PartChapter
	}
	if len(read) > 0 {
		kind, _, _ = strings.Cut(read[0].MediaRef, ":")
	}
	keys := make([]library.PartKey, len(numbers))
	for index, number := range numbers {
		keys[index] = partKey(kind, number)
	}
	return keys
}

// NumberingRule is what placing a file on a number teaches about its series' other files, ok only where the name says another.
func NumberingRule(relPath string, manga bool, placed int) (rule learned.Rule, ok bool) {
	keys := nameKeys(relPath, manga)
	if len(keys) == 0 {
		return rule, false
	}
	kind, read, whole := wholeNumber(keys[0])
	key := numberingKey(relPath, kind)
	return learned.Rule{Key: key, Shown: relPath, PartGroup: ungrouped, Part: placed}, whole && key != "" && read != placed
}

// shifted moves a file's numbers as far as a person moved those of the rule's file, nil when they cannot be.
func shifted(relPath string, rule learned.Rule, manga bool) []library.PartKey {
	from, keys := nameKeys(rule.Shown, manga), nameKeys(relPath, manga)
	if len(from) == 0 {
		return nil
	}
	kind, shown, ok := wholeNumber(from[0])
	if !ok {
		return nil
	}
	var moved []library.PartKey
	for _, key := range keys {
		of, number, whole := wholeNumber(key)
		if !whole || of != kind || number+rule.Part-shown <= 0 {
			return nil
		}
		moved = append(moved, partKey(kind, number+rule.Part-shown))
	}
	return moved
}

// taughtKeys are read, or what a person's correction says the file's name means for this series.
func taughtKeys(ctx context.Context, recall batch.Recall, categoryID, workID int64, relPath string, manga bool, read []library.PartKey) []library.PartKey {
	named := nameKeys(relPath, manga)
	if len(named) == 0 {
		return read
	}
	kind, _, _ := wholeNumber(named[0])
	rule := recall.Numbered(ctx, categoryID, numberingKey(relPath, kind), workID)
	if rule == nil {
		return read
	}
	moved := shifted(relPath, *rule, manga)
	if moved == nil {
		return read
	}
	recall.Count(ctx, rule.ID)
	return moved
}
