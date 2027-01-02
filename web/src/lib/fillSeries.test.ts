import { describe, expect, it } from "vitest";

import { bucketSeconds, fillSeries, holdSeries, sumSeries } from "./fillSeries";

describe("fillSeries", () => {
  it("fills buckets with no measurement with zero, at the start, between points and at the end", () => {
    const filled = fillSeries([{ at: 120, value: 5 }, { at: 300, value: 7 }], 60, 420, 60);
    expect(filled).toEqual([
      { at: 60, value: 0 },
      { at: 120, value: 5 },
      { at: 180, value: 0 },
      { at: 240, value: 0 },
      { at: 300, value: 7 },
      { at: 360, value: 0 },
      { at: 420, value: 0 },
    ]);
  });

  it("leaves a fully measured range as it was", () => {
    const points = [{ at: 0, value: 1 }, { at: 3600, value: 2 }, { at: 7200, value: 3 }];
    expect(fillSeries(points, 0, 7200, 3600)).toEqual(points);
  });

  it("buckets by minute up to two days and by hour beyond", () => {
    expect(bucketSeconds(86400)).toBe(60);
    expect(bucketSeconds(604800)).toBe(3600);
  });
});

describe("holdSeries", () => {
  it("repeats the last value over gaps and up to the end, and starts at the first measurement", () => {
    expect(holdSeries([{ at: 120, value: 5 }, { at: 240, value: 7 }], 360, 60)).toEqual([
      { at: 120, value: 5 },
      { at: 180, value: 5 },
      { at: 240, value: 7 },
      { at: 300, value: 7 },
      { at: 360, value: 7 },
    ]);
    expect(holdSeries([], 360, 60)).toEqual([]);
  });

  it("keeps a measured zero", () => {
    expect(holdSeries([{ at: 60, value: 5 }, { at: 120, value: 0 }], 180, 60).map((point) => point.value)).toEqual([5, 0, 0]);
  });

  it("keeps a sum level while one of its parts was not measured", () => {
    const parts = [[{ at: 60, value: 5 }, { at: 180, value: 5 }], [{ at: 60, value: 2 }, { at: 120, value: 2 }]];
    expect(sumSeries(parts.map((part) => holdSeries(part, 180, 60)), 60).map((point) => point.value)).toEqual([7, 7, 7]);
  });
});
