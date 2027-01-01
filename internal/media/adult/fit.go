package adult

import (
	"context"
	"path"
	"regexp"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/identify/parseadult"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

var (
	_ batch.Fitter      = Importer{}
	_ batch.Screener    = Importer{}
	_ batch.VideoHolder = Importer{}
)

// adultMarker is the token a scene release names itself with.
var adultMarker = regexp.MustCompile(`(?i)(?:^|[-._ \[(])XXX(?:$|[-._ \])])`)

// HoldsVideo implements batch.VideoHolder: scenes and films are video.
func (Importer) HoldsVideo(int64) bool { return true }

// Fit implements batch.Fitter: a video whose name says XXX is a scene, one named by its day as a scene is likely one,
// and no other video is taken for one.
func (Importer) Fit(unit inspect.Unit) float64 {
	feature, ok := inspect.LargestVideo(unit)
	if !ok {
		return 0
	}
	if adultMarker.MatchString(feature.RelPath) {
		return batch.FitDecisive
	}
	base := path.Base(feature.RelPath)
	if info, parsed := parseadult.ParseName(base[:len(base)-len(path.Ext(base))]); parsed && info.Date != "" {
		return batch.FitCertain
	}
	return 0
}

// adultFolder is a folder or file word that only adult releases carry.
var adultFolder = regexp.MustCompile(`(?i)(?:^|[/\-._ \[(])(?:porn|xxx|nsfw)(?:$|[/\-._ \])])`)

// Screen implements batch.Screener: a video is a scene when its name or folders say so, or a stash-box server knows its
// fingerprint; another type must not take it then.
func (i Importer) Screen(ctx context.Context, categoryID int64, sourcePath string, unit inspect.Unit) string {
	feature, ok := inspect.LargestVideo(unit)
	if !ok {
		return ""
	}
	if why := i.screenName(ctx, unit.Directory, feature.RelPath, false); why != "" {
		return why
	}
	if adultFolder.MatchString(sourcePath) {
		return "the folder it was imported from names it adult"
	}
	return i.screenFingerprints(ctx, categoryID, map[int]string{0: path.Join(sourcePath, feature.RelPath)}, []int64{feature.SizeBytes})[0]
}

// ScreenPath is the claim a library file's path makes by its name alone, with no file read and no server asked.
// identified says a provider id already names the file's work in its own library.
func (i Importer) ScreenPath(ctx context.Context, relPath string, identified bool) string {
	return i.screenName(ctx, path.Dir(relPath), relPath, identified)
}

// screenName is the claim a file's name and folders make alone, with no file read.
func (i Importer) screenName(ctx context.Context, directory, relPath string, identified bool) string {
	if adultMarker.MatchString(relPath) || adultMarker.MatchString(directory) {
		return "its name is marked XXX"
	}
	if adultFolder.MatchString(directory + "/" + relPath) {
		return "its folder names it adult"
	}
	return i.held.claim(ctx, directory, path.Base(relPath), identified)
}

// screenFingerprints asks the servers about the files at absolute paths (by index, sizes parallel) in one batch.
func (i Importer) screenFingerprints(ctx context.Context, categoryID int64, paths map[int]string, sizes []int64) map[int]string {
	hashes := map[string][]int{}
	var asked []string
	for index, absolute := range paths {
		hash, err := library.OSHash(i.files, absolute, sizes[index])
		if err != nil || hash == "" {
			continue
		}
		if hashes[hash] == nil {
			asked = append(asked, hash)
		}
		hashes[hash] = append(hashes[hash], index)
	}
	reasons := map[int]string{}
	if len(asked) == 0 {
		return reasons
	}
	for hash, scenes := range i.fingerprints.ByFingerprints(ctx, categoryID, asked) {
		if len(scenes) == 0 {
			continue
		}
		for _, index := range hashes[hash] {
			reasons[index] = "a stash-box server knows its fingerprint"
		}
	}
	return reasons
}

var _ scan.FileScreener = Importer{}

// ScreenFiles implements scan.FileScreener for a scan of another type's root: names first, then the servers once for
// the batch's videos that no name claimed.
func (i Importer) ScreenFiles(ctx context.Context, categoryID int64, root settings.RootFolder, batch []scan.Observed, identified map[string]bool) []string {
	reasons := make([]string, len(batch))
	paths := map[int]string{}
	sizes := make([]int64, len(batch))
	for index, observed := range batch {
		rel := observed.File.RelPath
		if filekind.Of(rel) != filekind.Video {
			continue
		}
		if reasons[index] = i.screenName(ctx, path.Dir(rel), rel, identified[rel]); reasons[index] == "" {
			paths[index], sizes[index] = path.Join(root.Path, rel), observed.File.SizeBytes
		}
	}
	for index, why := range i.screenFingerprints(ctx, categoryID, paths, sizes) {
		reasons[index] = why
	}
	return reasons
}
