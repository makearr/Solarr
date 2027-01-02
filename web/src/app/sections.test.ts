import { beforeEach, describe, expect, test } from "vitest";

import type { Tier } from "@/lib/useTier";

import {
  activeTab, declaredAt, entryTab, librarySections, pageTier, rememberTab, sectionAt, visibleNavigation, visibleSettings, visibleTabs,
  type Condition, type Viewer,
} from "./sections";

beforeEach(() => localStorage.clear());

const every = new Set<Condition>(["discover", "calendar", "music"]);
const viewer = (tier: Tier, administrator: boolean): Viewer => ({ tier, administrator, conditions: every });
const names = (pages: readonly { label: string }[]) => pages.map((page) => page.label).join(", ");

/** The sidebar as lines: "Group / Entry: tabs". */
const tree = (who: Viewer) =>
  visibleNavigation(who).flatMap((group) =>
    group.entries.map((entry) => {
      const tabs = visibleTabs(entry.tabs, who);
      return `${group.label} / ${entry.label}${tabs.length ? `: ${names(tabs)}` : ""}`;
    }),
  );
const settings = (who: Viewer) => visibleSettings(who).map((group) => `${group.label}: ${names(group.pages)}`);
const library = (who: Viewer) =>
  librarySections("7").flatMap((section) => {
    const pages = visibleTabs(section.pages, who);
    return pages.length ? [`${section.label}: ${names(pages)}`] : [];
  });

const OVERVIEW = ["Overview / Dashboard", "Overview / Discover: Suggestions, My requests, Hidden", "Overview / Calendar"];
const HISTORY = "Tasks / History: Events, Recently added, Notifications";
const WANTED = "Tasks / Wanted: All, Missing, Upgrades, Subtitles, Incomplete";

describe("the sidebar", () => {
  test.each([
    ["normal", [...OVERVIEW,
      "Tasks / Downloads: Active, Waiting", WANTED, "Tasks / Review: All, Unidentified, Wrong library, Defective", HISTORY]],
    ["advanced", [...OVERVIEW,
      "Tasks / Downloads: Active, Waiting", WANTED, "Tasks / Review: All, Unidentified, Duplicates, Wrong library, Defective", `${HISTORY}, Jobs`]],
    ["expert", [...OVERVIEW,
      "Tasks / Downloads: Active, Waiting", WANTED, "Tasks / Review: All, Unidentified, Duplicates, Wrong library, Defective", `${HISTORY}, Jobs`]],
  ] as const)("a user at the %s level", (tier, expected) => {
    expect(tree(viewer(tier, false))).toEqual(expected);
  });

  const statistics = "System / Statistics: Overview, Libraries, Activity, Solarr process, Disks, Network, Cache, Transcodes, Scheduler";
  test("an administrator at the normal level", () => {
    expect(tree(viewer("normal", true))).toEqual([
      ...OVERVIEW,
      "Tasks / Import",
      "Tasks / Downloads: Active, Waiting",
      WANTED,
      "Tasks / Review: All, Unidentified, Wrong library, Defective, Problems, Requests",
      "Tasks / Files: Wrong library, Tag changes, Recycle bin",
      HISTORY,
      "System / Connections: All, Download clients, Indexers, Arr apps, Media servers",
      "System / Nodes",
      statistics,
      "System / Status: Health, Schedule, Backups, About",
      "System / Settings",
    ]);
  });

  test.each(["advanced", "expert"] as const)("an administrator at the %s level", (tier) => {
    expect(tree(viewer(tier, true))).toEqual([
      ...OVERVIEW,
      "Tasks / Import",
      "Tasks / Downloads: Active, Waiting, Blocklist",
      WANTED,
      "Tasks / Review: All, Unidentified, Duplicates, Wrong library, Defective, Problems, Requests",
      "Tasks / Transcoding: Overview, Queue, Files, History",
      "Tasks / Files: Duplicates, Wrong library, Rename, Tag changes, Moves, Recycle bin",
      `${HISTORY}, Jobs`,
      "System / Connections: All, Download clients, Indexers, Arr apps, Media servers, Instances, Webhooks",
      "System / Storage",
      "System / Nodes",
      statistics,
      "System / Status: Health, Schedule, Logs, Backups, About",
      "System / Settings",
    ]);
  });

  test("what an installation has not got is absent", () => {
    const bare: Viewer = { tier: "normal", administrator: false };
    expect(tree(bare)).toEqual([
      "Overview / Dashboard", "Tasks / Downloads: Active, Waiting", "Tasks / Wanted: All, Missing, Upgrades, Subtitles",
      "Tasks / Review: All, Unidentified, Wrong library, Defective", HISTORY,
    ]);
  });
});

describe("the settings menu", () => {
  test("shows a user only Appearance", () => {
    expect(settings(viewer("expert", false))).toEqual(["Application: Appearance"]);
  });

  test.each([
    ["normal", ["Media: Libraries, Subtitles, Tags", "Finding: Searching, Discover", "Playback and files: Player", "Application: General, Appearance, Users"]],
    ["advanced", [
      "Media: Libraries, Learned, Alias lists, Block lists, Subtitles, Tags", "Finding: Searching, Discover, Rules, Import lists", "Playback and files: Player, Transcoding",
      "Application: General, Appearance, Users, Network, Provider definitions",
    ]],
    ["expert", [
      "Media: Libraries, Quality, Metadata, Learned, Alias lists, Block lists, Subtitles, Tags", "Finding: Searching, Discover, Rules, Import lists, Unwanted files",
      "Playback and files: Player, Transcoding, Cache, Disk", "Application: General, Appearance, Users, Network, Provider definitions, Database",
    ]],
  ] as const)("an administrator at the %s level", (tier, expected) => {
    expect(settings(viewer(tier, true))).toEqual(expected);
  });
});

describe("a library's tabs", () => {
  test.each([
    ["normal", false, ["Wanted: Wanted", "Files: Unidentified, Defective, Wrong library", "Insights: Statistics"]],
    ["advanced", true, [
      "Wanted: Wanted", "Files: Unidentified, Import, Duplicates, Defective, Wrong library", "Insights: Statistics", "Watched: Watched",
      "Library settings: Folders, Naming, Import lists, Suggested for",
    ]],
    ["expert", true, [
      "Wanted: Wanted", "Files: Unidentified, Import, Duplicates, Defective, Packs, Wrong library", "Insights: Statistics", "Watched: Watched",
      "Library settings: Folders, Quality, Naming, Metadata, File management, Import lists, Suggested for",
    ]],
  ] as const)("at the %s level, administrator %s", (tier, administrator, expected) => {
    expect(library(viewer(tier, administrator))).toEqual(expected);
  });
});

describe("addresses", () => {
  test("the closest page is the active tab", () => {
    const downloads = sectionAt("/downloads/waiting")!;
    expect(downloads.key).toBe("downloads");
    expect(activeTab(downloads.tabs, { path: "/downloads/waiting" })?.label).toBe("Waiting");
    const statistics = sectionAt("/statistics")!;
    expect(activeTab(statistics.tabs, { path: "/statistics", search: { tab: "disks" } })?.label).toBe("Disks");
    expect(activeTab(statistics.tabs, { path: "/statistics", search: {} })?.label).toBe("Overview");
  });

  test("a settings page belongs to Settings, a title to nothing", () => {
    expect(sectionAt("/settings/tags")?.key).toBe("settings");
    expect(sectionAt("/")?.key).toBe("dashboard");
    expect(sectionAt("/works/4")).toBeUndefined();
  });

  test("a library's pages are declared for every library", () => {
    expect(declaredAt("/library/12/config/naming")?.label).toBe("Naming");
    expect(declaredAt("/library/12/config")?.administrator).toBe(true);
    expect(pageTier("/library/12/duplicates?x=1")).toBe("advanced");
    expect(pageTier("/nothing/here")).toBe("normal");
  });

  test("a row leads to the tab last open there, while the viewer may still see it", () => {
    const downloads = sectionAt("/downloads")!;
    const admin = viewer("advanced", true);
    expect(entryTab("downloads", downloads.tabs, admin)?.path).toBe("/downloads");
    rememberTab("downloads", downloads.tabs[2]!);
    expect(entryTab("downloads", downloads.tabs, admin)?.path).toBe("/downloads/blocklist");
    expect(entryTab("downloads", downloads.tabs, viewer("normal", false))?.path).toBe("/downloads");
  });
});
