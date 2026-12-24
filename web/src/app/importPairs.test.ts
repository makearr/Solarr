import { describe, expect, it } from "vitest";

import { assign, assignmentsOf, lengthsDiffer, pairsOf } from "./importPairs";

describe("pairing files with tracks", () => {
  const files = [{ rel_path: "a", disc: 1, track: 1 }, { rel_path: "b", disc: 1, track: 2 }, { rel_path: "c", disc: 0, track: 0 }];

  it("starts from what was proposed and leaves the rest unpaired", () => {
    expect(assignmentsOf(files)).toEqual({ a: "1:1", b: "1:2" });
  });

  it("swaps two paired files, and takes a track from another for an unpaired one", () => {
    expect(assign(assignmentsOf(files), "a", "1:2")).toEqual({ a: "1:2", b: "1:1" });
    expect(assign(assignmentsOf(files), "c", "1:2")).toEqual({ a: "1:1", c: "1:2" });
    expect(assign(assignmentsOf(files), "a", "")).toEqual({ b: "1:2" });
    expect(pairsOf({ c: "2:7" })).toEqual([{ rel_path: "c", disc: 2, track: 7 }]);
  });

  it("marks a length further off than pressings differ", () => {
    expect(lengthsDiffer(200_000, 210_000)).toBe(false);
    expect(lengthsDiffer(200_000, 210_001)).toBe(true);
    expect(lengthsDiffer(0, 210_000)).toBe(false);
  });
});
