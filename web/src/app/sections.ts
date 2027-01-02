import {
  Activity, CalendarDays, Compass, Download, FolderOpen, HardDrive, HeartPulse, History, Inbox, LayoutDashboard, ListChecks, Plug, RefreshCw, Server, Settings,
  type LucideIcon, FolderInput,
} from "lucide-react";

import { t } from "@/lib/i18n";
import { isTierVisible, type Tier } from "@/lib/useTier";

/** What only some installations have: a page that waits on one is absent without it. */
export type Condition = "discover" | "calendar" | "music";

export type BadgeName = "downloads" | "wanted" | "review" | "transcoding" | "status";

/** One page: a tab of an entry, a page of the settings menu or of a library. */
export interface NavPage {
  readonly label: string;
  readonly path: string;
  /** Query the page needs to show this content. */
  readonly search?: Readonly<Record<string, string>>;
  readonly tier: Tier;
  /** Only an administrator may open it. */
  readonly administrator?: boolean;
  readonly when?: Condition;
  /** The tab showing all of its entry, so the page keeps the entry's name. */
  readonly whole?: boolean;
}

/** A sidebar entry and the tabs of the page it opens. */
export interface NavEntry {
  readonly key: string;
  readonly label: string;
  readonly icon: LucideIcon;
  readonly path: string;
  readonly tier: Tier;
  readonly administrator?: boolean;
  readonly when?: Condition;
  readonly badge?: BadgeName;
  readonly tabs: readonly NavPage[];
}

export interface NavGroup {
  readonly key: "overview" | "tasks" | "system";
  readonly label: string;
  readonly entries: readonly NavEntry[];
}

const page = (label: string, path: string, more: Partial<NavPage> = {}): NavPage => ({ label, path, tier: "normal", ...more });
const admin = { administrator: true } as const;
const whole = { whole: true } as const;
const advanced = { tier: "advanced" } as const;
const expert = { tier: "expert" } as const;

export const STATISTICS_PAGES = ["overview", "libraries", "activity", "process", "disks", "network", "cache", "transcodes", "scheduler"] as const;

export const NAVIGATION: readonly NavGroup[] = [
  {
    key: "overview",
    label: t("nav.overview"),
    entries: [
      { key: "dashboard", label: t("nav.dashboard"), icon: LayoutDashboard, path: "/", tier: "normal", tabs: [] },
      {
        key: "discover", label: t("discover.page"), icon: Compass, path: "/discover", tier: "normal", when: "discover",
        tabs: [
          page(t("nav.suggestions"), "/discover", whole),
          page(t("nav.myRequests"), "/discover/requests"),
          page(t("discover.hiddenView"), "/discover/hidden"),
        ],
      },
      { key: "calendar", label: t("nav.calendar"), icon: CalendarDays, path: "/calendar", tier: "normal", when: "calendar", tabs: [] },
    ],
  },
  {
    key: "tasks",
    label: t("nav.tasks"),
    entries: [
      { key: "import", label: t("files.tab.import"), icon: FolderInput, path: "/import", tier: "normal", administrator: true, tabs: [] },
      {
        key: "downloads", label: t("nav.downloads"), icon: Download, path: "/downloads", tier: "normal", badge: "downloads",
        tabs: [
          page(t("nav.active"), "/downloads"),
          page(t("nav.waiting"), "/downloads/waiting"),
          page(t("nav.blocklist"), "/downloads/blocklist", { ...advanced, ...admin }),
        ],
      },
      {
        key: "wanted", label: t("nav.wanted"), icon: ListChecks, path: "/wanted", tier: "normal", badge: "wanted",
        tabs: [
          page(t("providerDefs.filter.all"), "/wanted", whole),
          page(t("nav.missing"), "/wanted/missing"),
          page(t("nav.upgrades"), "/wanted/upgrades"),
          page(t("nav.subtitles"), "/wanted/subtitles"),
          page(t("nav.incomplete"), "/wanted/incomplete", { when: "music" }),
        ],
      },
      {
        key: "review", label: t("nav.review"), icon: Inbox, path: "/review", tier: "normal", badge: "review",
        tabs: [
          page(t("providerDefs.filter.all"), "/review", whole),
          page(t("files.tab.unidentified"), "/review/unidentified"),
          page(t("files.tab.duplicates"), "/review/duplicates", advanced),
          page(t("nav.wrongLibrary"), "/review/wrong-library"),
          page(t("files.tab.defective"), "/review/defective"),
          page(t("nav.problems"), "/review/problems", admin),
          page(t("sections.requests"), "/review/requests", admin),
        ],
      },
      {
        key: "transcoding", label: t("nav.transcoding"), icon: RefreshCw, path: "/transcoding", tier: "advanced", administrator: true, badge: "transcoding",
        tabs: [
          page(t("transcode.tab.overview"), "/transcoding", { ...advanced, ...admin, ...whole }),
          page(t("transcode.tab.queue"), "/transcoding/queue", { ...advanced, ...admin }),
          page(t("transcode.tab.files"), "/transcoding/files", { ...advanced, ...admin }),
          page(t("transcode.tab.history"), "/transcoding/history", { ...advanced, ...admin }),
        ],
      },
      {
        key: "files", label: t("nav.files"), icon: FolderOpen, path: "/files", tier: "normal", administrator: true,
        tabs: [
          // The same two pages as under Review, at addresses of their own so the tab row stays this one.
          page(t("files.tab.duplicates"), "/files/duplicates", { ...advanced, ...admin }),
          page(t("nav.wrongLibrary"), "/files/wrong-library", admin),
          page(t("sections.rename"), "/files/rename", { ...advanced, ...admin }),
          page(t("files.tab.tag-changes"), "/files/tag-changes", admin),
          page(t("nav.moves"), "/files/moves", { ...advanced, ...admin }),
          page(t("files.tab.recycle-bin"), "/files/recycle-bin", admin),
        ],
      },
      {
        key: "history", label: t("sections.history"), icon: History, path: "/history", tier: "normal",
        tabs: [
          page(t("nav.events"), "/history"),
          page(t("globalWanted.tabRecent"), "/history/added"),
          page(t("sections.notifications"), "/history/notifications"),
          page(t("sections.jobs"), "/history/jobs", advanced),
        ],
      },
    ],
  },
  {
    key: "system",
    label: t("sections.systemGroup"),
    entries: [
      {
        key: "connections", label: t("nav.connections"), icon: Plug, path: "/connections", tier: "normal", administrator: true,
        tabs: [
          page(t("providerDefs.filter.all"), "/connections", { ...admin, ...whole }),
          page(t("sections.downloadClients"), "/connections/downloaders", admin),
          page(t("sections.indexers"), "/connections/indexers", admin),
          page(t("sections.arrApps"), "/connections/arr", admin),
          page(t("sections.mediaServers"), "/connections/media-servers", admin),
          page(t("sections.instances"), "/connections/instances", { ...advanced, ...admin }),
          page(t("sections.webhooks"), "/connections/webhooks", { ...advanced, ...admin }),
        ],
      },
      { key: "storage", label: t("sections.storageGroup"), icon: HardDrive, path: "/storage", tier: "advanced", administrator: true, tabs: [] },
      { key: "nodes", label: t("sections.nodes"), icon: Server, path: "/nodes", tier: "normal", administrator: true, tabs: [] },
      {
        key: "statistics", label: t("nav.statistics"), icon: Activity, path: "/statistics", tier: "normal", administrator: true,
        tabs: STATISTICS_PAGES.map((tab) =>
          page(t(`systemStatistics.tab.${tab}`), "/statistics", { ...admin, ...(tab === "overview" ? whole : { search: { tab } }) }),
        ),
      },
      {
        key: "status", label: t("nav.status"), icon: HeartPulse, path: "/status", tier: "normal", administrator: true, badge: "status",
        tabs: [
          page(t("nav.health"), "/status", admin),
          page(t("nav.schedule"), "/status/schedule", admin),
          page(t("sections.logs"), "/status/logs", { ...advanced, ...admin }),
          page(t("sections.backups"), "/status/backups", admin),
          page(t("nav.about"), "/status/about", admin),
        ],
      },
      { key: "settings", label: t("sections.settings"), icon: Settings, path: "/settings", tier: "normal", administrator: true, tabs: [] },
    ],
  },
];

export interface SettingsGroup {
  readonly key: "media" | "finding" | "playback" | "application";
  readonly label: string;
  readonly pages: readonly NavPage[];
}

export const SETTINGS_MENU: readonly SettingsGroup[] = [
  {
    key: "media",
    label: t("sections.mediaGroup"),
    pages: [
      page(t("sections.libraries"), "/settings/libraries", admin),
      page(t("sections.quality"), "/settings/quality", { ...expert, ...admin }),
      page(t("sections.metadata"), "/settings/metadata", { ...expert, ...admin }),
      page(t("sections.learned"), "/settings/learned", { ...advanced, ...admin }),
      page(t("sections.aliasLists"), "/settings/alias-lists", { ...advanced, ...admin }),
      page(t("sections.blockLists"), "/settings/block-lists", { ...advanced, ...admin }),
      page(t("sections.subtitles"), "/settings/subtitles", admin),
      page(t("sections.tags"), "/settings/tags", admin),
    ],
  },
  {
    key: "finding",
    label: t("nav.finding"),
    pages: [
      page(t("sections.searching"), "/settings/searching", admin),
      page(t("sections.discover"), "/settings/discover", admin),
      page(t("sections.rules"), "/settings/rules", { ...advanced, ...admin }),
      page(t("sections.importLists"), "/settings/import-lists", { ...advanced, ...admin }),
      page(t("nav.unwantedFiles"), "/settings/blocklists", { ...expert, ...admin }),
    ],
  },
  {
    key: "playback",
    label: t("nav.playbackAndFiles"),
    pages: [
      page(t("sections.player"), "/settings/player", admin),
      page(t("nav.transcoding"), "/settings/transcoding", { ...advanced, ...admin }),
      page(t("sections.cache"), "/settings/cache", { ...expert, ...admin }),
      page(t("sections.disk"), "/settings/disk", { ...expert, ...admin }),
    ],
  },
  {
    key: "application",
    label: t("nav.application"),
    pages: [
      page(t("sections.general"), "/settings/general", admin),
      page(t("nav.appearance"), "/settings/appearance"),
      page(t("sections.users"), "/settings/users", admin),
      page(t("sections.network"), "/settings/network", { ...advanced, ...admin }),
      page(t("nav.providerDefinitions"), "/settings/providers", { ...advanced, ...admin }),
      page(t("sections.database"), "/settings/database", { ...expert, ...admin }),
    ],
  },
];

/** One media type of a library: its category and what its works are called ("Movies"). */
export interface LibraryKind {
  readonly categoryId: string;
  readonly label: string;
}

/** A library's tab after Browse: what it lacks, its files, how it stands, what was watched, its settings. */
export interface LibrarySection {
  readonly key: "wanted" | "files" | "insights" | "watched" | "settings";
  readonly label: string;
  /** The pages behind the tab; more than one are chosen by chips. */
  readonly pages: readonly NavPage[];
}

/** The library sections for one category; in a mixed library the chips choose which member a page shows. */
export function librarySections(categoryId: string): readonly LibrarySection[] {
  const base = `/library/${categoryId}`;
  return [
    { key: "wanted", label: t("sections.wanted"), pages: [page(t("sections.wanted"), `${base}/wanted`)] },
    {
      key: "files",
      label: t("nav.files"),
      pages: [
        page(t("files.tab.unidentified"), `${base}/unidentified`),
        page(t("files.tab.import"), `${base}/import`, { ...advanced, ...admin }),
        page(t("files.tab.duplicates"), `${base}/duplicates`, advanced),
        page(t("files.tab.defective"), `${base}/defects`),
        page(t("sections.packs"), `${base}/packs`, { ...expert, ...admin }),
        page(t("nav.wrongLibrary"), `${base}/check`),
      ],
    },
    {
      key: "insights",
      label: t("sections.insights"),
      pages: [page(t("sections.statistics"), `${base}/statistics`)],
    },
    { key: "watched", label: t("sections.watched"), pages: [page(t("sections.watched"), `${base}/watched`, { ...advanced, ...admin })] },
    {
      key: "settings",
      label: t("nav.librarySettings"),
      pages: [
        page(t("libraryFolders.folders"), `${base}/config/folders`, admin),
        page(t("sections.quality"), `${base}/config/quality`, { ...expert, ...admin }),
        page(t("sections.naming"), `${base}/config/naming`, { ...advanced, ...admin }),
        page(t("sections.metadata"), `${base}/config/metadata`, { ...expert, ...admin }),
        page(t("sections.fileManagement"), `${base}/config/file-management`, { ...expert, ...admin }),
        page(t("sections.importLists"), `${base}/config/import-lists`, { ...advanced, ...admin }),
        page(t("sections.suggestedFor"), `${base}/config/rules`, { ...advanced, ...admin }),
      ],
    },
  ];
}

/** Who is looking: a page they may not open is absent, never disabled. */
export interface Viewer {
  readonly tier: Tier;
  readonly administrator: boolean;
  readonly conditions?: ReadonlySet<Condition>;
}

type Gated = Pick<NavPage, "tier" | "administrator" | "when">;

export function isVisible(item: Gated, viewer: Viewer): boolean {
  return isTierVisible(viewer.tier, item.tier)
    && (viewer.administrator || !item.administrator)
    && (item.when === undefined || (viewer.conditions?.has(item.when) ?? false));
}

export function visibleTabs(pages: readonly NavPage[], viewer: Viewer): readonly NavPage[] {
  return pages.filter((tab) => isVisible(tab, viewer));
}

/** The sidebar's groups with what the viewer may open; an empty group is left out. */
export function visibleNavigation(viewer: Viewer): readonly NavGroup[] {
  return NAVIGATION
    .map((group) => ({ ...group, entries: group.entries.filter((entry) => isVisible(entry, viewer)) }))
    .filter((group) => group.entries.length > 0);
}

export function visibleSettings(viewer: Viewer): readonly SettingsGroup[] {
  return SETTINGS_MENU
    .map((group) => ({ ...group, pages: visibleTabs(group.pages, viewer) }))
    .filter((group) => group.pages.length > 0);
}

/** Where the address bar is, as far as tabs care. */
export interface Place {
  readonly path: string;
  readonly search?: Readonly<Record<string, unknown>>;
}

export function isAt(tab: NavPage, place: Place): boolean {
  if (place.path !== tab.path && !(tab.path !== "/" && place.path.startsWith(`${tab.path}/`))) return false;
  return Object.entries(tab.search ?? {}).every(([key, value]) => place.search?.[key] === value);
}

/** The page of these the address shows: the closest, so "/downloads/waiting" is not also "/downloads". */
export function activeTab(tabs: readonly NavPage[], place: Place): NavPage | undefined {
  const weight = (tab: NavPage) => tab.path.length + Object.keys(tab.search ?? {}).length * 1000;
  return tabs.filter((tab) => isAt(tab, place)).sort((a, b) => weight(b) - weight(a))[0];
}

const ENTRIES = NAVIGATION.flatMap((group) => group.entries);

/** The entry the address belongs to; settings pages belong to Settings. */
export function sectionAt(path: string): NavEntry | undefined {
  if (path === "/settings" || path.startsWith("/settings/")) return ENTRIES.find((entry) => entry.key === "settings");
  return ENTRIES.filter((entry) => entry.path !== "/" && (path === entry.path || path.startsWith(`${entry.path}/`)))[0]
    ?? (path === "/" ? ENTRIES[0] : undefined);
}

const LIBRARY_ID = "0";
const DECLARED: readonly NavPage[] = [
  ...ENTRIES.flatMap((entry) => [entry, ...entry.tabs]),
  ...SETTINGS_MENU.flatMap((group) => group.pages),
  ...librarySections(LIBRARY_ID).flatMap((section) => section.pages),
  // Not in any menu: the own account is open to everyone, and every library's configuration closed.
  page("account", "/settings/user"),
  page("configuration", `/library/${LIBRARY_ID}/config`, admin),
];

/** The declared page an address lies on or under, the closest one; a library's pages stand for every library's. */
export function declaredAt(path: string): NavPage | undefined {
  const at = path.replace(/^\/library\/[^/]+(?=\/|$)/, `/library/${LIBRARY_ID}`);
  return DECLARED
    .filter((entry) => !entry.search && (at === entry.path || (entry.path !== "/" && at.startsWith(`${entry.path}/`))))
    .sort((a, b) => b.path.length - a.path.length)[0];
}

/** The tier at which the page at `path` is shown; "normal" for a page nothing declares. */
export function pageTier(path: string): Tier {
  return declaredAt(path.split("?")[0]!)?.tier ?? "normal";
}

const LAST_TAB_PREFIX = "solarr.tab.";

/** The tab an entry was last left on, so its sidebar row returns there. */
function lastTab(key: string, tabs: readonly NavPage[]): NavPage | undefined {
  try {
    const label = localStorage.getItem(LAST_TAB_PREFIX + key);
    return tabs.find((tab) => tab.label === label);
  } catch {
    return undefined;
  }
}

export function rememberTab(key: string, tab: NavPage): void {
  try {
    localStorage.setItem(LAST_TAB_PREFIX + key, tab.label);
  } catch {
    // Denied storage only loses the shortcut back to this tab.
  }
}

/** Where a sidebar row or a library tab leads: the page last opened there, else the first the viewer may see. */
export function entryTab(key: string, pages: readonly NavPage[], viewer: Viewer): NavPage | undefined {
  const tabs = visibleTabs(pages, viewer);
  return lastTab(key, tabs) ?? tabs[0];
}
