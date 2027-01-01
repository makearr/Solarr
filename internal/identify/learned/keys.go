package learned

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/makearr/Solarr/internal/identify/titlekey"
)

var (
	// genericWords say where a file lies or which piece it is, not which work.
	genericWords = wordSet("season series specials disc disk cd dvd part track downloads download complete movies films tv " +
		"music books comics audiobooks videos video extras featurettes sample vol volume chapter episode new sorted unsorted incoming media")
	plainNumber   = regexp.MustCompile(`^(\d+|[a-z]{1,2}\d+|s\d+e\d+)$`)
	mediaSuffix   = regexp.MustCompile(`^\.[a-z0-9]{2,5}$`)
	sourceWord    = regexp.MustCompile(`^(\d{3,4}[pi]|bluray|bdrip|brrip|webrip|webdl|hdtv|dvdrip|remux|x26[45]|h26[45]|hevc|flac|mp3)$`)
	weakSource    = wordSet("web dvd uhd bd hdr")
	yearWord      = regexp.MustCompile(`^(19|20)\d\d$`)
	episodeWord   = regexp.MustCompile(`^(s\d{1,3}e\d{1,4}(e\d{1,4})*|s\d{1,2}|\d{1,2}x\d{2,3}|v\d{1,3}|0\d+|\d{3})$`)
	twoDigits     = regexp.MustCompile(`^\d\d$`)
	containerFold = regexp.MustCompile(`^(season|disc|disk|cd|staffel|saison)[ ._-]*\d+$|^(specials|extras)$`)
)

func wordSet(words string) map[string]bool {
	set := map[string]bool{}
	for _, word := range strings.Fields(words) {
		set[word] = true
	}
	return set
}

// NameKey is the folded words of a file or folder name, empty for one that names no work.
func NameKey(name string) string {
	if ext := path.Ext(name); mediaSuffix.MatchString(strings.ToLower(ext)) && !yearWord.MatchString(ext[1:]) {
		name = strings.TrimSuffix(name, ext)
	}
	words := strings.Fields(titlekey.Fold(strings.NewReplacer("_", " ").Replace(name), titlekey.Words))
	// A number for a title is told by the year beside it.
	numbered := len(words) == 2 && len(words[0]) >= 3 && yearWord.MatchString(words[1])
	if len(words) == 0 || !numbered && !slices.ContainsFunc(words, func(word string) bool {
		return !genericWords[word] && !plainNumber.MatchString(word)
	}) {
		return ""
	}
	// A leading track number says nothing of which record the file is from.
	if len(words) > 1 && (twoDigits.MatchString(words[0]) || len(words[0]) == 1 && words[0] >= "0" && words[0] <= "9") {
		return ""
	}
	return strings.Join(words, " ")
}

// Stems are a name key without what tells one release of a work from another. source cuts at the quality words and suits
// every work; parts cuts at the first episode, issue or volume number and only suits a work made of numbered parts.
func Stems(key string) (source, parts string) {
	words := strings.Fields(key)
	dated := -1
	for i := 0; i+2 < len(words); i++ {
		if yearWord.MatchString(words[i]) && twoDigits.MatchString(words[i+1]) && twoDigits.MatchString(words[i+2]) {
			dated = i
			break
		}
	}
	anchored := false
	for i, word := range words {
		if i == 0 {
			continue
		}
		if dated >= 0 && i >= dated {
			break
		}
		marker := episodeWord.MatchString(word)
		if marker && parts == "" {
			parts = stem(words[:i], key)
		}
		if source == "" && (sourceWord.MatchString(word) || anchored && weakSource[word]) {
			source = stem(words[:i], key)
		}
		anchored = anchored || marker || yearWord.MatchString(word)
	}
	// A date names one release, so nothing shorter than the whole name may stand for it.
	if dated >= 0 {
		return "", ""
	}
	return source, parts
}

func stem(words []string, key string) string {
	cut := strings.Join(words, " ")
	if cut == key || NameKey(cut) == "" {
		return ""
	}
	return cut
}

// Dated says a key states a year after its first word, which tells a title's releases from its namesakes'.
func Dated(key string) bool {
	words := strings.Fields(key)
	return len(words) > 1 && slices.ContainsFunc(words[1:], yearWord.MatchString)
}

// Convention is how a name key tells one release from another: by date, by number, or by title alone.
func Convention(key string) string {
	words := strings.Fields(key)
	for i := 0; i+2 < len(words); i++ {
		if yearWord.MatchString(words[i]) && twoDigits.MatchString(words[i+1]) && twoDigits.MatchString(words[i+2]) {
			return "dated"
		}
	}
	if slices.ContainsFunc(words, episodeWord.MatchString) {
		return "numbered"
	}
	return "titled"
}

// MakerOf is the artist or author a "Maker - Title" name gives, empty unless what follows the dash is the work's title.
func MakerOf(name, title string) string {
	want := strings.Join(strings.Fields(titlekey.Fold(title, titlekey.Words)), " ")
	if want == "" {
		return ""
	}
	name = strings.ReplaceAll(name, "_", " ")
	for index, r := range name {
		if r != '-' {
			continue
		}
		rest := strings.Join(strings.Fields(titlekey.Fold(name[index+1:], titlekey.Words)), " ") + " "
		if maker := strings.Trim(name[:index], " -."); strings.HasPrefix(rest, want+" ") && NameKey(maker) != "" {
			return maker
		}
	}
	return ""
}

// UnitNames are the names a unit of files goes by: the file's own when it is alone, and the folder above it that is no
// season or disc folder. dirs are the folders that are not the files' own, such as the download's.
func UnitNames(relPaths []string, dirs ...string) []string {
	var names []string
	add := func(name string) {
		if name != "" && name != "." && name != "/" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if len(relPaths) == 1 {
		add(path.Base(relPaths[0]))
	}
	if len(relPaths) > 0 {
		folder := commonFolder(relPaths)
		for folder != "." && containerFold.MatchString(strings.ToLower(path.Base(folder))) {
			folder = path.Dir(folder)
		}
		if folder != "." {
			add(path.Base(folder))
			add(qualified(folder))
		}
	}
	for _, dir := range dirs {
		add(dir)
	}
	return names
}

// qualified is a folder's name behind the one above it, where that names something: an album folder alone says too
// little to speak for every artist's.
func qualified(folder string) string {
	name, parent := path.Base(folder), path.Dir(folder)
	if parent == "." || NameKey(path.Base(parent)) == "" {
		return name
	}
	return path.Base(parent) + " " + name
}

func commonFolder(relPaths []string) string {
	common := path.Dir(relPaths[0])
	for _, relPath := range relPaths[1:] {
		for common != "." && !strings.HasPrefix(relPath, common+"/") {
			common = path.Dir(common)
		}
	}
	return common
}

// ReleaseRoot says a source folder is itself the release its files lie in: its name reads as a release, and every file
// name that says something begins as it does. A place to keep downloads or films in does neither.
func ReleaseRoot(source string, relPaths []string) bool {
	words := strings.Fields(NameKey(source))
	titled := slices.ContainsFunc(words, func(word string) bool { return !genericWords[word] && !plainNumber.MatchString(word) })
	if !titled || !Dated(strings.Join(words, " ")) && !slices.ContainsFunc(words, func(word string) bool {
		return episodeWord.MatchString(word) || sourceWord.MatchString(word)
	}) {
		return false
	}
	return !slices.ContainsFunc(relPaths, func(relPath string) bool {
		file := strings.Fields(NameKey(path.Base(relPath)))
		return len(file) > 0 && file[0] != words[0]
	})
}

// CorrectedNames are the names a person's correction of these files speaks for: the folder of several files together,
// each lone file's own name, and the folder of a file whose name says nothing. A folder shared answers true for holds
// other things too and speaks for none of them; nil shares none.
func CorrectedNames(relPaths []string, shared func(folder string) bool) []string {
	folders := map[string]int{}
	for _, relPath := range relPaths {
		folders[path.Dir(relPath)]++
	}
	var names []string
	for _, relPath := range relPaths {
		folder := path.Dir(relPath)
		for folder != "." && containerFold.MatchString(strings.ToLower(path.Base(folder))) {
			folder = path.Dir(folder)
		}
		name := path.Base(relPath)
		if folder != "." && NameKey(path.Base(folder)) != "" && (folders[path.Dir(relPath)] > 1 || NameKey(name) == "") &&
			(shared == nil || !shared(folder)) {
			name = qualified(folder)
		}
		if NameKey(name) != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}
