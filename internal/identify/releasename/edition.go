package releasename

import "regexp"

// Word is one edition or cut: how names write it, what people call it, and whether it changes the picture.
type Word struct {
	Match *regexp.Regexp
	Name  string
	Cut   bool
}

// Words are matched whole, longest first.
var Words = []Word{
	{regexp.MustCompile(`(?i)\bdirector'?s?[ ._-]?cut\b`), "Director's Cut", true},
	{regexp.MustCompile(`(?i)\bfinal[ ._-]?cut\b`), "Final Cut", true},
	{regexp.MustCompile(`(?i)\bextended(?:[ ._-]?(?:cut|edition|version))?\b`), "Extended", true},
	{regexp.MustCompile(`(?i)\btheatrical(?:[ ._-]?(?:cut|edition|version))?\b`), "Theatrical", true},
	{regexp.MustCompile(`(?i)\bunrated(?:[ ._-]?(?:cut|edition|version))?\b`), "Unrated", true},
	{regexp.MustCompile(`(?i)\buncut\b`), "Uncut", true},
	{regexp.MustCompile(`(?i)\bultimate(?:[ ._-]?(?:cut|edition))?\b`), "Ultimate", true},
	{regexp.MustCompile(`(?i)\bspecial[ ._-]?edition\b`), "Special Edition", false},
	{regexp.MustCompile(`(?i)\bcollector'?s?[ ._-]?edition\b`), "Collector's Edition", false},
	{regexp.MustCompile(`(?i)\banniversary[ ._-]?edition\b`), "Anniversary Edition", false},
	{regexp.MustCompile(`(?i)\bremastered\b`), "Remastered", false},
	{regexp.MustCompile(`(?i)\bcriterion(?:[ ._-]?collection)?\b`), "Criterion", false},
	{regexp.MustCompile(`(?i)\bimax\b`), "IMAX", true},
	{regexp.MustCompile(`(?i)\bopen[ ._-]?matte\b`), "Open Matte", true},
	{regexp.MustCompile(`(?i)\b3d\b`), "3D", true},
	{regexp.MustCompile(`(?i)\bdeluxe(?:[ ._-]?edition)?\b`), "Deluxe", false},
}

// afterRe is where a name's technical half or its year begins: an edition word before it may be the title's.
var afterRe = regexp.MustCompile(`(?i)(?:^|[\s._\[(-])(?:(?:19|20)\d\d|\d{3,4}[pi]|s\d{1,3}e\d{1,4}|web|webrip|bluray|blu-ray|flac|mp3)(?:$|[\s._\])-])`)

// editionAndCut reads the words that stand after the title; a name that shows no end of its title claims none.
func editionAndCut(name string) (edition, cut string) {
	at := afterRe.FindStringIndex(name)
	if at == nil {
		return "", ""
	}
	for _, word := range Words {
		for _, found := range word.Match.FindAllStringIndex(name, -1) {
			switch {
			case found[0] <= at[0]:
			case word.Cut && cut == "":
				cut = word.Name
			case !word.Cut && edition == "":
				edition = word.Name
			}
		}
	}
	return edition, cut
}
