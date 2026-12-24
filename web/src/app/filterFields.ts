import type { FilterField } from "@/list/customFilter";
import { t } from "@/lib/i18n";

export const STATUS_CHOICES: readonly (readonly [string, string])[] = [["MISSING", "Missing"], ["PARTIAL", "Partial"], ["COMPLETE", "Complete"], ["UPGRADABLE", "Upgradable"]];

/** What a custom filter may name at each level; the server owns the meaning of every field. */
export const LEVEL_FILTER_FIELDS: Record<string, readonly FilterField[]> = {
  artists: [
    { key: "name", label: t("filterFields.name"), kind: "text" },
    { key: "country", label: t("filterFields.country"), kind: "text" },
    { key: "monitored", label: t("filterFields.monitored"), kind: "bool" },
    { key: "albums_wanted", label: t("filterFields.monitoredAlbums"), kind: "number" },
    { key: "albums_complete", label: t("filterFields.completeAlbums"), kind: "number" },
  ],
  albums: [
    { key: "title", label: t("filterFields.title"), kind: "text" },
    { key: "artist", label: t("filterFields.artist"), kind: "text" },
    { key: "year", label: t("filterFields.year"), kind: "number" },
    { key: "genre", label: t("filterFields.genre"), kind: "text" },
    { key: "tag", label: t("filterFields.tag"), kind: "text" },
    { key: "status", label: t("filterFields.status"), kind: "enum", choices: STATUS_CHOICES },
    { key: "monitored", label: t("filterFields.monitored"), kind: "bool" },
    { key: "on_disk", label: t("filterFields.hasFiles"), kind: "bool" },
    { key: "verified", label: t("filterFields.identified"), kind: "bool" },
    { key: "catalogue_only", label: t("filterFields.notInMusicbrainz"), kind: "bool" },
    { key: "size_mb", label: t("filterFields.sizeOnDiskMb"), kind: "number" },
  ],
  tracks: [
    { key: "title", label: t("filterFields.title"), kind: "text" },
    { key: "album", label: t("filterFields.album"), kind: "text" },
    { key: "artist", label: t("filterFields.artist"), kind: "text" },
    { key: "year", label: t("filterFields.year"), kind: "number" },
    { key: "monitored", label: t("filterFields.monitored"), kind: "bool" },
    { key: "has_file", label: t("filterFields.hasAFile"), kind: "bool" },
  ],
};
