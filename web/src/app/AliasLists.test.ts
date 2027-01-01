import { expect, test } from "vitest";

import { aliasProblems, builtInFirst, startsEnabled, waitsForRead } from "./AliasLists";

test("a list needs a name, a usable source and a dump at most one read a day", () => {
  expect(aliasProblems({ name: "Titles", kind: "url", location: "https://lists.example/a.json", hours: 168 })).toEqual([]);
  expect(aliasProblems({ name: " ", kind: "url", location: "ftp://x", hours: 0 })).toEqual(["aliases.needName", "aliases.needAddress", "aliases.needHours"]);
  expect(aliasProblems({ name: "F", kind: "file", location: "lists/a.csv", hours: 1 })).toEqual(["aliases.needPath"]);
  expect(aliasProblems({ name: "D", kind: "anidb", location: "", hours: 12 })).toEqual(["aliases.needHours"]);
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
