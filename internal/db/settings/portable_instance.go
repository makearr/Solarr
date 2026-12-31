package settings

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/makearr/Solarr/internal/platform/config"
)

// typedSettingKeys are exported under `settings:` by name.
var typedSettingKeys = []string{
	KeyAuthRequired, KeyImportTransferLadder, KeyImportAutoCommitConfidence, KeyImportAddUnknown, KeyImportRenameOnImport,
	KeyNetworkPort, KeyNetworkProxyEnabled, KeyNetworkProxyURL, KeyNetworkProxyBypass, KeyNetworkAllowCIDRsEnabled, KeyNetworkAllowCIDRs,
	KeyCacheMaxBytes, KeyCacheMaxAgeDays, KeyCacheImagesShare, KeyCacheMetadataShare,
	KeyPriorityUserRequestWeight, KeyPriorityNewReleaseWeight, KeyPriorityGapWeight, KeyPriorityUpgradeWeight, KeyPriorityNewReleaseDays,
	KeyMetadataSourceOrder, KeyBrainzMashUserAgent, KeyMetadataCoverSources, KeyMetadataTVSources, KeyMetadataMovieSources,
	KeyMetadataWikidata, KeyMetadataAcoustID, KeyMetadataTheAudioDB, KeyMetadataPeopleBackfillPerRun,
	KeyRSSFreshHours, KeyRequestShareUser, KeyRequestShareFresh, KeyRequestShareBackground, KeySearchesPerHour,
	KeyAvailabilityGraceHigh, KeyAvailabilityGraceMedium, KeyAvailabilityGraceLow,
	KeyRecycleBinMaxBytes, KeyRecycleBinMaxPercentOfRoot, KeyRecycleBinMinFreeBytes, KeyRecycleBinMinFreePercent, KeyRecycleBinMaxAgeDays,
	KeyBackupRetention, KeyBackupKeepCount, KeyBackupKeepDays, KeyUsersNewLibraryPermission,
}

// unregisteredExported are stored settings the registry does not list, exported all the same.
var unregisteredExported = map[string]SettingKind{
	KeyImportDuplicateCheck: KindBool, KeyImportDuplicateBlocklist: KindBool,
	KeyMediaServerPushDebounce: KindInt, KeyMediaServerPlayedPercent: KindInt, KeyOrphanCleanup: KindString,
}

// notExported are stored values that are this install's own, never configuration to carry.
var notExported = map[string]string{
	KeyNetworkProxyCredentials: "secret", KeyInstanceID: "identity", KeyOrphanIgnored: "paths on this machine",
	KeySearchingDecided: "a one-time marker", KeyScanFingerprints: "state of this machine's folders",
}

// sectionPrefixes are keys the document's own discover, transcode and type_defaults sections carry.
var sectionPrefixes = []string{"discover.", "transcode.", KeyLibraryTypeDefaults}

// secretSetting says a key holds a credential, which no export carries.
func secretSetting(key string) bool {
	return key == KeyAcoustIDUserKey || slices.Contains(slices.Collect(maps.Values(providerKeySettings)), key)
}

// genericSettingKind answers whether a key travels in `instance_settings:`, and how its value reads.
func genericSettingKind(registry *Registry, key string) (SettingKind, bool) {
	if secretSetting(key) || notExported[key] != "" || slices.Contains(typedSettingKeys, key) ||
		slices.ContainsFunc(sectionPrefixes, func(prefix string) bool { return strings.HasPrefix(key, prefix) }) {
		return "", false
	}
	if kind, listed := unregisteredExported[key]; listed {
		return kind, true
	}
	def, found := registry.Lookup(key)
	if !found || def.Kind == KindEntity {
		return "", false
	}
	return def.Kind, true
}

// exportedInstanceSettings is every stored setting without a named place in the document.
func (s *Snapshot) exportedInstanceSettings() map[string]string {
	registry := NewDefaultRegistry()
	out := map[string]string{}
	for key, value := range s.policy {
		if _, portable := genericSettingKind(registry, key); portable {
			out[key] = value
		}
	}
	return out
}

// PortableSetting says `instance_settings:` of an import takes the key; another is ignored, with a warning.
func PortableSetting(key string) bool {
	_, portable := genericSettingKind(NewDefaultRegistry(), key)
	return portable
}

// portableInstanceSettings is what an import writes of the block.
func portableInstanceSettings(values map[string]string) map[string]string {
	out := maps.Clone(values)
	registry := NewDefaultRegistry()
	maps.DeleteFunc(out, func(key, _ string) bool {
		_, portable := genericSettingKind(registry, key)
		return !portable
	})
	return out
}

// validateInstanceSettings judges each value by its kind; the groups with rules of their own are judged by them.
func validateInstanceSettings(values map[string]string) config.Problems {
	var problems config.Problems
	registry := NewDefaultRegistry()
	merged := map[string]string{}
	for _, key := range slices.Sorted(maps.Keys(values)) {
		kind, portable := genericSettingKind(registry, key)
		if !portable {
			continue
		}
		value := values[key]
		merged[key] = value
		var err error
		expectation := ""
		switch kind {
		case KindBool:
			_, err = strconv.ParseBool(value)
			expectation = "true or false"
		case KindInt:
			_, err = strconv.ParseInt(value, 10, 64)
			expectation = "a whole number"
		case KindFloat:
			_, err = strconv.ParseFloat(value, 64)
			expectation = "a number"
		default:
		}
		if err != nil {
			problems = append(problems, config.Problem{Path: "instance_settings." + key, Value: value, Expectation: expectation})
		}
	}
	if len(problems) > 0 {
		return problems
	}
	probe := &Snapshot{policy: merged}
	problems = append(problems, validateStreamingSettings(probe.StreamingSettings())...)
	return append(problems, validateImageSettings(probe.ImageSettings())...)
}
