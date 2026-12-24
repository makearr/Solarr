import { describe, expect, it } from "vitest";

import { discographyRows, sectionOf } from "./discography";

type Work = Parameters<typeof discographyRows>[0][number];
const work = (id: number, primary: string | undefined, secondary: string[], status: Work["status"]): Work =>
  ({ id, media_type: "music", title: `Release ${id}`, sort_title: `release ${id}`, on_disk: false, primary_type: primary, secondary_types: secondary, status }) as Work;

describe("the artist's discography", () => {
  it("files a release by its secondary type before its primary one", () => {
    expect(sectionOf(work(1, "Album", ["Compilation", "Live"], "complete"))).toBe("Live");
    expect(sectionOf(work(2, "EP", ["Demo"], "complete"))).toBe("EP");
    expect(sectionOf(work(3, undefined, [], "complete"))).toBe("");
  });

  it("orders the sections and counts what is complete in each", () => {
    const rows = discographyRows([
      work(1, "Single", [], "unreleased"), work(2, "Album", ["Soundtrack"], "complete"), work(3, "Album", [], "complete"), work(4, "Album", [], "incomplete"), work(5, undefined, [], "complete"),
    ]);
    expect(rows.map((row) => (row.work ? row.work.id : `${row.count}/${row.complete}`))).toEqual(["2/1", 3, 4, "1/0", 1, "1/1", 2, "1/1", 5]);
  });
});
