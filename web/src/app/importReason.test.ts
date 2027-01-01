import { describe, expect, test } from "vitest";

import { identifiedUnits, reasonText, reasonTitle, waitingHaveLibraries } from "./importReason";

type Unit = Parameters<typeof identifiedUnits>[0][number];
const unit = (id: number, more: Partial<Unit>) => ({ id, confidence: 1, ...more }) as Unit;

describe("identifiedUnits", () => {
  test("takes units matched to a held item as well as to a candidate, at or above the threshold", () => {
    const units = [
      unit(1, { work_id: 7 }),
      unit(2, { candidates: [{ confidence: 0.9 }] as Unit["candidates"], confidence: 0.9 }),
      unit(3, { work_id: 8, confidence: 0.5 }),
      unit(4, {}),
    ];
    expect(identifiedUnits(units, 0.9).map((one) => one.id)).toEqual([1, 2]);
  });
});

test("a session without a library offers placing all once every waiting unit has one", () => {
  expect(waitingHaveLibraries({ category_id: 3, units_unassigned: 1 })).toBe(true);
  expect(waitingHaveLibraries({})).toBe(true);
  expect(waitingHaveLibraries({ units_unassigned: 1 })).toBe(false);
});

describe("reasonText", () => {
  test("words each rule that refused a unit", () => {
    expect(reasonText('REFUSED|rules|[{"rule":"sample"},{"rule":"no-audio"}]')).toBe("Not placed: a sample, not the full file, no audio track");
    expect(reasonText('REFUSED|rules|[{"rule":"sample","got":"2 min","wanted":"45 min"}]')).toBe("Not placed: too short: 2 min, expected 45 min");
    expect(reasonText('REFUSED|rules|[{"rule":"some_new-rule"}]')).toBe("Not placed: some new rule");
    expect(reasonText("REFUSED|rules|the audio check failed: damaged")).toBe("Not placed: the audio check failed: damaged");
  });

  test("names files left behind, with their whole path in the title", () => {
    const reason = 'LEFT|[{"file":"Show/Subs/2_English.srt","reason":"identical"},{"file":"b.srt","reason":"identical"}]';
    expect(reasonText(reason)).toMatch(/^Left in the source: 2_English\.srt \(.+\), b\.srt \(.+\)$/);
    expect(reasonTitle(reason)).toBe("Show/Subs/2_English.srt\nb.srt");
    expect(reasonTitle("LEARNED")).toBeUndefined();
  });
});
