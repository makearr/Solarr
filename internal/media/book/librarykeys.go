package book

import "github.com/makearr/Solarr/internal/db/settings"

// LibrarySettings implements media.LibrarySettings.
func (m Module) LibrarySettings() []settings.LibrarySettingDef {
	fuzzy := settings.FuzzySearchKey.Def()
	fuzzy.MediaTypes = []string{m.Format.MediaType}
	return []settings.LibrarySettingDef{fuzzy}
}
