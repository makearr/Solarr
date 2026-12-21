package tv

import (
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
)

// The TV module's per-library settings, registered through media.LibrarySettings and read with settings.GetCategory.
var (
	MonitorNewSeasonsKey = settings.NewLibraryKey(settings.LibrarySettingDef{
		Key: settings.MonitorNewSeasonsKeyID, Tier: settings.TierNormal, Section: "files", Card: "media_server", Rank: 2, Declared: string(media.FileMonitorNewGroups),
		Name: "Monitor new seasons", MediaTypes: []string{MediaType},
		Help: "Off, a season that appears on refresh is left unmonitored (Sonarr's Monitor New Seasons: None).",
	}, true)
	EpisodeTitleRequiredKey = settings.NewLibraryKey(settings.LibrarySettingDef{
		Key: settings.EpisodeTitleRequiredKeyID, Tier: settings.TierNormal, Section: "files", Card: "importing", Rank: 1, Declared: string(media.FileEpisodeTitleRequired),
		Name: "Episode title required", MediaTypes: []string{MediaType},
		Help:    "Holds an episode whose title is still TBA from import, at most 48 hours after it aired.",
		Choices: []string{string(settings.TitleRequiredAlways), string(settings.TitleRequiredBulkSeason), string(settings.TitleRequiredNever)},
	}, string(settings.TitleRequiredAlways))
)

// LibrarySettings implements media.LibrarySettings: the keys of a TV library that core knows nothing of.
func (Module) LibrarySettings() []settings.LibrarySettingDef {
	return []settings.LibrarySettingDef{MonitorNewSeasonsKey.Def(), EpisodeTitleRequiredKey.Def()}
}
