package parsetv

import (
	"regexp"
	"strings"

	"github.com/dlclark/regexp2"
)

// OriginalLanguage is the claim "dubbed into nothing": the show's own audio.
const OriginalLanguage = "orig"

var (
	cleanLanguageTitleRe = compile(`.*?[_. ](S\d{2}(?:E\d{2,4})*[_. ].*)`, regexp2.IgnoreCase)
	languageRe           = compile(`(?:\W|_)(?<english>\b(?:ing|eng)\b)|(?<italian>\b(?:ita|italian)\b)|(?<german>german\b|videomann|ger[. ]dub)|(?<flemish>flemish)|(?<greek>greek)|(?<french>(?:\W|_)(?:FR|VF|VF2|VFF|VFI|VFQ|TRUEFRENCH|FRENCH)(?:\W|_|$))|(?<russian>\b(?:rus|ru)\b)|(?<hungarian>\b(?:HUNDUB|HUN)\b)|(?<hebrew>\bHebDub\b)|(?<polish>\b(?:PL\W?DUB|DUB\W?PL|LEK\W?PL|PL\W?LEK)\b)|(?<chinese>\[(?:CH[ST]|BIG5|GB)\]|简|繁|字幕)|(?<bulgarian>\bbgaudio\b)|(?<spanish>\b(?:español|castellano|esp|spa(?!\(Latino\)))\b)|(?<ukrainian>\b(?:\dx?)?(?:ukr))|(?<thai>\b(?:THAI)\b)|(?<romanian>\b(?:RoDubbed|ROMANIAN)\b)|(?<catalan>[-,. ]cat[. ](?:DD|subs)|\b(?:catalan|catalán)\b)|(?<latvian>\b(?:lat|lav|lv)\b)|(?<turkish>\b(?:tur)\b)|(?<original>\b(?:orig|original)\b)`, regexp2.IgnoreCase)
	caseSensitiveLangRe  = compile(`(?:(?i)(?<!SUB[\W|_|^]))(?:(?<lithuanian>\bLT\b)|(?<czech>\bCZ\b)|(?<polish>\bPL\b)|(?<bulgarian>\bBG\b)|(?<slovak>\bSK\b))(?:(?i)(?![\W|_|^]SUB))`, 0)
	germanDualRe         = compile(`(?<!WEB[-_. ]?)\bDL\b`, regexp2.IgnoreCase)
	germanMultiRe        = compile(`\bML\b`, regexp2.IgnoreCase)
	// subtitleListRe is a run of three or more language codes naming subtitles, not sound ("Eng Fre Ger Ita Subs").
	subtitleListRe = regexp.MustCompile(`(?i)(?:\b(?:eng|fre|fra|ger|deu|ita|spa|dan|nor|swe|fin|dut|nld|por|pol|cze|hun|jpn|kor|chi)\b[ ._,+-]*){3,}subs?\b`)
	// tailWordsRe and tailCodesRe read behind the title only, where these are no title's words.
	tailWordsRe = regexp.MustCompile(`(?i)\b(urdu|romansh|georgian|irish|mongolian|telugu|tamil|persian|bengali|kannada|albanian|afrikaans|marathi|tagalog|gujarati|punjabi|catala)\b`)
	tailCodesRe = regexp.MustCompile(`(?:^|[ ._\[(+-])(FRA|FRE|Ger|GER|JAP|JPN|\(JA\)|KOR|VIE|Tel|POR)(?:$|[ ._\])+-])`)
)

// languageWords are the spelled-out names a release may carry, in the order Sonarr checks them.
var languageWords = []struct{ word, code string }{
	{"spanish", "es"}, {"danish", "da"}, {"dutch", "nl"}, {"japanese", "ja"}, {"icelandic", "is"},
	{"mandarin", "zh"}, {"cantonese", "zh"}, {"chinese", "zh"}, {"korean", "ko"}, {"russian", "ru"},
	{"polish", "pl"}, {"vietnamese", "vi"}, {"swedish", "sv"}, {"norwegian", "no"}, {"finnish", "fi"},
	{"turkish", "tr"}, {"portuguese", "pt"}, {"hungarian", "hu"}, {"hebrew", "he"}, {"arabic", "ar"},
	{"hindi", "hi"}, {"malayalam", "ml"}, {"ukrainian", "uk"}, {"bulgarian", "bg"}, {"slovak", "sk"},
	{"brazilian", "pt-BR"}, {"dublado", "pt-BR"}, {"latino", "es-419"}, {"latvian", "lv"},
}

var tailLanguages = map[string]string{
	"urdu": "ur", "romansh": "rm", "georgian": "ka", "irish": "ga", "mongolian": "mn", "telugu": "te", "tamil": "ta", "persian": "fa",
	"bengali": "bn", "kannada": "kn", "albanian": "sq", "afrikaans": "af", "marathi": "mr", "tagalog": "tl", "gujarati": "gu",
	"punjabi": "pa", "catala": "ca",
	"FRA": "fr", "FRE": "fr", "Ger": "de", "GER": "de", "JAP": "ja", "JPN": "ja", "(JA)": "ja", "KOR": "ko", "VIE": "vi", "Tel": "te", "POR": "pt",
}

var languageGroupCodes = map[string]string{
	"english": "en", "italian": "it", "german": "de", "flemish": "nl-BE", "greek": "el", "french": "fr",
	"russian": "ru", "hungarian": "hu", "hebrew": "he", "polish": "pl", "chinese": "zh", "bulgarian": "bg",
	"spanish": "es", "ukrainian": "uk", "thai": "th", "romanian": "ro", "catalan": "ca", "latvian": "lv",
	"turkish": "tr", "original": OriginalLanguage, "lithuanian": "lt", "czech": "cs", "slovak": "sk",
}

var languageGroupOrder = []string{
	"english", "italian", "german", "flemish", "greek", "french", "russian", "hungarian", "hebrew", "polish",
	"chinese", "bulgarian", "spanish", "ukrainian", "thai", "romanian", "catalan", "latvian", "turkish", "original",
}

// ParseLanguages reads the audio language claims of a release's tokens; empty means the name says nothing.
func ParseLanguages(title string) []string {
	if m := firstMatch(cleanLanguageTitleRe, title); m != nil {
		title, _ = groupValue(m, "1")
	}
	title = subtitleListRe.ReplaceAllString(title, " ")
	lower := strings.ToLower(title)

	var languages []string
	add := func(code string) {
		for _, have := range languages {
			if have == code {
				return
			}
		}
		languages = append(languages, code)
	}
	for _, entry := range languageWords {
		if strings.Contains(lower, entry.word) {
			add(entry.code)
		}
	}
	for _, code := range regexLanguages(title) {
		add(code)
	}
	if anchor := anchorRe.FindStringIndex(title); anchor != nil {
		for _, code := range tailMatches(title[anchor[1]-1:]) {
			add(code)
		}
	}
	if strings.Contains(lower, "english") {
		add("en")
	}

	if len(languages) == 1 && languages[0] == "de" {
		if isMatch(germanDualRe, title) {
			add(OriginalLanguage)
		} else if isMatch(germanMultiRe, title) {
			add(OriginalLanguage)
			add("en")
		}
	}
	return languages
}

func regexLanguages(title string) []string {
	var codes []string
	for _, m := range allMatches(languageRe, title) {
		for _, name := range languageGroupOrder {
			if _, found := groupValue(m, name); found {
				codes = append(codes, languageGroupCodes[name])
			}
		}
	}
	for _, m := range allMatches(caseSensitiveLangRe, title) {
		for _, name := range []string{"lithuanian", "czech", "polish", "bulgarian", "slovak"} {
			if _, found := groupValue(m, name); found {
				codes = append(codes, languageGroupCodes[name])
			}
		}
	}
	return codes
}

// tailMatches reads the words and codes of what follows the year or the resolution.
func tailMatches(tail string) []string {
	var codes []string
	for _, word := range tailWordsRe.FindAllString(tail, -1) {
		codes = append(codes, tailLanguages[strings.ToLower(word)])
	}
	// Two codes in a row share the separator between them, so the search goes on from the code's end.
	for at := 0; at < len(tail); {
		m := tailCodesRe.FindStringSubmatchIndex(tail[at:])
		if m == nil {
			break
		}
		codes = append(codes, tailLanguages[tail[at+m[2]:at+m[3]]])
		at += m[3]
	}
	return codes
}
