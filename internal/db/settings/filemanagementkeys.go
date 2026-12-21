package settings

import (
	"context"

	"github.com/makearr/Solarr/internal/db/store/gen/settingsdb"
)

// File management of a library's files (Sonarr's File Management and Permissions), one key each. The export carries
// them in the library's file_management entry, so they are not repeated under settings:.
var (
	PropersRepacksKey = NewLibraryKey(LibrarySettingDef{
		Key: "files.propers_repacks", Tier: TierAdvanced, Section: "files", Name: "Propers and Repacks", OwnYAML: true,
		Help:    "Whether to automatically upgrade to a proper or repack of the same quality.",
		Choices: []string{string(PropersPreferAndUpgrade), string(PropersDoNotUpgrade), string(PropersDoNotPrefer)}, Card: "file_management", Rank: 3, ChoiceLabels: map[string]string{string(PropersPreferAndUpgrade): "Prefer and Upgrade", string(PropersDoNotUpgrade): "Do not Upgrade Automatically", string(PropersDoNotPrefer): "Do not Prefer"},
	}, string(PropersPreferAndUpgrade))
	RescanAfterRefreshKey = NewLibraryKey(LibrarySettingDef{
		Key: "files.rescan_after_refresh", Tier: TierAdvanced, Section: "files", Name: "Rescan folder after refresh", OwnYAML: true,
		Help:    "When a refresh of a work also rescans its folder.",
		Choices: []string{string(RescanAlways), string(RescanAfterManual), string(RescanNever)}, Card: "file_management", Rank: 4, Declared: "rescan_after_refresh", ChoiceLabels: map[string]string{string(RescanAlways): "Always", string(RescanAfterManual): "Only After Manual Refresh", string(RescanNever): "Never"},
	}, string(RescanAlways))
	ChangeFileDateKey = NewLibraryKey(LibrarySettingDef{
		Key: "files.change_file_date", Tier: TierAdvanced, Section: "files", Name: "Change file date", OwnYAML: true,
		Help:    "Sets a file's modified date to its release date.",
		Choices: []string{string(FileDateNone), string(FileDateReleaseDate)}, Card: "file_management", Rank: 5, Declared: "change_file_date",
	}, string(FileDateNone))
	DeleteEmptyFoldersKey = NewLibraryKey(LibrarySettingDef{
		Key: "files.delete_empty_folders", Tier: TierNormal, Section: "files", Name: "Delete empty folders", OwnYAML: true,
		Help: "Removes a folder a delete or move leaves empty.", Card: "folders", Rank: 2, Declared: "delete_empty_folders",
	}, false)
	CreateEmptyArtistFoldersKey = NewLibraryKey(LibrarySettingDef{
		Key: "files.create_empty_artist_folders", Tier: TierNormal, Section: "files", Name: "Create empty artist folders", OwnYAML: true,
		Help: "Makes a monitored artist's folder before any file is there.", Card: "folders", Rank: 1, Declared: "create_empty_artist_folders",
	}, false)
	UnmonitorDeletedKey = NewLibraryKey(LibrarySettingDef{
		Key: "files.unmonitor_deleted", Tier: TierNormal, Section: "files", Name: "Ignore deleted tracks", OwnYAML: true,
		Help: "A work that loses a file is unmonitored.", Card: "file_management", Rank: 1, Declared: "unmonitor_deleted",
	}, false)
	SetPermissionsKey = NewLibraryKey(LibrarySettingDef{
		Key: "files.set_permissions", Tier: TierAdvanced, Section: "files", Name: "Set Permissions", OwnYAML: true,
		Help: "Set permissions on files and folders when they are imported or renamed.", Card: "permissions", Rank: 1,
	}, false)
	ChmodFolderKey = NewLibraryKey(LibrarySettingDef{
		Key: "files.chmod_folder", Tier: TierAdvanced, Section: "files", Name: "chmod Folder", OwnYAML: true,
		Help: "Octal. Files get the same without the execute bits.", Pattern: `^0?7[0-7]{2}$`, Card: "permissions", Rank: 2, ShowWhen: "files.set_permissions",
	}, "755")
	ChownGroupKey = NewLibraryKey(LibrarySettingDef{
		Key: "files.chown_group", Tier: TierAdvanced, Section: "files", Name: "chown Group", OwnYAML: true,
		Help: "Group name or gid. Use the gid for network filesystems.", Pattern: `^$|^([0-9]+|[a-z_][a-z0-9_.-]{0,31})$`, Card: "permissions", Rank: 3, ShowWhen: "files.set_permissions",
	}, "")
	ImportExtraFilesKey = NewLibraryKey(LibrarySettingDef{
		Key: "files.import_extra_files", Tier: TierNormal, Section: "files", Name: "Import extra files", OwnYAML: true, Nullable: true,
		Help: "Brings along the extra files of a release; not set follows the media type.", Card: "importing", Rank: 2, Declared: "import_extra_files",
	}, (*bool)(nil))
	ExtraFileExtensionsKey = NewLibraryKey(LibrarySettingDef{
		Key: "files.extra_file_extensions", Tier: TierNormal, Section: "files", Name: "Extra file extensions", OwnYAML: true, Nullable: true,
		Help: "Which extra files to bring along; not set follows the media type.", Card: "importing", Rank: 3, Declared: "extra_file_extensions", ShowWhen: "files.import_extra_files", Tidy: tidyExtraFileExtensions,
	}, []string(nil))
	MediaServerFilesKey = NewLibraryKey(LibrarySettingDef{
		Key: "files.media_server_files", Tier: TierNormal, Section: "files", Name: "Write media server files", OwnYAML: true,
		Help: "Writes what Jellyfin and Kodi read beside the files, never over one.", Card: "media_server", Rank: 1, Declared: "media_server_files",
	}, false)
	SharedFileFallbackKey = NewLibraryKey(LibrarySettingDef{
		Key: "files.shared_file_fallback", Tier: TierNormal, Section: "files", Name: "Shared file fallback", OwnYAML: true,
		Help:    "How a file shared by two series reaches the second when no link can cross the filesystems.",
		Choices: []string{string(SharedFileCopy), string(SharedFileSymlink)}, Card: "media_server", Rank: 3, Declared: "shared_file_fallback",
	}, string(SharedFileCopy))
)

// Tag writing and artist merging of a library, one key each; the export carries them in the file_management entry.
var (
	WriteIDsToTagsKey = NewLibraryKey(LibrarySettingDef{
		Key: "tagging.write_ids_to_tags", Tier: TierAdvanced, Section: "tagging", Name: "Write provider ids to tags", OwnYAML: true,
		Help: "Fills the provider ids a file lacks.",
	}, true)
	ReplaceIDsInTagsKey = NewLibraryKey(LibrarySettingDef{
		Key: "tagging.replace_ids_in_tags", Tier: TierAdvanced, Section: "tagging", Name: "Replace ids in tags", OwnYAML: true,
		Help: "Overwrites ids a file carries that differ from the current ones.",
	}, false)
	WriteMetadataToTagsKey = NewLibraryKey(LibrarySettingDef{
		Key: "tagging.write_metadata_to_tags", Tier: TierAdvanced, Section: "tagging", Name: "Write metadata to tags", OwnYAML: true,
		Help: "Writes the album, artist, title, numbering, date and genre the providers know.",
	}, false)
	EmbedCoverInTagsKey = NewLibraryKey(LibrarySettingDef{
		Key: "tagging.embed_cover_in_tags", Tier: TierAdvanced, Section: "tagging", Name: "Embed cover in tags", OwnYAML: true,
		Help: "Embeds the fetched cover into a file that carries no picture.",
	}, false)
	MergeArtistAliasesKey = NewLibraryKey(LibrarySettingDef{
		Key: "tagging.merge_artist_aliases", Tier: TierNormal, Section: "files", Name: "Merge artist aliases", OwnYAML: true,
		Help: "An artist stored under several names is merged into one after each disk scan.", Card: "file_management", Rank: 2, Declared: "merge_artist_aliases",
	}, false)
	NavidromeProfileKey = NewLibraryKey(LibrarySettingDef{
		Key: "tagging.navidrome_profile", Tier: TierAdvanced, Section: "tagging", Name: "Navidrome profile", OwnYAML: true,
		Help: "Adds what Navidrome reads: the track artist's tags and a cover in each album folder.",
	}, false)
	TagCopyLinkedFilesKey = NewLibraryKey(LibrarySettingDef{
		Key: "tagging.tag_copy_linked_files", Tier: TierAdvanced, Section: "tagging", Name: "Tag a copy of linked files", OwnYAML: true,
		Help: "Writes a separate copy of a file a download still links to; off, such a file waits.",
	}, false)
)

// fileManagementFromLibrarySettings overlays a library's saved file keys on the rest of its file management.
func fileManagementFromLibrarySettings(base FileManagement, snapshot *Snapshot, id int64) FileManagement {
	base.PropersRepacks = PropersRepacks(GetLibrary(snapshot, id, PropersRepacksKey))
	base.RescanAfterRefresh = RescanAfterRefresh(GetLibrary(snapshot, id, RescanAfterRefreshKey))
	base.ChangeFileDate = ChangeFileDate(GetLibrary(snapshot, id, ChangeFileDateKey))
	base.DeleteEmptyFolders = GetLibrary(snapshot, id, DeleteEmptyFoldersKey)
	base.CreateEmptyArtistFolders = GetLibrary(snapshot, id, CreateEmptyArtistFoldersKey)
	base.UnmonitorDeleted = GetLibrary(snapshot, id, UnmonitorDeletedKey)
	base.SetPermissions = GetLibrary(snapshot, id, SetPermissionsKey)
	base.ChmodFolder = GetLibrary(snapshot, id, ChmodFolderKey)
	base.ChownGroup = GetLibrary(snapshot, id, ChownGroupKey)
	base.ExtraFiles.Import = GetLibrary(snapshot, id, ImportExtraFilesKey)
	base.ExtraFiles.Extensions = GetLibrary(snapshot, id, ExtraFileExtensionsKey)
	base.MediaServerFiles = GetLibrary(snapshot, id, MediaServerFilesKey)
	base.SharedFileFallback = SharedFileFallback(GetLibrary(snapshot, id, SharedFileFallbackKey))
	base.Tagging.WriteIDs = GetLibrary(snapshot, id, WriteIDsToTagsKey)
	base.Tagging.ReplaceIDs = GetLibrary(snapshot, id, ReplaceIDsInTagsKey)
	base.Tagging.WriteMetadata = GetLibrary(snapshot, id, WriteMetadataToTagsKey)
	base.Tagging.EmbedCover = GetLibrary(snapshot, id, EmbedCoverInTagsKey)
	base.MergeArtistAliases = GetLibrary(snapshot, id, MergeArtistAliasesKey)
	base.Tagging.Navidrome = GetLibrary(snapshot, id, NavidromeProfileKey)
	base.Tagging.CopyLinkedFiles = GetLibrary(snapshot, id, TagCopyLinkedFilesKey)
	return base
}

// storeFileKeys writes a library's file keys; a value at its default deletes its row.
func storeFileKeys(ctx context.Context, queries *settingsdb.Queries, categoryID int64, f FileManagement) error {
	fallback := f.SharedFileFallback
	if fallback == "" {
		fallback = SharedFileCopy
	}
	for key, value := range map[string]any{
		PropersRepacksKey.def.Key: string(f.PropersRepacks), RescanAfterRefreshKey.def.Key: string(f.RescanAfterRefresh),
		ChangeFileDateKey.def.Key: string(f.ChangeFileDate), DeleteEmptyFoldersKey.def.Key: f.DeleteEmptyFolders,
		CreateEmptyArtistFoldersKey.def.Key: f.CreateEmptyArtistFolders, UnmonitorDeletedKey.def.Key: f.UnmonitorDeleted,
		SetPermissionsKey.def.Key: f.SetPermissions, ChmodFolderKey.def.Key: f.ChmodFolder, ChownGroupKey.def.Key: f.ChownGroup,
		ImportExtraFilesKey.def.Key: f.ExtraFiles.Import, ExtraFileExtensionsKey.def.Key: f.ExtraFiles.Extensions,
		WriteIDsToTagsKey.def.Key: f.Tagging.WriteIDs, ReplaceIDsInTagsKey.def.Key: f.Tagging.ReplaceIDs,
		WriteMetadataToTagsKey.def.Key: f.Tagging.WriteMetadata, EmbedCoverInTagsKey.def.Key: f.Tagging.EmbedCover,
		MergeArtistAliasesKey.def.Key: f.MergeArtistAliases, NavidromeProfileKey.def.Key: f.Tagging.Navidrome,
		TagCopyLinkedFilesKey.def.Key: f.Tagging.CopyLinkedFiles,
		MediaServerFilesKey.def.Key:   f.MediaServerFiles, SharedFileFallbackKey.def.Key: string(fallback),
	} {
		if err := putLibrarySetting(ctx, queries, categoryID, key, value); err != nil {
			return err
		}
	}
	return nil
}
