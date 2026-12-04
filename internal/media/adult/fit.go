package adult

import (
	"context"
	"path"
	"regexp"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/identify/parseadult"
	"github.com/makearr/Solarr/internal/importing/batch"
	"github.com/makearr/Solarr/internal/importing/inspect"
)

var (
	_ batch.Fitter   = Importer{}
	_ batch.Screener = Importer{}
)

// adultMarker is the token a scene release names itself with.
var adultMarker = regexp.MustCompile(`(?i)(?:^|[-._ \[(])XXX(?:$|[-._ \])])`)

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
	if adultMarker.MatchString(feature.RelPath) || adultMarker.MatchString(unit.Directory) {
		return "its name is marked XXX"
	}
	if adultFolder.MatchString(unit.Directory + "/" + feature.RelPath) {
		return "its folder names it adult"
	}
	hash, err := library.OSHash(i.files, path.Join(sourcePath, feature.RelPath), feature.SizeBytes)
	if err != nil || hash == "" {
		return ""
	}
	if len(i.fingerprints.ByFingerprints(ctx, categoryID, []string{hash})[hash]) > 0 {
		return "a stash-box server knows its fingerprint"
	}
	return ""
}
