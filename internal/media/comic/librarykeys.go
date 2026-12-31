package comic

import "github.com/makearr/Solarr/internal/db/settings"

// LibrarySettings implements media.LibrarySettings.
func (Module) LibrarySettings() []settings.LibrarySettingDef {
	fuzzy := settings.FuzzySearchKey.Def()
	fuzzy.MediaTypes = []string{string(MediaType)}
	return []settings.LibrarySettingDef{fuzzy}
}
