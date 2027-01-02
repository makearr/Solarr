import { describe, expect, it } from "vitest";

import { DEFAULT_LOOK, lookOf, orderOf, withLook } from "./look";

describe("a list's look", () => {
  it("is the built-in one until saved, with the released preference below", () => {
    expect(lookOf(null, "3")).toEqual(DEFAULT_LOOK);
    expect(lookOf(null, "3", { size: "large" })).toEqual({ ...DEFAULT_LOOK, size: "large" });
  });

  it("opens a title on a click until another way is chosen", () => {
    expect(DEFAULT_LOOK.click).toBe("item");
  });

  it("saves one library's own without touching the others", () => {
    const stored = withLook(null, "3", { ...DEFAULT_LOOK, size: "small" }, false);
    expect(stored.libraries).toEqual({ "3": { size: "small" } });
    expect(lookOf(stored, "3").size).toBe("small");
    expect(lookOf(stored, "4").size).toBe("medium");
  });

  it("saves for every library and drops what single ones kept", () => {
    const one = withLook(null, "3", { ...DEFAULT_LOOK, size: "small" }, false);
    const all = withLook(one, "4", { ...DEFAULT_LOOK, view: "list" }, true);
    expect(all).toEqual({ all: { view: "list" } });
    expect(lookOf(all, "3")).toEqual({ ...DEFAULT_LOOK, view: "list" });
  });

  it("keeps a library's default value where the one for every library differs", () => {
    const all = withLook(null, "3", { ...DEFAULT_LOOK, size: "large" }, true);
    const own = withLook(all, "3", DEFAULT_LOOK, false);
    expect(lookOf(own, "3").size).toBe("medium");
    expect(lookOf(own, "4").size).toBe("large");
  });

  it("keeps a default value chosen over the released preference", () => {
    const stored = withLook(null, "3", DEFAULT_LOOK, false, { size: "large" });
    expect(lookOf(stored, "3", { size: "large" }).size).toBe("medium");
  });
});

describe("a list's order", () => {
  const own = { sort: "title", direction: "asc" as const };
  const look = { ...DEFAULT_LOOK, sort: "added", direction: "desc" as const };

  it("is the address's first, then the chosen default, then the list's own", () => {
    expect(orderOf({ sort: "year", direction: "asc" }, look, ["added", "year"], own)).toEqual({ sort: "year", direction: "asc" });
    expect(orderOf({ sort: null, direction: "asc" }, look, ["added"], own)).toEqual({ sort: "added", direction: "desc" });
    expect(orderOf({ sort: null, direction: "asc" }, look, ["year"], own)).toEqual(own);
  });
});
