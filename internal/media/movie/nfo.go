package movie

import (
	"path"
	"strings"

	"github.com/makearr/Solarr/internal/identify/nfo"
	"github.com/makearr/Solarr/internal/platform/filekind"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// NFOIDs reads the movie ids a file's nfo names: "<file name>.nfo" beside it, else "movie.nfo", else the one nfo of a
// folder holding one film, as a release folder does. A missing or unreadable file names none.
func NFOIDs(fsys fsx.FS, filePath string) IDs {
	stem := strings.TrimSuffix(filePath, path.Ext(filePath))
	for _, candidate := range []string{stem + ".nfo", path.Join(path.Dir(filePath), "movie.nfo"), loneNFO(fsys, path.Dir(filePath))} {
		if ids := nfo.Read(fsys, candidate, MediaType); ids.TMDB != 0 || ids.IMDb != "" {
			return IDs{TMDB: ids.TMDB, IMDb: ids.IMDb}
		}
	}
	return IDs{}
}

// loneNFO is the only nfo of a folder with a single film in it, "" otherwise: a release folder names its nfo its own way.
func loneNFO(fsys fsx.FS, folder string) string {
	entries, err := fsys.ReadDir(folder)
	if err != nil {
		return ""
	}
	found, films := "", 0
	for _, entry := range entries {
		switch name := entry.Name; {
		case entry.IsDir:
		case strings.EqualFold(path.Ext(name), ".nfo"):
			if found != "" {
				return ""
			}
			found = path.Join(folder, name)
		case filekind.Of(name) == filekind.Video && !filekind.IsSample(name):
			films++
		}
	}
	if films != 1 {
		return ""
	}
	return found
}
