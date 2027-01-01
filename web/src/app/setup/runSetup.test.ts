import { describe, expect, it, vi } from "vitest";

import { api } from "@/api/client";

import { starterProfile } from "./QualityStep";
import { buildTasks, foldersOf, runTasks, syncOptions } from "./runSetup";
import { DEFAULT_CHOICES, EMPTY_WIZARD, stepsOf, suggestedLanguages, type WizardConnection, type WizardLibrary, type WizardState } from "./wizardState";

const library: WizardLibrary = { key: "arr-3", name: "Movies", mediaType: "movie", kind: "", folders: [], starter: "arr" };
const connection: WizardConnection = {
  instanceId: 3, app: "radarr", name: "Radarr", baseUrl: "http://radarr:7878", libraryKey: "arr-3", push: false,
  folderMaps: [{ arrPath: "/movies", here: "/mnt/movies/" }, { arrPath: "/4k", here: "/4k" }, { arrPath: "/dup", here: "/mnt/movies" }],
  choices: { ...DEFAULT_CHOICES },
};
const prowlarr: WizardConnection = { instanceId: 9, app: "prowlarr", name: "Prowlarr", baseUrl: "http://prowlarr:9696", folderMaps: [], choices: { ...DEFAULT_CHOICES }, push: false };
const migrating: WizardState = { ...EMPTY_WIZARD, path: "migrate", languages: ["en"], libraries: [library], connections: [prowlarr, connection] };

describe("the library folders of a migrating connection", () => {
  it("are the places its folders are here, once each, without a trailing slash", () => {
    expect(foldersOf(migrating, library)).toEqual(["/mnt/movies", "/4k"]);
  });
  it("on the fresh path are the folders typed, those that are not absolute dropped", () => {
    expect(foldersOf(EMPTY_WIZARD, { ...library, key: "x", folders: ["/a", "", "relative"] })).toEqual(["/a"]);
  });
});

describe("syncOptions", () => {
  it("rewrites only the folders that differ and carries the library and the extras", () => {
    expect(syncOptions(connection, 12)).toEqual({
      mode: "add", monitored: true, unmonitored: true, albums: "all", limit: 0,
      indexers: true, download_clients: true, import_lists: true,
      path_rewrites: [{ from: "/movies", to: "/mnt/movies/" }, { from: "/dup", to: "/mnt/movies" }],
      new_folders_library_id: 12,
    });
  });
});

describe("buildTasks", () => {
  it("makes the library before the import, and Prowlarr's indexers before the import that would find them keyless", () => {
    const ids = buildTasks(migrating).map((task) => task.id);
    expect(ids).toEqual(["languages", "companion", "library:arr-3", "prowlarr:9", "link:3", "import:3"]);
    const imported = buildTasks(migrating).find((task) => task.id === "import:3");
    expect(imported?.needs).toEqual(["link:3", "prowlarr:9"]);
  });
  it("leaves companion mode out when replacing the *Arr apps was chosen, and switches on only the features chosen", () => {
    const replacing = buildTasks({ ...migrating, companion: false, features: ["discover"] }).map((task) => task.id);
    expect(replacing).toEqual(["languages", "library:arr-3", "prowlarr:9", "link:3", "import:3", "features"]);
  });
  it("sets a starter quality only on a library it made", () => {
    const fresh: WizardState = { ...EMPTY_WIZARD, libraries: [{ ...library, key: "a", starter: "space" }, { ...library, key: "b", starter: "space", libraryId: 4 }] };
    expect(buildTasks(fresh).map((task) => task.id)).toEqual(["library:a", "quality:a", "library:b"]);
  });
});

describe("starterProfile", () => {
  const profiles = [
    { id: 1, name: "Lossy 320", media_type: "music", rules: "{}", upgrade: "{}", subtitle_forced: "keep" as const, subtitle_hearing_impaired: "fallback" as const },
    { id: 2, name: "Space conscious", media_type: "music", rules: "{}", upgrade: "{}", subtitle_forced: "keep" as const, subtitle_hearing_impaired: "fallback" as const },
  ];
  it("finds the shipped profile a starter means, and none for the *Arr's or the default", () => {
    expect(starterProfile(profiles, "music", "balanced")?.id).toBe(1);
    expect(starterProfile(profiles, "music", "arr")).toBeUndefined();
    expect(starterProfile(profiles, "music", "keep")).toBeUndefined();
    expect(starterProfile(profiles, "unknown", "best")).toBeUndefined();
  });
});

describe("the steps", () => {
  it("differ by path and are only the start before one is chosen", () => {
    expect(stepsOf(undefined)).toEqual(["start"]);
    expect(stepsOf("migrate")).not.toContain("libraries");
    expect(stepsOf("fresh")).toContain("tools");
    expect(stepsOf("migrate")).toContain("features");
  });
});

describe("suggestedLanguages", () => {
  it("lists what the connected apps asked for, each once and in connection order", () => {
    const state: WizardState = {
      ...EMPTY_WIZARD,
      connections: [{ ...connection, languages: ["ja", "en"] }, { ...connection, instanceId: 4, languages: ["en", "de"] }, { ...connection, instanceId: 5 }],
    };
    expect(suggestedLanguages(state)).toEqual(["ja", "en", "de"]);
    expect(suggestedLanguages(EMPTY_WIZARD)).toEqual([]);
  });
});

describe("runTasks", () => {
  it("starts a folder taken over from an app read only while running beside it, and a typed folder not", async () => {
    const bodies: unknown[] = [];
    vi.spyOn(api, "GET").mockResolvedValue({ data: [], response: new Response() } as never);
    vi.spyOn(api, "POST").mockImplementation((async (path: string, options: { body: unknown }) => {
      if (path === "/rootfolders") bodies.push(options.body);
      return { data: { id: 1 }, response: new Response() };
    }) as never);
    const typed: WizardState = { ...EMPTY_WIZARD, path: "fresh", libraries: [{ ...library, key: "new", madeId: 7, folders: ["/media"], starter: "keep" }] };
    await runTasks(typed, () => {}, () => {});
    const adopted: WizardState = { ...typed, libraries: [{ ...library, madeId: 7, starter: "keep" }], connections: [connection] };
    await runTasks(adopted, () => {}, () => {});
    await runTasks({ ...adopted, companion: false }, () => {}, () => {});
    vi.restoreAllMocks();
    expect(bodies.slice(0, 2)).toEqual([{ path: "/media", read_only: false }, { path: "/mnt/movies", read_only: true }]);
    expect(bodies.at(-1)).toEqual({ path: "/4k", read_only: false });
  });

  it("does not write a library down as done when attaching its folder is not confirmed", async () => {
    const fresh: WizardState = { ...EMPTY_WIZARD, path: "fresh", libraries: [{ ...library, key: "new", madeId: 7, folders: ["/media"], starter: "keep" }] };
    vi.spyOn(api, "GET").mockResolvedValue({ data: [{ id: 1, path: "/media" }], response: new Response() } as never);
    vi.spyOn(api, "POST").mockResolvedValue({ error: "", response: new Response(null, { status: 502 }) } as never);
    const written: WizardState[] = [];
    const reported: string[] = [];
    await runTasks(fresh, (next) => written.push(next), (id, status) => reported.push(`${id} ${status.state}`));
    expect(reported).toContain("library:new failed");
    expect(written.flatMap((state) => state.done)).not.toContain("library:new");
    vi.restoreAllMocks();
  });
});
