package movie

import "github.com/makearr/Solarr/internal/db/settings"

// LibrarySettings implements media.LibrarySettings: the keys of a film library that core knows nothing of.
func (Module) LibrarySettings() []settings.LibrarySettingDef {
	fuzzy := settings.FuzzySearchKey.Def()
	fuzzy.MediaTypes = []string{MediaType}
	return []settings.LibrarySettingDef{fuzzy}
}
