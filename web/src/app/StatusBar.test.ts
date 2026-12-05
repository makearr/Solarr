import { describe, expect, it } from "vitest";

import { conversionLine, lastDownloadOf } from "./StatusBar";

describe("conversionLine", () => {
  it("names the count, the first file's share and its shortened name, and the waiting only when there are some", () => {
    const running = [{ path: "Films/Food Boy and the Lantern Quest (2019).mkv", percent: 41.7, total_seconds: 100 }, { path: "b.mkv", percent: 5, total_seconds: 10 }];
    expect(conversionLine(running, 0)).toBe("Converting 2 · 41% · Food Boy and the Lantern…");
    expect(conversionLine(running, 7)).toBe("Converting 2 · 41% · Food Boy and the Lantern… · 7 waiting");
    expect(conversionLine([{ path: "x.mkv", percent: 0, total_seconds: 0 }], 0)).toBe("Converting 1 · x.mkv");
    expect(conversionLine([], 3)).toBe("");
  });
});

describe("lastDownloadOf", () => {
  it("skips finished conversions and answers null when only those are there", () => {
    const entries = [{ kind: "transcoded", id: 3 }, { kind: "imported", id: 2 }, { kind: "grabbed", id: 1 }];
    expect(lastDownloadOf(entries)).toEqual({ kind: "imported", id: 2 });
    expect(lastDownloadOf([{ kind: "transcoded", id: 3 }])).toBeNull();
  });
});
