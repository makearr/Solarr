package apiserver

import "strings"

// settingPagePrefixes gives the web page each global setting is edited on, the first matching prefix winning.
var settingPagePrefixes = []struct{ prefix, page string }{
	{"acquire.", "/connections/downloaders"},
	{"auth.", "/settings/users"},
	{"availability.", "/settings/metadata"},
	{"backup.", "/status/backups"},
	{"cache.", "/settings/cache"},
	{"discover.", "/settings/discover"},
	{"disk.", "/settings/disk"},
	{"entity.arr_instance", "/connections/arr"},
	{"entity.category", "/settings/libraries"},
	{"entity.download_folder", "/storage"},
	{"entity.downloader", "/connections/downloaders"},
	{"entity.exclusion_pattern", "/settings/blocklists"},
	{"entity.import_list", "/settings/import-lists"},
	{"entity.indexer", "/connections/indexers"},
	{"entity.language_profile", "/settings/quality"},
	{"entity.quality_profile", "/settings/quality"},
	{"entity.root_folder", "/storage"},
	{"federation.accept_changes", "/settings/general"},
	{"federation.", "/connections/instances"},
	{"follow.", "/settings/general"},
	{"general.", "/settings/general"},
	{"history.", "/settings/general"},
	{"images.", "/settings/database"},
	{"import.", "/files"},
	{"instance.", "/settings/general"},
	{"library.type_defaults", "/settings/metadata"},
	{"metadata.", "/settings/metadata"},
	{"network.request_share.", "/settings/libraries?page=priority"},
	{"network.", "/settings/network"},
	{"nodes.", "/nodes"},
	{"priority.", "/settings/libraries?page=priority"},
	{"recycle_bin.", "/files/recycle-bin"},
	{"scan.interval_hours", "/settings/disk"},
	{"scan.video_parallel_files", "/review/duplicates"},
	{"scan.", "/settings/general"},
	{"scheduler.", "/status/schedule"},
	{"search.", "/settings/searching"},
	{"streaming.", "/settings/player"},
	{"transcode.", "/settings/transcoding"},
	{"ui.", "/settings/general"},
	{"users.", "/settings/users"},
}

// settingPage is the page of a global setting's key, "" for one no page draws.
func settingPage(key string) string {
	for _, entry := range settingPagePrefixes {
		if strings.HasPrefix(key, entry.prefix) {
			return entry.page
		}
	}
	return ""
}

// librarySettingPage is the page of a per-library setting: a path under the library, or from the root for one edited for
// all libraries in one place.
func librarySettingPage(key, section string) string {
	switch {
	case key == "monitoring.release_types":
		return "config/metadata"
	case section == "files":
		return "config/file-management"
	case section == "tagging":
		return "config/naming"
	case section == "quality", section == "identification", section == "upgrades", section == "profiles":
		return "config/quality"
	case section == "monitoring", section == "access", section == "storage":
		return "/settings/libraries"
	case section == "search":
		return "/settings/searching"
	default:
		return ""
	}
}
