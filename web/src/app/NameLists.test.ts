import { expect, test } from "vitest";

import { builtInText, listProblems, builtInFirst, startsEnabled, waitsForRead } from "./NameLists";

test("a list needs a name, a usable source and a dump at most one read a day", () => {
  expect(listProblems({ name: "Titles", kind: "url", location: "https://lists.example/a.json", hours: 168 })).toEqual([]);
  expect(listProblems({ name: " ", kind: "url", location: "ftp://x", hours: 0 })).toEqual(["lists.needName", "lists.needAddress", "lists.needHours"]);
  expect(listProblems({ name: "F", kind: "file", location: "lists/a.csv", hours: 1 })).toEqual(["lists.needPath"]);
  expect(listProblems({ name: "D", kind: "anidb", location: "", hours: 12 })).toEqual(["lists.needHours"]);
});

test("a published dump starts off until a person turns it on", () => {
  expect([startsEnabled("url", undefined), startsEnabled("file", undefined)]).toEqual([true, true]);
  expect([startsEnabled("imdb", undefined), startsEnabled("anidb", undefined), startsEnabled("imdb", true)]).toEqual([false, false, true]);
});

test("the shipped list stands first", () => {
  expect(builtInFirst([{ kind: "url" }, { kind: "default" }, { kind: "file" }])).toEqual([{ kind: "default" }, { kind: "url" }, { kind: "file" }]);
});

test("a list that is on and neither read nor failed is waited for", () => {
  expect(waitsForRead({ enabled: true, loaded_at: undefined, failure: undefined })).toBe(true);
  expect(waitsForRead({ enabled: false, loaded_at: undefined, failure: undefined })).toBe(false);
  expect(waitsForRead({ enabled: true, loaded_at: "2027-01-01T10:00:00Z", failure: undefined })).toBe(false);
  expect(waitsForRead({ enabled: true, loaded_at: undefined, failure: "unreachable" })).toBe(false);
});

test("the built-in group list says what it costs", () => {
  expect(builtInText("block", "groups")).toBe("lists.block.builtinGroups");
  expect(builtInText("block", "")).toBe("lists.block.builtin");
  expect(builtInText("alias", "")).toBe("lists.alias.builtin");
});
