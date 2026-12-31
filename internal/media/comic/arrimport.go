package comic

import (
	"context"
	"errors"
	"fmt"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/importing/arrmap"
	"github.com/makearr/Solarr/internal/media"
)

// ManagerImport adds the series of a comic manager (Kapowarr, Mylar3 or Comicarr, whichever App names), four at once, each by its
// ComicVine volume id. A series Solarr already holds is matched and left as it is. Series count in the run's first-kind
// tally; a monitoring-only run sets the flags of what is held.
type ManagerImport struct {
	App      settings.ArrApp
	Adding   media.Adding
	Monitors arrmap.Monitors
}

func (m ManagerImport) list(ctx context.Context, client arrimport.LidarrClient) ([]arrimport.ComicSeries, error) {
	switch m.App {
	case settings.ArrAppKapowarr:
		return client.Kapowarr().Volumes(ctx)
	case settings.ArrAppComicarr:
		return client.Comicarr().Series(ctx)
	}
	return client.Mylar().Comics(ctx)
}

func (m ManagerImport) connect(ctx context.Context, client arrimport.LidarrClient) error {
	var err error
	switch m.App {
	case settings.ArrAppKapowarr:
		_, err = client.Kapowarr().SystemStatus(ctx)
	case settings.ArrAppComicarr:
		_, err = client.Comicarr().SystemStatus(ctx)
	default:
		_, err = client.Mylar().SystemStatus(ctx)
	}
	return err
}

// identity is the id a series is known by: ComicVine's volume, else the MangaDex one.
func identity(series arrimport.ComicSeries) (provider, id string) {
	if series.ComicVine != "" {
		return ProviderComicVine, series.ComicVine
	}
	if series.MangaDex != "" {
		return ProviderMangaDex, series.MangaDex
	}
	return ProviderComicVine, ""
}

// link remembers which series here an app's own is, for sending monitoring back.
func (m ManagerImport) link(ctx context.Context, run arrmap.Run, sourceID string, workID int64) {
	if run.LinkNamed != nil {
		run.LinkNamed(ctx, arrmap.LinkSeries, sourceID, "work", workID)
	}
}

// Import walks the manager's series.
func (m ManagerImport) Import(ctx context.Context, run arrmap.Run) (library.ArrImportCounts, error) {
	// One signed-in Comicarr for the run: Connect signs it in before the workers share it.
	var comicarr *arrimport.ComicarrClient
	if m.App == settings.ArrAppComicarr {
		comicarr = run.Client.Comicarr()
	}
	return arrmap.Walk(ctx, run, arrmap.Source[arrimport.ComicSeries]{
		Connect: func(ctx context.Context) error {
			if m.Adding == nil {
				return errors.New("no comic service")
			}
			if comicarr != nil {
				_, err := comicarr.SystemStatus(ctx)
				return err
			}
			return m.connect(ctx, run.Client)
		},
		List: func(ctx context.Context) ([]arrimport.ComicSeries, error) { return m.list(ctx, run.Client) },
		Describe: func(series arrimport.ComicSeries) arrmap.Item {
			return arrmap.Item{Name: series.Title, RootFolder: series.RootFolder, Monitored: series.Monitored, HasFiles: series.HasFiles}
		},
		Workers: 4,
		Monitor: func(ctx context.Context, categoryID int64, series arrimport.ComicSeries) (library.ArrImportCounts, error) {
			provider, id := identity(series)
			if id == "" {
				return library.ArrImportCounts{}, nil
			}
			workID, held, err := m.Monitors.Work(ctx, categoryID, MediaType, provider, id, series.Monitored)
			if held && err == nil {
				m.link(ctx, run, series.ID, workID)
				err = m.carryIssues(ctx, comicarr, workID, series)
			}
			return arrmap.Found(held, err)
		},
		Sync: func(ctx context.Context, categoryID int64, series arrimport.ComicSeries) (library.ArrImportCounts, error) {
			return arrmap.Tally(m.syncSeries(ctx, run, comicarr, categoryID, series))
		},
	})
}

func (m ManagerImport) syncSeries(ctx context.Context, run arrmap.Run, comicarr *arrimport.ComicarrClient, categoryID int64, series arrimport.ComicSeries) (bool, error) {
	provider, id := identity(series)
	if id == "" {
		return false, errors.New("no ComicVine id")
	}
	result, err := m.Adding.AddWork(ctx, media.AddRequest{
		CategoryID: categoryID, Kind: AddKindSeries, Provider: provider, ExternalID: id, Monitored: series.Monitored,
		Fallback: &media.Fallback{Title: series.Title, Year: series.Year, ExternalIDs: map[string]string{provider: id}},
	})
	if err != nil {
		return false, err
	}
	workID := result.WorkID
	if err := run.Record(ctx, library.NewArrImportItem{
		Kind: library.ArrImportItemSeries, SourceID: series.ID, Title: series.Title, WorkID: &workID, WorkCreated: result.Created,
	}); err != nil {
		return false, err
	}
	m.link(ctx, run, series.ID, workID)
	if result.Created {
		return true, m.carryIssues(ctx, comicarr, workID, series)
	}
	return false, nil
}

// carryIssues gives a series the wanted and skipped issues Comicarr holds; other statuses say what happened, not what is wanted.
func (m ManagerImport) carryIssues(ctx context.Context, comicarr *arrimport.ComicarrClient, workID int64, series arrimport.ComicSeries) error {
	if comicarr == nil {
		return nil
	}
	issues, err := comicarr.Issues(ctx, series.ID)
	if err != nil {
		return fmt.Errorf("issues: %w", err)
	}
	parts, err := m.Monitors.Desired.PartsByRef(ctx, workID)
	if err != nil {
		return err
	}
	kind := PartIssue
	if series.Manga {
		kind = PartChapter
	}
	changed := map[bool][]int64{}
	for _, issue := range issues {
		part, held := parts[kind+":"+issue.Number]
		if !held || (issue.Status != arrimport.ComicIssueWanted && issue.Status != arrimport.ComicIssueSkipped) {
			continue
		}
		// A paused series wants nothing, whatever its issues say.
		if wanted := series.Monitored && issue.Status == arrimport.ComicIssueWanted; wanted != part.Monitored {
			changed[wanted] = append(changed[wanted], part.ID)
		}
	}
	for _, wanted := range []bool{true, false} {
		if err := m.Monitors.Desired.SetPartsMonitored(ctx, workID, changed[wanted], wanted); err != nil {
			return err
		}
	}
	return nil
}

// Preview reads the manager's series; Mylar3 has no root folders, so the folders its series live in stand for them.
func (m ManagerImport) Preview(ctx context.Context, client arrimport.LidarrClient) (arrmap.PreviewSource, error) {
	series, err := m.list(ctx, client)
	if err != nil {
		return arrmap.PreviewSource{}, err
	}
	source := arrmap.PreviewSource{ItemKind: "series", MediaType: MediaType}
	seen := map[string]bool{}
	for _, one := range series {
		provider, id := identity(one)
		source.Items = append(source.Items, arrmap.PreviewItem{RootFolder: one.RootFolder, Monitored: one.Monitored, Provider: provider, ExternalID: id})
		if one.RootFolder != "" && !seen[one.RootFolder] {
			seen[one.RootFolder] = true
			source.Roots = append(source.Roots, one.RootFolder)
		}
	}
	return source, nil
}
