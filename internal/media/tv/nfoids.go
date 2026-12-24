package tv

import (
	"path"

	"github.com/makearr/Solarr/internal/identify/nfo"
	"github.com/makearr/Solarr/internal/platform/fsx"
)

// ShowNFOIDs reads the series ids a folder's tvshow.nfo names; a missing or unreadable file names none.
func ShowNFOIDs(fsys fsx.FS, folder string) FolderGuess {
	ids := nfo.Read(fsys, path.Join(folder, "tvshow.nfo"), MediaType)
	return FolderGuess{TVDBID: ids.TVDB, TMDBID: ids.TMDB, IMDbID: ids.IMDb}
}
