package tv

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/db/library"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/importing/arrimport"
	"github.com/makearr/Solarr/internal/importing/arrmap"
	"github.com/makearr/Solarr/internal/media/screen"
)

// seriesAdder is the service's add, which a Sonarr import maps each series through.
type seriesAdder interface {
	Add(ctx context.Context, request AddRequest) (AddResult, error)
	SetEpisodeMonitoring(ctx context.Context, categoryID, workID int64, wanted map[Key]bool) error
	SetProfile(ctx context.Context, categoryID, workID int64, profileID *int64) error
	SetSeriesType(ctx context.Context, workID int64, kind SeriesType) error
	EpisodeParts(ctx context.Context, categoryID, workID int64) (map[Key]int64, error)
}

// SonarrImport adds Sonarr's series, four at once, each by its TVDB id. A series Solarr already holds is matched and left
// as it is; one it creates takes Sonarr's monitored flags, series and season. Series count in the run's first-kind tally.
type SonarrImport struct {
	Adder   seriesAdder
	Cache   *settings.Cache
	Desired library.Desired
	// ProfileFor is a library's profile for what its import adds.
	ProfileFor func(category settings.Category) int64
	// Warm reads in bulk what Wikidata says of the series about to be added; nil warms nothing.
	Warm     func(ctx context.Context, ids []string)
	Monitors arrmap.Monitors
	// Tags keeps a work's own labels; nil carries no Sonarr tag over.
	Tags workTags
	// Filters keeps a work's own release filters; nil carries no Sonarr release profile over.
	Filters workFilters
	Logger  *slog.Logger
}

// workTags is the library's own labels of a work, which a Sonarr tag becomes.
type workTags interface {
	UserTags(ctx context.Context, workID int64) ([]library.TagName, error)
	SetUserTags(ctx context.Context, workID int64, genreTree string, names []string) error
}

// workFilters is a work's own release filters, which a Sonarr release profile becomes.
type workFilters interface {
	List(ctx context.Context, workID int64) ([]library.ReleaseFilter, error)
	Replace(ctx context.Context, workID int64, filters []library.ReleaseFilter) error
}

// releaseFiltersOf are the filters the profiles that apply to a series (no tags, or one of the series' tags) amount to:
// required words, ignored words and preferred words with their scores; a term between slashes is a regular expression.
func releaseFiltersOf(profiles []arrimport.SonarrReleaseProfile, series arrimport.SonarrSeries) []library.ReleaseFilter {
	var filters []library.ReleaseFilter
	add := func(kind, term string, points int64) {
		term = strings.TrimSpace(term)
		if term == "" {
			return
		}
		regex := len(term) > 2 && strings.HasPrefix(term, "/") && strings.HasSuffix(term, "/")
		if regex {
			term = term[1 : len(term)-1]
		}
		filters = append(filters, library.ReleaseFilter{Kind: kind, Value: term, IsRegex: regex, Score: points})
	}
	for _, profile := range profiles {
		if !profile.Enabled || (len(profile.Tags) > 0 && !slices.ContainsFunc(profile.Tags, func(tag int64) bool { return slices.Contains(series.Tags, tag) })) {
			continue
		}
		for _, term := range profile.Required {
			add("must_contain", term, 0)
		}
		for _, term := range profile.Ignored {
			add("must_not_contain", term, 0)
		}
		for _, term := range profile.Preferred {
			add("prefer", term.Key, term.Value)
		}
	}
	return filters
}

// customFormatFilters are the preferred words each quality profile's scored custom formats amount to: a format made of one
// release-title expression, not negated, becomes a regular-expression preferred word worth its score in that profile.
// Formats of other specifications (resolution, source, language) are Solarr's own quality dimensions and are left out.
func customFormatFilters(formats []arrimport.SonarrCustomFormat, profiles []arrimport.SonarrQualityProfile) map[int64][]library.ReleaseFilter {
	expressions := map[int64]string{}
	for _, format := range formats {
		if len(format.Specifications) != 1 || format.Specifications[0].Negate || format.Specifications[0].Implementation != "ReleaseTitleSpecification" {
			continue
		}
		for _, field := range format.Specifications[0].Fields {
			if text, ok := field.Value.(string); ok && field.Name == "value" && text != "" {
				expressions[format.ID] = text
			}
		}
	}
	out := map[int64][]library.ReleaseFilter{}
	for _, profile := range profiles {
		for _, item := range profile.FormatItems {
			if expression, found := expressions[item.Format]; found && item.Score != 0 {
				out[profile.ID] = append(out[profile.ID], library.ReleaseFilter{Kind: "prefer", Value: expression, IsRegex: true, Score: item.Score})
			}
		}
	}
	return out
}

// carryOverReleaseProfiles gives a created series the release filters Sonarr's profiles hold for it, beside any it already has.
func (s SonarrImport) carryOverReleaseProfiles(ctx context.Context, workID int64, series arrimport.SonarrSeries, profiles []arrimport.SonarrReleaseProfile, formats map[int64][]library.ReleaseFilter) {
	if s.Filters == nil {
		return
	}
	added := append(releaseFiltersOf(profiles, series), formats[series.QualityProfileID]...)
	if len(added) == 0 {
		return
	}
	held, err := s.Filters.List(ctx, workID)
	if err != nil {
		return
	}
	if err := s.Filters.Replace(ctx, workID, append(held, added...)); err != nil && s.Logger != nil {
		s.Logger.Warn("sonarr import: release profiles not carried over", "series", series.Title, "error", err)
	}
}

// Import walks Sonarr's series.
func (s SonarrImport) Import(ctx context.Context, run arrmap.Run) (library.ArrImportCounts, error) {
	client := run.Client.Sonarr()
	var profileNames, tagLabels map[int64]string
	var releaseProfiles []arrimport.SonarrReleaseProfile
	var formatFilters map[int64][]library.ReleaseFilter
	return arrmap.Walk(ctx, run, arrmap.Source[arrimport.SonarrSeries]{
		Connect: func(ctx context.Context) error {
			if s.Adder == nil {
				return errors.New("no TV service")
			}
			_, err := client.SystemStatus(ctx)
			return err
		},
		List: func(ctx context.Context) ([]arrimport.SonarrSeries, error) {
			profileNames, tagLabels = sonarrProfileNames(ctx, client), s.sonarrTagLabels(ctx, client)
			releaseProfiles, formatFilters = s.sonarrReleaseProfiles(ctx, client), s.sonarrCustomFormats(ctx, client)
			return client.Series(ctx)
		},
		Prepare: func(ctx context.Context, chosen []arrimport.SonarrSeries) {
			if s.Warm == nil {
				return
			}
			ids := make([]string, 0, len(chosen))
			for _, one := range chosen {
				if one.TVDBID != 0 {
					ids = append(ids, strconv.FormatInt(one.TVDBID, 10))
				}
			}
			s.Warm(ctx, ids)
		},
		Describe: func(series arrimport.SonarrSeries) arrmap.Item {
			return arrmap.Item{Name: series.Title, RootFolder: series.RootFolderPath, Monitored: series.Monitored, HasFiles: series.HasFiles()}
		},
		Workers: 4,
		Monitor: func(ctx context.Context, categoryID int64, series arrimport.SonarrSeries) (library.ArrImportCounts, error) {
			return s.monitorSeries(ctx, run, categoryID, series, client)
		},
		Sync: func(ctx context.Context, categoryID int64, series arrimport.SonarrSeries) (library.ArrImportCounts, error) {
			return arrmap.Tally(s.syncSeries(ctx, run, categoryID, series, client, profileNames, tagLabels, releaseProfiles, formatFilters))
		},
	})
}

func sonarrProfileNames(ctx context.Context, client arrimport.SonarrClient) map[int64]string {
	return arrmap.ProfileNames(ctx, client.QualityProfiles, func(profile arrimport.SonarrQualityProfile) (int64, string) {
		return profile.ID, profile.Name
	})
}

// sonarrTagLabels are the instance's tag labels by id; none when there is no place to keep them or Sonarr will not say.
func (s SonarrImport) sonarrTagLabels(ctx context.Context, client arrimport.SonarrClient) map[int64]string {
	if s.Tags == nil {
		return nil
	}
	tags, err := client.Tags(ctx)
	if err != nil {
		if s.Logger != nil {
			s.Logger.Warn("sonarr import: tags not read", "error", err)
		}
		return nil
	}
	labels := make(map[int64]string, len(tags))
	for _, tag := range tags {
		labels[tag.ID] = tag.Label
	}
	return labels
}

// sonarrReleaseProfiles are the instance's release profiles; none when there is no place to keep them or Sonarr will not say.
func (s SonarrImport) sonarrReleaseProfiles(ctx context.Context, client arrimport.SonarrClient) []arrimport.SonarrReleaseProfile {
	if s.Filters == nil {
		return nil
	}
	profiles, err := client.ReleaseProfiles(ctx)
	if err != nil && s.Logger != nil {
		s.Logger.Warn("sonarr import: release profiles not read", "error", err)
	}
	return profiles
}

// sonarrCustomFormats are the preferred words the instance's scored custom formats amount to, by quality profile id; none
// for an instance without custom formats.
func (s SonarrImport) sonarrCustomFormats(ctx context.Context, client arrimport.SonarrClient) map[int64][]library.ReleaseFilter {
	if s.Filters == nil {
		return nil
	}
	formats, err := client.CustomFormats(ctx)
	if err != nil || len(formats) == 0 {
		return nil
	}
	profiles, err := client.QualityProfiles(ctx)
	if err != nil {
		return nil
	}
	return customFormatFilters(formats, profiles)
}

// carryOverTags gives a created series the labels of the Sonarr tags it carries, beside any it already has.
func (s SonarrImport) carryOverTags(ctx context.Context, workID int64, series arrimport.SonarrSeries, labels map[int64]string) {
	if s.Tags == nil || len(series.Tags) == 0 {
		return
	}
	names, err := s.Tags.UserTags(ctx, workID)
	if err != nil {
		return
	}
	var all []string
	for _, name := range names {
		all = append(all, name.Name)
	}
	added := false
	for _, id := range series.Tags {
		if label := labels[id]; label != "" && !slices.Contains(all, label) {
			all, added = append(all, label), true
		}
	}
	if !added {
		return
	}
	if err := s.Tags.SetUserTags(ctx, workID, screen.GenreTree.Key, all); err != nil && s.Logger != nil {
		s.Logger.Warn("sonarr import: tags not carried over", "series", series.Title, "error", err)
	}
}

func (s SonarrImport) syncSeries(
	ctx context.Context, run arrmap.Run, categoryID int64, series arrimport.SonarrSeries, client arrimport.SonarrClient, profileNames, tagLabels map[int64]string,
	releaseProfiles []arrimport.SonarrReleaseProfile, formatFilters map[int64][]library.ReleaseFilter,
) (bool, error) {
	if series.TVDBID == 0 {
		return false, errors.New("no TVDB id")
	}
	category, _ := s.Cache.Snapshot().Category(categoryID)
	monitor := MonitorNone
	if series.Monitored {
		monitor = MonitorAll
	}
	result, err := s.Adder.Add(ctx, AddRequest{
		IDs:        IDs{TVDB: series.TVDBID, TVmaze: series.TVMazeID, TMDB: series.TMDBID, IMDb: series.IMDbID},
		CategoryID: categoryID, ProfileID: s.ProfileFor(category),
		Monitor: monitor, Specials: true,
	})
	if err != nil {
		return false, err
	}
	if result.Created {
		if err := s.carryOverMonitoring(ctx, categoryID, result.WorkID, series, client); err != nil {
			return false, err
		}
		s.carryOverProfile(ctx, categoryID, result.WorkID, series, profileNames, run.Options.ProfileMap)
		s.carryOverTags(ctx, result.WorkID, series, tagLabels)
		s.carryOverReleaseProfiles(ctx, result.WorkID, series, releaseProfiles, formatFilters)
		if kind := SeriesType(series.SeriesType); kind == SeriesAnime || kind == SeriesDaily {
			if err := s.Adder.SetSeriesType(ctx, result.WorkID, kind); err != nil {
				return false, fmt.Errorf("series type: %w", err)
			}
		}
	}
	workID := result.WorkID
	if err := run.Record(ctx, library.NewArrImportItem{
		Kind: library.ArrImportItemSeries, SourceID: strconv.FormatInt(series.ID, 10), Title: series.Title,
		WorkID: &workID, WorkCreated: result.Created,
	}); err != nil {
		return false, err
	}
	run.Link(ctx, arrmap.LinkSeries, series.ID, "work", workID)
	s.linkEpisodes(ctx, run, categoryID, workID, series.ID, client)
	return result.Created, nil
}

// sonarrEpisodes is the one call carryOverMonitoring makes of the Sonarr client.
type sonarrEpisodes interface {
	Episodes(ctx context.Context, seriesID int64) ([]arrimport.SonarrEpisode, error)
}

// linkEpisodes remembers which part of the series each Sonarr episode id is; only the link is kept, nothing is pushed.
func (s SonarrImport) linkEpisodes(ctx context.Context, run arrmap.Run, categoryID, workID, seriesID int64, client sonarrEpisodes) {
	episodes, err := client.Episodes(ctx, seriesID)
	if err != nil || len(episodes) == 0 {
		return
	}
	parts, err := s.Adder.EpisodeParts(ctx, categoryID, workID)
	if err != nil {
		return
	}
	for _, episode := range episodes {
		if part, held := parts[Key{Season: episode.SeasonNumber, Number: episode.EpisodeNumber}]; held && episode.ID != 0 {
			run.Link(ctx, arrmap.LinkEpisode, episode.ID, "episode", part)
		}
	}
}

// carryOverMonitoring gives a series Solarr just created the monitoring Sonarr holds, episode by episode; when the
// episode list cannot be read, the season flags stand in.
func (s SonarrImport) carryOverMonitoring(ctx context.Context, categoryID, workID int64, series arrimport.SonarrSeries, client sonarrEpisodes) error {
	if episodes, err := client.Episodes(ctx, series.ID); err == nil && len(episodes) > 0 {
		wanted := make(map[Key]bool, len(episodes))
		for _, episode := range episodes {
			wanted[Key{Season: episode.SeasonNumber, Number: episode.EpisodeNumber}] = series.Monitored && episode.Monitored
		}
		return s.Adder.SetEpisodeMonitoring(ctx, categoryID, workID, wanted)
	}
	if !series.Monitored {
		return nil
	}
	for _, season := range series.Seasons {
		if season.Monitored {
			continue
		}
		if _, err := s.Desired.SetSeasonMonitored(ctx, workID, SeasonRef(season.SeasonNumber), false); err != nil {
			return fmt.Errorf("season %d: %w", season.SeasonNumber, err)
		}
	}
	return nil
}

// carryOverProfile gives a created series the Solarr profile the import's mapping names for its Sonarr profile, nil
// keeping the library's; unmapped, the TV profile of the same name, when one has it.
func (s SonarrImport) carryOverProfile(
	ctx context.Context, categoryID, workID int64, series arrimport.SonarrSeries, profileNames map[int64]string, profileMap map[int64]*int64,
) {
	id, mapped := profileMap[series.QualityProfileID]
	if !mapped {
		id = arrmap.SameNameProfile(s.Cache.Snapshot().QualityProfiles(), MediaType, profileNames[series.QualityProfileID])
	}
	if id == nil {
		return
	}
	if err := s.Adder.SetProfile(ctx, categoryID, workID, id); err != nil && s.Logger != nil {
		s.Logger.Warn("sonarr import: quality profile not carried over", "series", series.Title, "error", err)
	}
}

// monitorSeries gives the series Solarr holds under its TheTVDB id the monitoring Sonarr holds, episode by episode.
func (s SonarrImport) monitorSeries(ctx context.Context, run arrmap.Run, categoryID int64, series arrimport.SonarrSeries, client sonarrEpisodes) (library.ArrImportCounts, error) {
	if series.TVDBID == 0 {
		return arrmap.Skipped, nil
	}
	workID, held, err := s.Monitors.Series.WorkByProviderID(ctx, MediaType, ProviderTVDB, strconv.FormatInt(series.TVDBID, 10))
	if err != nil || !held {
		return arrmap.Found(false, err)
	}
	items, err := s.Desired.AlbumItemsForWork(ctx, workID)
	if err != nil || len(items) == 0 {
		return arrmap.Found(false, err)
	}
	// A series held in two libraries takes Sonarr's monitoring in the one its root folder belongs to.
	item := items[0]
	for _, candidate := range items {
		if candidate.CategoryID == categoryID {
			item = candidate
			break
		}
	}
	run.Link(ctx, arrmap.LinkSeries, series.ID, "work", workID)
	s.linkEpisodes(ctx, run, item.CategoryID, workID, series.ID, client)
	return arrmap.Found(true, s.carryOverMonitoring(ctx, item.CategoryID, workID, series, client))
}

// Preview reads Sonarr's series.
func (s SonarrImport) Preview(ctx context.Context, client arrimport.LidarrClient) (arrmap.PreviewSource, error) {
	sonarr := client.Sonarr()
	source := arrmap.PreviewSource{ItemKind: "series", MediaType: MediaType}
	series, err := sonarr.Series(ctx)
	if err != nil {
		return arrmap.PreviewSource{}, err
	}
	for _, one := range series {
		source.Items = append(source.Items, arrmap.PreviewItem{RootFolder: one.RootFolderPath, Monitored: one.Monitored,
			ProfileID: one.QualityProfileID, Provider: ProviderTVDB, ExternalID: arrmap.IDText(one.TVDBID)})
	}
	return arrmap.ReadPreview(ctx, source, sonarr, sonarrProfileNames(ctx, sonarr))
}
