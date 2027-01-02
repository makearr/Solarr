import { expect, test } from "vitest";

import { arrangedRows, DEFAULT_ARRANGEMENT, normaliseArrangement, reordered, weightParams, withoutRow, withRow } from "./pageRows";

const available = ["trending", "classics", "upcoming"];

test("an unarranged page shows every row as offered", () => {
  expect(arrangedRows(available, DEFAULT_ARRANGEMENT)).toEqual({ shown: available, hidden: [] });
});

test("the kept order leads, a row new to the page follows, a hidden one stays off", () => {
  expect(arrangedRows([...available, "collections"], { order: ["upcoming", "trending"], hidden: ["classics"], weights: {} })).toEqual({
    shown: ["upcoming", "trending", "collections"],
    hidden: ["classics"],
  });
});

test("rows the page cannot offer just now keep their place in what is stored", () => {
  expect(reordered({ order: ["gone", "trending"], hidden: ["also-gone"], weights: {} }, ["classics", "trending"])).toEqual({ order: ["classics", "trending", "gone"], hidden: ["also-gone"], weights: {} });
});

test("taking a row off and putting it back puts it last", () => {
  const without = withoutRow({ order: ["trending", "classics"], hidden: [], weights: {} }, "trending");
  expect(without).toEqual({ order: ["classics"], hidden: ["trending"], weights: {} });
  expect(withRow(without, "trending", ["classics", "upcoming"])).toEqual({ order: ["classics", "upcoming", "trending"], hidden: [], weights: {} });
});

test("what is not an arrangement reads as none", () => {
  expect(normaliseArrangement(null)).toEqual(DEFAULT_ARRANGEMENT);
  expect(normaliseArrangement({ order: ["a", 2, "a"], hidden: "a" })).toEqual({ order: ["a"], hidden: [], weights: {} });
});

test("weights keep whole turns from 0 to 5, and only those that differ from one are asked", () => {
  const { weights } = normaliseArrangement({ weights: { "1": 2, "2": 0, "3": 1, "4": 9, "5": 1.5, x: 2 } });
  expect(weights).toEqual({ "1": 2, "2": 0, "3": 1 });
  expect(weightParams(weights)).toEqual(["1:2", "2:0"]);
  expect(weightParams({ "3": 1 })).toBeUndefined();
});
