import { describe, expect, it } from "vitest";

import { applyProgress, RECONCILE_MS, reconcileInterval, type RunningConversion } from "./runningConversions";

const row = (id: number, percent: number): RunningConversion => ({
  media_object_id: id, category_id: 1, library_name: "Films", path: `f${id}.mkv`, kind: "video", engine: "qsv", pass: 1, percent, speed: 2,
  out_seconds: percent, total_seconds: 100, elapsed_seconds: 10, eta_seconds: 20,
});

describe("applyProgress", () => {
  it("adds a new conversion, updates one in place and drops a finished one", () => {
    let held: RunningConversion[] = [];
    held = applyProgress(held, { topic: "library", entity: "transcode_progress:1", kind: "progress", data: row(1, 10) });
    held = applyProgress(held, { topic: "library", entity: "transcode_progress:2", kind: "progress", data: row(2, 50) });
    held = applyProgress(held, { topic: "library", entity: "transcode_progress:1", kind: "progress", data: row(1, 30) });
    expect(held.map((one) => [one.media_object_id, one.percent])).toEqual([[1, 30], [2, 50]]);
    held = applyProgress(held, { topic: "library", entity: "transcode_progress:1", kind: "finished", data: row(1, 99) });
    expect(held.map((one) => one.media_object_id)).toEqual([2]);
  });
});

describe("reconcileInterval", () => {
  it("checks the server only while a conversion is shown", () => {
    expect(reconcileInterval(undefined)).toBe(false);
    expect(reconcileInterval([])).toBe(false);
    expect(reconcileInterval([row(1, 10)])).toBe(RECONCILE_MS);
  });
});
