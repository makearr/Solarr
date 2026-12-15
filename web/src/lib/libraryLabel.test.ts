import { describe, expect, it } from "vitest";

import { levelNoun } from "./libraryLabel";

describe("levelNoun", () => {
  it("names a count of one in the singular and every other count as the level", () => {
    expect(levelNoun(1, { label: "Shows", entity: "work" }, undefined)).toBe("show");
    expect(levelNoun(2, { label: "Shows", entity: "work" }, undefined)).toBe("shows");
    expect(levelNoun(1, { label: "Seasons", entity: "work_part" }, undefined)).toBe("season");
    expect(levelNoun(1, { label: "Collections", entity: "franchise" }, undefined)).toBe("collection");
    expect(levelNoun(1, { label: "Series", entity: "work" }, undefined)).toBe("series");
  });
});
