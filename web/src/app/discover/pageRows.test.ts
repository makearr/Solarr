import { expect, test } from "vitest";

import { arrangedRows, DEFAULT_ARRANGEMENT, normaliseArrangement, reordered, trimmedFilter, weightParams, withoutOwnRow, withoutRow, withOwnRow, withRow } from "./pageRows";

const available = ["trending", "classics", "upcoming"];

test("an unarranged page shows every row as offered", () => {
  expect(arrangedRows(available, DEFAULT_ARRANGEMENT)).toEqual({ shown: available, hidden: [] });
});

test("the kept order leads, a row new to the page follows, a hidden one stays off", () => {
  expect(arrangedRows([...available, "collections"], { order: ["upcoming", "trending"], hidden: ["classics"], weights: {}, own: [] })).toEqual({
    shown: ["upcoming", "trending", "collections"],
    hidden: ["classics"],
  });
});

test("rows the page cannot offer just now keep their place in what is stored", () => {
  expect(reordered({ order: ["gone", "trending"], hidden: ["also-gone"], weights: {}, own: [] }, ["classics", "trending"])).toEqual({ order: ["classics", "trending", "gone"], hidden: ["also-gone"], weights: {}, own: [] });
});

test("taking a row off and putting it back puts it last", () => {
  const without = withoutRow({ order: ["trending", "classics"], hidden: [], weights: {}, own: [] }, "trending");
  expect(without).toEqual({ order: ["classics"], hidden: ["trending"], weights: {}, own: [] });
  expect(withRow(without, "trending", ["classics", "upcoming"])).toEqual({ order: ["classics", "upcoming", "trending"], hidden: [], weights: {}, own: [] });
});

test("what is not an arrangement reads as none", () => {
  expect(normaliseArrangement(null)).toEqual(DEFAULT_ARRANGEMENT);
  expect(normaliseArrangement({ order: ["a", 2, "a"], hidden: "a" })).toEqual({ order: ["a"], hidden: [], weights: {}, own: [] });
});

test("weights keep whole turns from 0 to 5, and only those that differ from one are asked", () => {
  const { weights } = normaliseArrangement({ weights: { "1": 2, "2": 0, "3": 1, "4": 9, "5": 1.5, x: 2 } });
  expect(weights).toEqual({ "1": 2, "2": 0, "3": 1 });
  expect(weightParams(weights)).toEqual(["1:2", "2:0"]);
  expect(weightParams({ "3": 1 })).toBeUndefined();
});

test("an own row is added last, changed in place and deleted for good", () => {
  const row = { id: "own:1", name: "Gems", category_id: 1, filter: { min_rating: 8 } };
  const added = withOwnRow(DEFAULT_ARRANGEMENT, row, ["trending"]);
  expect(added.order).toEqual(["trending", "own:1"]);
  const renamed = withOwnRow(added, { ...row, name: "Hidden gems" }, ["trending", "own:1"]);
  expect(renamed.own.map((one) => one.name)).toEqual(["Hidden gems"]);
  expect(withoutOwnRow(renamed, "own:1")).toEqual({ ...DEFAULT_ARRANGEMENT, order: ["trending"] });
  expect(normaliseArrangement({ own: [row, { id: "trending", name: "x", category_id: 1, filter: {} }, { id: "own:2" }] }).own).toEqual([row]);
  expect(trimmedFilter({ genre: "", year_from: 0, min_votes: NaN, language: "de" })).toEqual({ language: "de" });
});
