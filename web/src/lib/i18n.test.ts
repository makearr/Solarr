import { describe, expect, it } from "vitest";

import type { components } from "@/api/schema";

import { t, vocabularyOf } from "./i18n";

const series: components["schemas"]["MediaTypeInfo"] = {
  key: "tv", label: "TV", genre_tree: { key: "screen", label: "Film and TV" }, ratings: true, work: { one: "Series", many: "Series" }, part: { one: "", many: "" }, group: { one: "", many: "" },
  lead_people: { one: "", many: "" }, organisation: { one: "", many: "" }, roles: [], follow_options: [], facets: [],
  monitor_options: [], search_terms: [], work_image: "poster", wanted_grain: "part", add_kinds: [], commits_held_imports: false, duplicates_by_name: false, video_files: false, adopts_video_works: false,
  file_settings: [], scan_monitor: { setting: "tv_monitor", label: "", options: [] }, searches_library: false, cover_sources: false, release_filters: false, part_coverage: false, previewable_settings: [],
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

  it("keeps a placeholder it has no value for, and falls back to neutral words for a type without its own", () => {
    expect(t("work.remove.title", {})).toBe("Remove {title}");
    expect(t("work.noParts", vocabularyOf(series))).toBe("No parts are known yet.");
  });
});
