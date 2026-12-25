import { isTierVisible, type Tier } from "@/lib/useTier";
import { t } from "@/lib/i18n";

/** One page of a section, shown as a tab above the page. */
export interface SectionTab {
  readonly label: string;
  readonly path: string;
  /** Query the page needs to show this tab's content; a tab is active only when it matches. */
  readonly search?: Readonly<Record<string, string>>;
  readonly tier: Tier;
  /** Only an administrator may open it. */
  readonly administrator?: boolean;
  /** The Settings sub-group the page sits in. */
  readonly group?: SettingsGroup;
}

/** A sidebar entry and the tabs behind it. */
export interface Section {
  /** Stable name, also what the last-opened tab is remembered under. */
  readonly key: string;
  readonly label: string;
  readonly tabs: readonly SectionTab[];
}

export const ACTIVITY: Section = {
  key: "activity",
  label: t("sections.activity"),
  tabs: [
    { label: t("sections.queue"), path: "/activity/queue", tier: "normal" },
    { label: t("sections.history"), path: "/activity/history", tier: "normal" },
    { label: t("sections.requests"), path: "/activity/requests", tier: "normal" },
    { label: t("sections.notifications"), path: "/activity/notifications", tier: "normal" },
    { label: t("sections.jobs"), path: "/activity/jobs", tier: "advanced" },
  ],
};

/** Everything Solarr talks to, one sidebar entry of its own: where downloads come from and where the library is shown. */
export const CONNECTIONS: Section = {
  key: "connections",
  label: t("sections.connections"),
  tabs: [
    { label: t("sections.downloadClients"), path: "/connections/downloaders", tier: "normal", administrator: true },
    { label: t("sections.indexers"), path: "/connections/indexers", tier: "normal", administrator: true },
    { label: t("sections.instances"), path: "/connections/instances", tier: "advanced", administrator: true },
    { label: t("sections.arrApps"), path: "/connections/arr", tier: "normal", administrator: true },
    { label: t("sections.mediaServers"), path: "/connections/media-servers", tier: "normal", administrator: true },
    { label: t("sections.importLists"), path: "/connections/import-lists", tier: "advanced", administrator: true },
    { label: t("sections.webhooks"), path: "/connections/webhooks", tier: "advanced", administrator: true },
    { label: t("sections.rules"), path: "/connections/rules", tier: "advanced", administrator: true },
  ],
};

/** Settings' sub-groups in sidebar order; a tab names its group. */
export const SETTINGS_GROUPS = ["Media", "Storage", "System"] as const;
export type SettingsGroup = (typeof SETTINGS_GROUPS)[number];
/** The heading a group is shown under; the group itself is an id that open sections are remembered by. */
export const GROUP_LABELS: Record<SettingsGroup, string> = { Media: t("sections.mediaGroup"), Storage: t("sections.storageGroup"), System: t("sections.systemGroup") };

export const SETTINGS: Section = {
  key: "settings",
  label: t("sections.settings"),
  tabs: [
    { group: "Media", label: t("sections.libraries"), path: "/settings/libraries", tier: "normal", administrator: true },
    { group: "Media", label: t("sections.quality"), path: "/quality-profiles", tier: "expert", administrator: true },
    { group: "Media", label: t("sections.metadata"), path: "/settings/metadata", tier: "expert", administrator: true },
    { group: "Media", label: t("sections.subtitles"), path: "/settings/subtitles", tier: "normal", administrator: true },
    { group: "Media", label: t("sections.discover"), path: "/settings/discover", tier: "normal", administrator: true },
    { group: "Media", label: t("sections.searching"), path: "/settings/searching", tier: "normal", administrator: true },
    { group: "Media", label: t("sections.player"), path: "/settings/player", tier: "normal", administrator: true },
    { group: "Media", label: t("sections.tags"), path: "/settings/tags", tier: "normal", administrator: true },
    { group: "Media", label: t("sections.blocklists"), path: "/settings/blocklists", tier: "expert", administrator: true },
    { group: "Storage", label: t("sections.folders"), path: "/storage/folders", tier: "advanced", administrator: true },
    { group: "Storage", label: t("sections.files"), path: "/files", tier: "normal", administrator: true },
    { group: "Storage", label: t("sections.transcode"), path: "/transcode", tier: "advanced", administrator: true },
    { group: "Storage", label: t("sections.duplicates"), path: "/storage/duplicates", tier: "advanced", administrator: true },
    { group: "Storage", label: t("sections.belongsElsewhere"), path: "/storage/belongs-elsewhere", tier: "advanced", administrator: true },
    { group: "Storage", label: t("sections.rename"), path: "/storage/rename", tier: "advanced", administrator: true },
    // Every library's waiting files at once; one library's are under its own Files.
    { group: "Storage", label: t("sections.unidentified"), path: "/unidentified", tier: "advanced" },
    { group: "System", label: t("sections.users"), path: "/users", tier: "normal", administrator: true },
    { group: "System", label: t("sections.statistics"), path: "/statistics", tier: "normal", administrator: true },
    { group: "System", label: t("sections.general"), path: "/settings/general", tier: "normal", administrator: true },
    { group: "System", label: t("sections.network"), path: "/settings/network", tier: "advanced", administrator: true },
    { group: "System", label: t("sections.nodes"), path: "/settings/nodes", tier: "normal", administrator: true },
    { group: "System", label: t("sections.scheduler"), path: "/settings/scheduler", tier: "normal", administrator: true },
    { group: "System", label: t("sections.backups"), path: "/settings/backups", tier: "normal", administrator: true },
    { group: "System", label: t("sections.cache"), path: "/settings/cache", tier: "expert", administrator: true },
    { group: "System", label: t("sections.disk"), path: "/settings/disk", tier: "expert", administrator: true },
    { group: "System", label: t("sections.database"), path: "/settings/database", tier: "expert", administrator: true },
    { group: "System", label: t("sections.logs"), path: "/settings/logs", tier: "advanced", administrator: true },
    { group: "System", label: t("sections.providers"), path: "/settings/providers", tier: "advanced", administrator: true },
  ],
};

const GLOBAL_SECTIONS: readonly Section[] = [ACTIVITY, CONNECTIONS, SETTINGS];

/** A library's four entries after its own levels: what it lacks, what happened and how it stands, its files, its
 *  configuration. */
export function librarySections(categoryId: string, kinds: readonly LibraryKind[] = []): readonly Section[] {
  if (kinds.length < 2) return ownSections(categoryId);
  // A mixed library's entries hold each of its types' pages, named by type (plan 10-libraries L4).
  return ownSections(categoryId).map((section, index) => ({
    ...section,
    tabs: kinds.flatMap((kind) =>
      ownSections(kind.categoryId)[index]!.tabs.map((tab) => ({ ...tab, label: `${tab.label} · ${kind.label}` })),
    ),
  }));
}

/** One media type of a library: its category and what its works are called ("Movies"). */
export interface LibraryKind {
  readonly categoryId: string;
  readonly label: string;
}

function ownSections(categoryId: string): readonly Section[] {
  const base = `/library/${categoryId}`;
  return [
    {
      key: `library:${categoryId}:wanted`,
      label: t("sections.wanted"),
      tabs: [{ label: t("sections.wanted"), path: `${base}/wanted`, tier: "normal" }],
    },
    {
      key: `library:${categoryId}:insights`,
      label: t("sections.insights"),
      tabs: [
        { label: t("sections.statistics"), path: `${base}/statistics`, tier: "normal" },
        { label: t("sections.activity"), path: `${base}/activity`, tier: "advanced" },
      ],
    },
    {
      key: `library:${categoryId}:files`,
      label: t("sections.files"),
      tabs: [
        { label: t("sections.unidentified"), path: "/unidentified", search: { category_id: categoryId }, tier: "normal" },
        { label: t("sections.import"), path: `${base}/import`, tier: "advanced", administrator: true },
        { label: t("sections.duplicates"), path: `${base}/duplicates`, tier: "advanced" },
        { label: t("sections.defective"), path: `${base}/defects`, tier: "normal" },
        { label: t("sections.packs"), path: `${base}/packs`, tier: "expert", administrator: true },
        { label: t("sections.belongsElsewhere"), path: `${base}/check`, tier: "normal" },
      ],
    },
    {
      key: `library:${categoryId}:settings`,
      label: t("sections.settings"),
      tabs: [
        { label: t("sections.quality"), path: `${base}/config/quality`, tier: "expert", administrator: true },
        { label: t("sections.naming"), path: `${base}/config/naming`, tier: "advanced", administrator: true },
        { label: t("sections.metadata"), path: `${base}/config/metadata`, tier: "expert", administrator: true },
        { label: t("sections.fileManagement"), path: `${base}/config/file-management`, tier: "expert", administrator: true },
        { label: t("sections.importLists"), path: `${base}/config/import-lists`, tier: "advanced", administrator: true },
        { label: t("sections.suggestedFor"), path: `${base}/config/rules`, tier: "advanced", administrator: true },
      ],
    },
    {
      key: `library:${categoryId}:watched`,
      label: t("sections.watched"),
      tabs: [{ label: t("sections.watched"), path: `${base}/watched`, tier: "advanced", administrator: true }],
    },
  ];
}

/** Who is looking: a tab they may not open is absent, never disabled. */
export interface Viewer {
  readonly tier: Tier;
  readonly administrator: boolean;
}

export function visibleTabs(section: Section, viewer: Viewer): readonly SectionTab[] {
  return section.tabs.filter((tab) => isTierVisible(viewer.tier, tab.tier) && (viewer.administrator || !tab.administrator));
}

/** Where the address bar is, as far as tabs care. */
export interface Place {
  readonly path: string;
  readonly categoryId?: string;
}

export function isAt(tab: SectionTab, place: Place): boolean {
  if (place.path !== tab.path && !place.path.startsWith(`${tab.path}/`)) return false;
  return tab.search === undefined || tab.search.category_id === place.categoryId;
}

/** The section the current page belongs to, if any; the library sections are tried for the library in the address. */
export function sectionAt(place: Place, libraryId: string | undefined, kinds: readonly LibraryKind[] = []): Section | undefined {
  const candidates = [...(libraryId ? librarySections(libraryId, kinds) : []), ...GLOBAL_SECTIONS];
  return candidates.find((section) => section.tabs.some((tab) => isAt(tab, place)));
}

/** The tier at which the page at `path` is shown; "normal" for a page no section lists. */
export function pageTier(path: string): Tier {
  for (const section of GLOBAL_SECTIONS) {
    const tab = section.tabs.find((entry) => entry.path === path);
    if (tab) return tab.tier;
  }
  return "normal";
}

const LAST_TAB_PREFIX = "solarr.tab.";

/** The tab a section was last left on, so its sidebar entry returns there; undefined when none is remembered. */
function lastTab(section: Section, viewer: Viewer): SectionTab | undefined {
  try {
    const label = localStorage.getItem(LAST_TAB_PREFIX + section.key);
    return visibleTabs(section, viewer).find((tab) => tab.label === label);
  } catch {
    return undefined;
  }
}

export function rememberTab(section: Section, tab: SectionTab): void {
  try {
    localStorage.setItem(LAST_TAB_PREFIX + section.key, tab.label);
  } catch {
    // Denied storage only loses the shortcut back to this tab.
  }
}

/** Where a section's sidebar entry leads: the tab last opened, else its first one the viewer may see. */
export function entryTab(section: Section, viewer: Viewer): SectionTab | undefined {
  return lastTab(section, viewer) ?? visibleTabs(section, viewer)[0];
}
