package tv

import (
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
)

// The TV module's per-library settings, registered through media.LibrarySettings and read with settings.GetCategory.
var (
	MonitorNewSeasonsKey = settings.NewLibraryKey(settings.LibrarySettingDef{
		Key: settings.MonitorNewSeasonsKeyID, Tier: settings.TierNormal, Section: "files", Card: "media_server", Rank: 2, Declared: string(media.FileMonitorNewGroups), MediaTypes: []string{MediaType},
	}, true)
	EpisodeTitleRequiredKey = settings.NewLibraryKey(settings.LibrarySettingDef{
		Key: settings.EpisodeTitleRequiredKeyID, Tier: settings.TierNormal, Section: "files", Card: "importing", Rank: 1, Declared: string(media.FileEpisodeTitleRequired), MediaTypes: []string{MediaType},
		Choices: []string{string(settings.TitleRequiredAlways), string(settings.TitleRequiredBulkSeason), string(settings.TitleRequiredNever)},
	}, string(settings.TitleRequiredAlways))
)

// LibrarySettings implements media.LibrarySettings: the keys of a TV library that core knows nothing of.
func (Module) LibrarySettings() []settings.LibrarySettingDef {
	fuzzy := settings.FuzzySearchKey.Def()
	fuzzy.MediaTypes = []string{MediaType}
	return []settings.LibrarySettingDef{MonitorNewSeasonsKey.Def(), EpisodeTitleRequiredKey.Def(), fuzzy}
}
