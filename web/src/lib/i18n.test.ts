import { describe, expect, it } from "vitest";

import type { components } from "@/api/schema";

import { t, vocabularyOf } from "./i18n";

const series: components["schemas"]["MediaTypeInfo"] = {
  key: "tv", label: "TV", genre_tree: { key: "screen", label: "Film and TV" }, ratings: true, work: { one: "Series", many: "Series" }, part: { one: "", many: "" }, group: { one: "", many: "" },
  lead_people: { one: "", many: "" }, organisation: { one: "", many: "" }, roles: [], follow_options: [], follow_subjects: [], follows_everything: false, follow_family: "", facets: [],
  monitor_options: [], search_terms: [], work_image: "poster", wanted_grain: "part", add_kinds: [], commits_held_imports: false, pairs_held_imports: false, duplicates_by_name: false, video_files: false, weekly_releases: false, retags_releases: false, adopts_video_works: false,
  file_settings: [], scan_monitor: { setting: "tv_monitor", text: "", options: [] }, searches_library: false, cover_sources: false, release_filters: false, part_coverage: false, previewable_settings: [],
};

describe("t", () => {
  it("fills placeholders from the media type's words", () => {
    expect(t("action.searchAll", vocabularyOf({ ...series, work: { one: "Album", many: "Albums" } }))).toBe("Search all albums");
    expect(t("action.searchAll", vocabularyOf(series))).toBe("Search all series");
  });

  it("words a part by the library's kind when the kind has its own", () => {
    const comics = { ...series, part: { one: "Issue", many: "Issues" }, kinds: [{ key: "manga", label: "Manga", part: { one: "Volume", many: "Volumes" } }, { key: "comics", label: "Comics" }] };
    expect(vocabularyOf(comics, "manga").parts).toBe("volumes");
    expect(vocabularyOf(comics, "comics").parts).toBe("issues");
    expect(vocabularyOf(comics).parts).toBe("issues");
  });

  it("words a work by the library's kind when the kind has its own", () => {
    const adult = { ...series, work: { one: "Scene", many: "Scenes" }, kinds: [{ key: "scenes", label: "Scenes" }, { key: "movies", label: "Movies", work: { one: "Movie", many: "Movies" } }] };
    expect(vocabularyOf(adult, "movies").Works).toBe("Movies");
    expect(vocabularyOf(adult, "scenes").Works).toBe("Scenes");
    expect(vocabularyOf(adult).works).toBe("scenes");
  });

  it("words an organisation by the library's kind when the kind has its own", () => {
    const tv = { ...series, organisation: { one: "Network", many: "Networks" }, kinds: [{ key: "series", label: "Series" }, { key: "anime", label: "Anime", organisation: { one: "Studio", many: "Studios" } }] };
    expect([vocabularyOf(tv, "anime").Organisations, vocabularyOf(tv, "series").Organisations, vocabularyOf(tv).organisation]).toEqual(["Studios", "Networks", "network"]);
  });

  it("words a count by its number", () => {
    expect(t("watched.done", { files: 1 })).toBe("1 file moved to the recycle bin.");
    expect(t("watched.done", { files: "1,204" })).toBe("1,204 files moved to the recycle bin.");
    expect(t("defects.confirmDelete", { count: 1 })).toBe("Delete 1 file?");
    expect(t("defects.confirmDelete", { count: 0 })).toBe("Delete 0 files?");
    expect(t("setup.left.keys", { count: 1 })).toBe("1 indexer needs their key");
  });

  it("reads a count of one with the type's singular word", () => {
    expect(t("workIndex.noUndo", { count: 1 })).toBe("This changes 1 work at once and cannot be undone from here.");
  });

  it("keeps a placeholder it has no value for, and falls back to neutral words for a type without its own", () => {
    expect(t("work.remove.title", {})).toBe("Remove {title}");
    expect(t("work.noParts", vocabularyOf(series))).toBe("No parts are known yet.");
  });
});
