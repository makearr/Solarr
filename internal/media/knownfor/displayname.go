package knownfor

import (
	"context"
	"unicode"

	"github.com/makearr/Solarr/internal/db/library"
)

// LabelSource answers a Wikidata item's name in the metadata language.
type LabelSource interface {
	Labels(ctx context.Context, qids []string) (map[string]string, error)
}

// DisplayNames makes a person's name follow the metadata language: an author a provider spelled in their native script
// is shown by the Wikidata label in the language the person reads, whatever the media type credited them.
type DisplayNames struct {
	People library.People
	Source LabelSource
}

// Read implements the person details step: nothing for a person without a Wikidata item or a name already in the label's script.
func (d DisplayNames) Read(ctx context.Context, personID int64) error {
	if d.Source == nil {
		return nil
	}
	qid, found, err := d.People.ExternalIDFor(ctx, personID, library.ProviderWikidata)
	if err != nil || !found || qid == "" {
		return err
	}
	name, err := d.People.Name(ctx, personID)
	if err != nil {
		return err
	}
	labels, err := d.Source.Labels(ctx, []string{qid})
	if err != nil {
		return err
	}
	label := labels[qid]
	if label == "" || !scriptsDiffer(name, label) {
		return nil
	}
	return d.People.LocalizeName(ctx, personID, label)
}

// scriptsDiffer says two names are written in different scripts, so one is a transliteration or translation of the other;
// two spellings in one script (a stage name, a middle initial) are left alone.
func scriptsDiffer(a, b string) bool {
	scriptA, scriptB := scriptOf(a), scriptOf(b)
	return scriptA != nil && scriptB != nil && scriptA != scriptB
}

var scripts = []*unicode.RangeTable{
	unicode.Latin, unicode.Cyrillic, unicode.Greek, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul,
	unicode.Arabic, unicode.Hebrew, unicode.Devanagari, unicode.Thai,
}

// scriptOf is the script of the name's first letter, nil for a name without one.
func scriptOf(name string) *unicode.RangeTable {
	for _, r := range name {
		if !unicode.IsLetter(r) {
			continue
		}
		for _, table := range scripts {
			if unicode.Is(table, r) {
				return table
			}
		}
		return nil
	}
	return nil
}
