import { expect, it } from "vitest";

import { compareAfter, sideOf } from "./PeerCompare";

it("names who has files of a title", () => {
  expect(sideOf({ here: true, there: true })).toBe("both");
  expect(sideOf({ here: true, there: false })).toBe("here");
  expect(sideOf({ here: false, there: true })).toBe("there");
});

it("pages on after the last title's sort name", () => {
  const titles = [{ work_id: 3, title: "The Echo", sort_title: "echo", year: 0, here: true, there: false }];
  expect(compareAfter({ titles, more: true })).toEqual({ title: "echo", id: 3 });
  expect(compareAfter({ titles, more: false })).toBeUndefined();
});
