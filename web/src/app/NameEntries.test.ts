import { expect, test } from "vitest";

import { allowing, entryProblem } from "./NameEntries";

test("an entry needs a value, and another name needs a type and what it names", () => {
  const empty = { value: "", type: "", name: "", providerId: "" };
  expect(entryProblem("block", empty)).toBe("lists.block.needValue");
  expect(entryProblem("block", { ...empty, value: "3d" })).toBeUndefined();
  expect(entryProblem("alias", { ...empty, value: "Hafen" })).toBe("lists.alias.needType");
  expect(entryProblem("alias", { ...empty, value: "Hafen", type: "movie" })).toBe("lists.alias.needName");
  expect(entryProblem("alias", { ...empty, value: "Hafen", type: "movie", providerId: "tt1" })).toBeUndefined();
});

test("switching a listed entry off repeats what it matches and marks it allowed", () => {
  const listed = { type: "movie", match: "word" as const, value: "3d", name: "3d", category: "version" as const, note: "", source: "s", licence: "MIT", allow: false, lists: ["Solarr"], own_id: 0, off: false };
  expect(allowing(listed)).toEqual({ type: "movie", match: "word", value: "3d", name: "3d", category: "version", note: "", allow: true });
});
