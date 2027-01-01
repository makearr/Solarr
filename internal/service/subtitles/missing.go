// Package subtitles is what Solarr does for subtitles (F28): which files of a library lack a wanted subtitle, where
// to find one, how well it fits, and writing it beside the file.
package subtitles

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/subtitlefile"
)

// Profiles reads the libraries' subtitle profiles.
type Profiles interface {
	SubtitleProfiles(ctx context.Context) ([]settings.SubtitleProfile, error)
}

// Files pages through a library's probed videos with their subtitle tracks.
type Files interface {
	VideoFiles(ctx context.Context, rootFolderIDs []int64, afterID int64, pageSize int) ([]library.VideoFile, error)
}

// Roots answers the root folders of a library.
type Roots func(categoryID int64) []int64

// WantedFile is a video that lacks subtitles its library's profile wants.
type WantedFile struct {
	File    library.VideoFile
	Missing []subtitlefile.Want
	// Weak are the sidecars Solarr downloaded that a better score could replace.
	Weak []library.SubtitleTrack
	// Policy is what the video's quality profile keeps.
	Policy subtitlefile.Policy
}

// Policies answers what the quality profile of a work in a library keeps of subtitles.
type Policies func(ctx context.Context, workID, categoryID int64) (subtitlefile.Policy, error)

// Lister finds what a library's files lack.
type Lister struct {
	Profiles Profiles
	Files    Files
	Roots    Roots
	// Policies is nil where no profile is read: every video then follows the default.
	Policies Policies
}

// PolicyOf is what the work's quality profile keeps.
func (l Lister) PolicyOf(ctx context.Context, workID, categoryID int64) (subtitlefile.Policy, error) {
	if l.Policies == nil {
		return subtitlefile.Policy{}, nil
	}
	return l.Policies(ctx, workID, categoryID)
}

// pageSize is how many files one read looks at; a long library is walked in pages.
const pageSize = 200

// listReads bounds the pages one listing request walks.
const listReads = 25

// TracksOf are a file's subtitle tracks as the pure matcher reads them.
func TracksOf(file library.VideoFile) []subtitlefile.Track {
	tracks := make([]subtitlefile.Track, len(file.Tracks))
	for index, track := range file.Tracks {
		tracks[index] = subtitlefile.Track{Language: track.Language, Forced: track.Forced, HearingImpaired: track.HearingImpaired, Format: track.Format}
	}
	return tracks
}

// Profile answers one library's profile; ok is false for a library with none saved or one switched off.
func (l Lister) Profile(ctx context.Context, categoryID int64) (settings.SubtitleProfile, bool, error) {
	profiles, err := l.Profiles.SubtitleProfiles(ctx)
	if err != nil {
		return settings.SubtitleProfile{}, false, err
	}
	for _, profile := range profiles {
		if profile.CategoryID == categoryID {
			return profile, profile.Enabled && len(profile.Languages) > 0, nil
		}
	}
	return settings.SubtitleProfile{}, false, nil
}

// WantKey names a wanted subtitle as the missing counters do: "en", or "en.forced".
func WantKey(want subtitlefile.Want) string {
	if want.Forced {
		return want.Language + ".forced"
	}
	return want.Language
}

// MissingIn is Missing narrowed to the files lacking one wanted subtitle (by WantKey, "" for any). It reads a bounded
// number of files, so a page may hold fewer than limit, even none, while next is not 0.
func (l Lister) MissingIn(ctx context.Context, categoryID, afterID int64, key string, limit int) (found []WantedFile, next int64, err error) {
	return l.walk(ctx, categoryID, afterID, limit, listReads, func(rules subtitlefile.Rules, file library.VideoFile) (WantedFile, bool) {
		missing := subtitlefile.Missing(rules, TracksOf(file))
		wanted := len(missing) > 0 && (key == "" || slices.ContainsFunc(missing, func(want subtitlefile.Want) bool { return WantKey(want) == key }))
		return WantedFile{File: file, Missing: missing}, wanted
	})
}

// Missing walks a library's videos after the cursor until limit files lack something or the library ends; next is the
// cursor to continue from, 0 when the library has ended. A library whose profile is off has nothing missing.
func (l Lister) Missing(ctx context.Context, categoryID, afterID int64, limit int) (found []WantedFile, next int64, err error) {
	return l.walk(ctx, categoryID, afterID, limit, math.MaxInt, func(rules subtitlefile.Rules, file library.VideoFile) (WantedFile, bool) {
		missing := subtitlefile.Missing(rules, TracksOf(file))
		return WantedFile{File: file, Missing: missing}, len(missing) > 0
	})
}

// Upgradable walks the same way for files whose wanted language is met by a subtitle Solarr downloaded that a better
// score could still beat; a person's own sidecars and embedded streams are never listed, forced ones only where searched.
func (l Lister) Upgradable(ctx context.Context, categoryID, afterID int64, limit int) (found []WantedFile, next int64, err error) {
	return l.walk(ctx, categoryID, afterID, limit, math.MaxInt, func(rules subtitlefile.Rules, file library.VideoFile) (WantedFile, bool) {
		var weak []library.SubtitleTrack
		for _, track := range file.Tracks {
			if (!track.Forced || rules.Policy.SearchForced) && track.Sidecar && track.Provider != "" && track.Score < maxScore && slices.Contains(rules.Languages, track.Language) {
				weak = append(weak, track)
			}
		}
		return WantedFile{File: file, Weak: weak}, len(weak) > 0
	})
}

// CountMissing walks a whole library and counts the videos lacking each wanted language, keyed "en" or "en.forced"; a
// library whose profile is off counts nothing.
func (l Lister) CountMissing(ctx context.Context, categoryID int64) (map[string]int64, error) {
	counts := map[string]int64{}
	_, _, err := l.walk(ctx, categoryID, 0, math.MaxInt, math.MaxInt, func(rules subtitlefile.Rules, file library.VideoFile) (WantedFile, bool) {
		for _, want := range subtitlefile.Missing(rules, TracksOf(file)) {
			counts[WantKey(want)]++
		}
		return WantedFile{}, false
	})
	return counts, err
}

func (l Lister) walk(ctx context.Context, categoryID, afterID int64, limit, reads int, pick func(subtitlefile.Rules, library.VideoFile) (WantedFile, bool)) (found []WantedFile, next int64, err error) {
	profile, on, err := l.Profile(ctx, categoryID)
	if err != nil || !on {
		return nil, 0, err
	}
	roots := l.Roots(categoryID)
	policies := map[int64]subtitlefile.Policy{}
	for read := 0; len(found) < limit && read < reads; read++ {
		page, err := l.Files.VideoFiles(ctx, roots, afterID, pageSize)
		if err != nil {
			return nil, 0, fmt.Errorf("subtitles: read videos: %w", err)
		}
		for _, file := range page {
			afterID = file.MediaObjectID
			policy, known := policies[file.WorkID]
			if !known {
				if policy, err = l.PolicyOf(ctx, file.WorkID, categoryID); err != nil {
					return nil, 0, err
				}
				policies[file.WorkID] = policy
			}
			if wanted, ok := pick(subtitlefile.Rules{Languages: profile.Languages, Policy: policy}, file); ok {
				wanted.Policy = policy
				found = append(found, wanted)
				if len(found) == limit {
					return found, afterID, nil
				}
			}
		}
		if len(page) < pageSize {
			return found, 0, nil
		}
	}
	return found, afterID, nil
}
