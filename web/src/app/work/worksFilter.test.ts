import { expect, test } from "vitest";

import { bulkSelection, worksFilter } from "./worksFilter";

const set = (value: object) => Object.fromEntries(Object.entries(value).filter(([, entry]) => entry !== undefined));

test("a selection of everything matching carries every filter the list was narrowed by", () => {
  const filters = {
    category_id: "4", fresh: "1", tags: "live", person: "7", favorite: "only", watched: "no", status: "missing",
    above_rating: "1", own_profile: "1", whole_library: "1", type: "section:9", level: "albums", from: "m",
  };
  const listed = set(worksFilter(filters));
  const selected = bulkSelection({ kind: "query", filters, excluded: [3] }, { sort: "title", direction: "asc" });
  expect(Object.keys(listed)).toHaveLength(12);
  expect(set(selected)).toEqual({ ...listed, category_id: 4, excluded_ids: [3], sort: "title" });
});

test("the letter counts only in an ascending order by name, as in the list", () => {
  const from = (sort: string, direction: "asc" | "desc") =>
    set(bulkSelection({ kind: "query", filters: { from: "m" }, excluded: [] }, { sort, direction }));
  expect([from("artist", "asc"), from("title", "desc"), from("year", "asc")]).toEqual([
    { excluded_ids: [], from: "m", sort: "artist" }, { excluded_ids: [] }, { excluded_ids: [] },
  ]);
});

test("a type chip belongs to the All list alone", () => {
  expect([worksFilter({ type: "tv" }).media_type, worksFilter({ type: "tv", whole_library: "1" }).media_type]).toEqual([undefined, "tv"]);
});
