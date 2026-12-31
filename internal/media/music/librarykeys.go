package music

import "github.com/makearr/Solarr/internal/db/settings"

// LibrarySettings implements media.LibrarySettings: the audio checks and gates, for music libraries.
func (Module) LibrarySettings() []settings.LibrarySettingDef {
	defs := []settings.LibrarySettingDef{
		settings.AudioChecksKey.Def(), settings.AudioGateTruncatedKey.Def(), settings.AudioGateSilenceKey.Def(), settings.AudioGateCorruptKey.Def(),
		settings.FuzzySearchKey.Def(),
	}
	for index := range defs {
		defs[index].MediaTypes = []string{string(MediaType)}
	}
	return defs
}
