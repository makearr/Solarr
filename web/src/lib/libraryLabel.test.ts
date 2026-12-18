import { describe, expect, it } from "vitest";

import { levelNoun, memberLabel } from "./libraryLabel";

describe("levelNoun", () => {
  it("names a count of one in the singular and every other count as the level", () => {
    expect(levelNoun(1, { label: "Shows", entity: "work" }, undefined)).toBe("show");
    expect(levelNoun(2, { label: "Shows", entity: "work" }, undefined)).toBe("shows");
    expect(levelNoun(1, { label: "Seasons", entity: "work_part" }, undefined)).toBe("season");
    expect(levelNoun(1, { label: "Collections", entity: "franchise" }, undefined)).toBe("collection");
    expect(levelNoun(1, { label: "Series", entity: "work" }, undefined)).toBe("series");
  });
});

describe("memberLabel", () => {
  const info = { key: "adult", work: { one: "Scene", many: "Scenes" }, kinds: [{ key: "scenes", label: "Scenes" }, { key: "movies", label: "Movies" }, { key: "jav", label: "JAV" }] } as never;
  const members = [{ id: 1, name: "L", media_type: "adult", kind: "scenes" }, { id: 2, name: "L", media_type: "adult", kind: "movies" }, { id: 3, name: "L", media_type: "adult", kind: "jav" }];
  it("names each section of one type by its kind", () => {
    expect(members.map((member) => memberLabel(info, member, members))).toEqual(["Scenes", "Movies", "JAV"]);
  });
  it("names a lone member of its type by the type's works", () => {
    expect(memberLabel(info, members[1]!, [members[1]!])).toBe("Scenes");
  });
});
