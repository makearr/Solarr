import { describe, expect, it } from "vitest";
import { sectionName } from "./sectionName";
import type { MediaTypeInfo } from "./useMediaTypes";

const adult = { kinds: [{ key: "scenes", label: "Scenes" }, { key: "movies", label: "Movies" }] } as unknown as MediaTypeInfo;
const books = { kinds: [{ key: "general", label: "General" }] } as unknown as MediaTypeInfo;

describe("sectionName", () => {
  it("adds the kind when the type has several", () => {
    expect(sectionName({ name: "Library", kind: "movies" }, adult)).toBe("Library Movies");
  });
  it("is the name alone for a type with one kind or no kind", () => {
    expect(sectionName({ name: "Library", kind: "general" }, books)).toBe("Library");
    expect(sectionName({ name: "Library" }, adult)).toBe("Library");
    expect(sectionName(undefined, undefined)).toBe("Library");
  });
});
