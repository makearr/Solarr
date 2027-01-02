import { expect, test } from "vitest";

import { arrangedRows, DEFAULT_ARRANGEMENT, normaliseArrangement, reordered, withoutRow, withRow } from "./pageRows";

const available = ["trending", "classics", "upcoming"];

test("an unarranged page shows every row as offered", () => {
  expect(arrangedRows(available, DEFAULT_ARRANGEMENT)).toEqual({ shown: available, hidden: [] });
});

test("the kept order leads, a row new to the page follows, a hidden one stays off", () => {
  expect(arrangedRows([...available, "collections"], { order: ["upcoming", "trending"], hidden: ["classics"] })).toEqual({
    shown: ["upcoming", "trending", "collections"],
    hidden: ["classics"],
  });
});

test("rows the page cannot offer just now keep their place in what is stored", () => {
  expect(reordered({ order: ["gone", "trending"], hidden: ["also-gone"] }, ["classics", "trending"])).toEqual({ order: ["classics", "trending", "gone"], hidden: ["also-gone"] });
});

test("taking a row off and putting it back puts it last", () => {
  const without = withoutRow({ order: ["trending", "classics"], hidden: [] }, "trending");
  expect(without).toEqual({ order: ["classics"], hidden: ["trending"] });
  expect(withRow(without, "trending", ["classics", "upcoming"])).toEqual({ order: ["classics", "upcoming", "trending"], hidden: [] });
});

test("what is not an arrangement reads as none", () => {
  expect(normaliseArrangement(null)).toEqual(DEFAULT_ARRANGEMENT);
  expect(normaliseArrangement({ order: ["a", 2, "a"], hidden: "a" })).toEqual({ order: ["a"], hidden: [] });
});
