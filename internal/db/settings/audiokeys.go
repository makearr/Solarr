package settings

// The audio checks and the import gates built on them. A media module whose files are measured registers them for
// its own libraries (media.LibrarySettings).
var (
	AudioChecksKey = NewLibraryKey(LibrarySettingDef{
		Key: "audio.checks", Tier: TierNormal, Section: "audio", Rank: 1,
	}, true)
	AudioGateTruncatedKey = NewLibraryKey(LibrarySettingDef{
		Key: "audio.gate_truncated", Tier: TierNormal, Section: "audio", Rank: 2,
	}, true)
	AudioGateSilenceKey = NewLibraryKey(LibrarySettingDef{
		Key: "audio.gate_silence", Tier: TierNormal, Section: "audio", Rank: 3,
	}, true)
	AudioGateCorruptKey = NewLibraryKey(LibrarySettingDef{
		Key: "audio.gate_corrupt", Tier: TierNormal, Section: "audio", Rank: 4,
	}, true)
)
