package tv

import (
	"context"
	"errors"
	"math"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/identify/parsetv"
	"github.com/makearr/Solarr/internal/metadata/skyhook"
)

// qualifierMark is the country or year TheTVDB sets apart a series with from others of its title.
var qualifierMark = regexp.MustCompile(`\s*\((?:[A-Z]{2,3}|\d{4})\)\s*$`)

// markedOnly says a candidate is named like the folder only once a country or year mark the folder lacks is dropped.
func markedOnly(candidate Candidate, guess FolderGuess) bool {
	if guess.Year != 0 {
		return false
	}
	want := parsetv.CleanTitle(guess.Title)
	titles := append([]string{candidate.Title}, candidate.AltTitles...)
	return slices.ContainsFunc(titles, func(title string) bool {
		return qualifierMark.MatchString(title) && parsetv.CleanTitle(qualifierMark.ReplaceAllString(title, "")) == want
	}) && !slices.ContainsFunc(titles, func(title string) bool { return parsetv.CleanTitle(title) == want })
}

// plainlyNamed says a title of the candidate is the folder's own, articles and marks included.
func plainlyNamed(candidate Candidate, guess FolderGuess) bool {
	return slices.ContainsFunc(append([]string{candidate.Title}, candidate.AltTitles...), func(title string) bool {
		return plainTitleKey(title) == plainTitleKey(guess.Title)
	})
}

// numberedFile is what one file's name says of its episodes.
type numberedFile struct {
	season   int
	episodes []int
	// title is the words after the numbering, up to the first that says how the file was made.
	title string
}

var (
	numberingMark = regexp.MustCompile(`(?i)s\d{1,3}(?:[ ._-]?e\d{1,3})+`)
	releaseWord   = regexp.MustCompile(`(?i)^(?:\d{3,4}[pi]|web|web-?dl|webrip|blu-?ray|bdrip|brrip|hdtv|sdtv|dvd(?:rip)?|remux|repack|proper|real|internal|multi|dual|subbed|dubbed|german|french|spanish|italian|nordic|swedish|danish|dutch|amzn|nf|dsnp|hulu|atvp|pcok|pmtp|hmax|max|hoopla|itunes|aac\d*|ac3|eac3|ddp?\d*|dts|flac|x26\d|h26\d|h|x|hevc|avc|av1|xvid|hdr\d*|uhd|sdr|dv|10bit|part)$`)
)

func numberedFiles(relPaths []string, now time.Time) []numberedFile {
	var files []numberedFile
	for _, relPath := range relPaths {
		info, ok := parsetv.ParsePath(relPath, now)
		if !ok || info.Special || info.SeasonNumber == 0 || len(info.EpisodeNumbers) == 0 {
			continue
		}
		file := numberedFile{season: info.SeasonNumber, episodes: info.EpisodeNumbers}
		stem := strings.TrimSuffix(path.Base(relPath), path.Ext(relPath))
		if at := numberingMark.FindStringIndex(stem); at != nil {
			var words []string
			for _, word := range strings.FieldsFunc(stem[at[1]:], func(r rune) bool { return strings.ContainsRune(" ._-[](){}", r) }) {
				if releaseWord.MatchString(word) {
					break
				}
				words = append(words, word)
			}
			file.title = episodeKey(strings.Join(words, " "))
		}
		files = append(files, file)
	}
	return files
}

// episodeVerdict is how a series' episode list stands to the folder's files.
type episodeVerdict struct {
	// has says every numbered episode is listed.
	has bool
	// named says a file's episode title is the listed one; misnamed, that files carry titles and none is.
	named, misnamed bool
	// timed says a length was measured and listed; long, that the two are too far apart to be the same show.
	timed, long bool
}

// runtimeSpread allows for breaks cut out and for episodes that run long.
const runtimeSpread = 0.35

func judgeEpisodes(show skyhook.Series, files []numberedFile, runtime time.Duration) episodeVerdict {
	type numbering struct{ season, episode int }
	listed := make(map[numbering]skyhook.Episode, len(show.Episodes))
	for _, episode := range show.Episodes {
		listed[numbering{episode.SeasonNumber, episode.EpisodeNumber}] = episode
	}
	verdict := episodeVerdict{has: len(files) > 0}
	titled := false
	for index, file := range files {
		minutes := 0
		for _, number := range file.episodes {
			episode, ok := listed[numbering{file.season, number}]
			if !ok {
				verdict.has = false
				continue
			}
			if episode.Runtime > 0 {
				minutes += episode.Runtime
			} else {
				minutes += show.Runtime
			}
			if file.title == "" {
				continue
			}
			titled = true
			if key := episodeKey(episode.Title); key != "" && strings.HasPrefix(file.title, key) {
				verdict.named = true
			}
		}
		if index == 0 && runtime > 0 && minutes > 0 {
			verdict.timed = true
			verdict.long = math.Abs(runtime.Minutes()-float64(minutes)) > float64(minutes)*runtimeSpread
		}
	}
	verdict.misnamed = titled && !verdict.named
	return verdict
}

func (c Resolver) judge(ctx context.Context, candidate Candidate, guess FolderGuess, files []numberedFile) (episodeVerdict, error) {
	if c.Service.Skyhook == nil || candidate.TVDBID == 0 {
		return episodeVerdict{}, errUnlisted
	}
	show, err := c.Service.Skyhook.Series(ctx, candidate.TVDBID)
	if err != nil {
		if !errors.Is(err, skyhook.ErrNotFound) {
			c.undecided(ctx, candidate, err)
		}
		return episodeVerdict{}, err
	}
	return judgeEpisodes(show, files, guess.Runtime), nil
}

var errUnlisted = errors.New("tv: no episode list")

// vouched says something beside the title speaks for the series: its episode's title, its length, or a season of files.
func (c Resolver) vouched(ctx context.Context, candidate Candidate, guess FolderGuess, relPaths []string) bool {
	files := numberedFiles(relPaths, c.Clock.Now())
	verdict, err := c.judge(ctx, candidate, guess, files)
	if err != nil || !verdict.has || verdict.long || verdict.misnamed {
		return false
	}
	return verdict.named || verdict.timed || len(files) >= episodesToTrustTheNumbers
}

// byElimination keeps the namesake left when the others lack an episode the files number or run another length.
func (c Resolver) byElimination(ctx context.Context, candidates []Candidate, guess FolderGuess, relPaths []string) (Candidate, bool) {
	files := numberedFiles(relPaths, c.Clock.Now())
	if len(files) == 0 {
		return Candidate{}, false
	}
	var left, named []Candidate
	misnamed := false
	for _, candidate := range candidates {
		verdict, err := c.judge(ctx, candidate, guess, files)
		if errors.Is(err, skyhook.ErrNotFound) {
			continue
		}
		if err != nil {
			// A namesake that cannot be judged cannot be ruled out either.
			return Candidate{}, false
		}
		if !verdict.has || verdict.long {
			continue
		}
		left, misnamed = append(left, candidate), verdict.misnamed
		if verdict.named {
			named = append(named, candidate)
		}
	}
	if len(named) == 1 {
		return named[0], true
	}
	if len(left) != 1 || misnamed {
		return Candidate{}, false
	}
	return left[0], true
}
