import { expect, test } from "vitest";

import { allowing, entryProblem, valueLabel } from "./NameEntries";

test("an entry needs a value, and another name needs a type and what it names", () => {
  const empty = { value: "", type: "", name: "", providerId: "" };
  expect(entryProblem("block", empty)).toBe("lists.block.needValue");
  expect(entryProblem("block", { ...empty, value: "3d" })).toBeUndefined();
  expect(entryProblem("alias", { ...empty, value: "Hafen" })).toBe("lists.alias.needType");
  expect(entryProblem("alias", { ...empty, value: "Hafen", type: "movie" })).toBe("lists.alias.needName");
  expect(entryProblem("alias", { ...empty, value: "Hafen", type: "movie", providerId: "tt1" })).toBeUndefined();
});

test("switching a row off allows every media type it stands for", () => {
  const listed = { type: "movie", types: ["movie", "tv"], match: "word" as const, value: "3d", name: "3d", category: "version" as const, note: "", source: "s", licence: "MIT", allow: false, lists: ["Solarr"], own_ids: [], off: false };
  expect(allowing(listed)).toEqual(["movie", "tv"].map((type) => ({ type, match: "word", value: "3d", name: "3d", category: "version", note: "", allow: true })));
});

test("a claimed source is named, anything else is shown as it is", () => {
  expect(valueLabel("source", "brdisk")).toBe("Whole Blu-ray disc (brdisk)");
  expect(valueLabel("word", "cam")).toBe("cam");
});
