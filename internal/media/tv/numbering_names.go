package tv

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/moving/renamejob"
)

// NamingAfter implements media.Renumbering: the series' own naming, over its episodes as basis would number them.
func (s Service) NamingAfter(ctx context.Context, workID int64, basis string) (media.Renaming, error) {
	_, moves, err := s.planNumbering(ctx, workID, basis)
	if err != nil {
		return nil, err
	}
	refs := map[string]string{}
	for _, move := range moves {
		refs[move.OldRef] = move.NewRef
	}
	return renumberedNaming{naming: RenameConfig{Series: renumberedSeries{RenameSeries: s.Reader, refs: refs}, Clock: s.Clock}, refs: refs}, nil
}

// renumberedNaming names files under the places their episodes are about to have.
type renumberedNaming struct {
	naming RenameConfig
	refs   map[string]string
}

// NameFiles implements renamejob.Namer.
func (n renumberedNaming) NameFiles(ctx context.Context, category settings.Category, workID int64, files []renamejob.File) ([]renamejob.Named, error) {
	moved := slices.Clone(files)
	for index := range moved {
		moved[index].MediaRefs = slices.Clone(moved[index].MediaRefs)
		for at, ref := range moved[index].MediaRefs {
			if to, found := n.refs[ref]; found {
				moved[index].MediaRefs[at] = to
			}
		}
	}
	return n.naming.NameFiles(ctx, category, workID, moved)
}

type renumberedSeries struct {
	RenameSeries
	refs map[string]string
}

// GetOf answers the series with its episodes moved; one set aside is left out, so its file keeps its name.
func (s renumberedSeries) GetOf(ctx context.Context, mediaType string, categoryID, workID int64, now time.Time) (library.SeriesDetailRow, error) {
	detail, err := s.RenameSeries.GetOf(ctx, mediaType, categoryID, workID, now)
	if err != nil {
		return detail, err
	}
	episodes := make([]library.SeriesEpisode, 0, len(detail.Episodes))
	for _, episode := range detail.Episodes {
		if to, moved := s.refs[MediaRef(episode.Season, episode.Number)]; moved {
			if strings.HasPrefix(to, library.UnplacedRef) {
				continue
			}
			episode.MediaRef = to
			episode.Season, episode.Number = splitRef(to)
		}
		episodes = append(episodes, episode)
	}
	detail.Episodes = episodes
	return detail, nil
}
