import { expect, test } from "vitest";

import html from "../../index.html?raw";

import { DEFAULT_SCHEME, resolve, SCHEMES } from "./theme";
import { flipped } from "./useTheme";

test("a scheme follows the mode, and the OS under system", () => {
  expect(resolve("light", "lidarr", true).id).toBe("lidarr");
  expect(resolve("dark", "lidarr", false).id).toBe("lidarr-dark");
  expect(resolve("system", "lidarr", true).id).toBe("lidarr-dark");
  expect(resolve("system", "solarr", false).id).toBe("light");
});

test("a scheme with one variant keeps it whatever the mode", () => {
  expect(resolve("light", "nord", false).id).toBe("nord");
  expect(resolve("dark", "nord", true).id).toBe("nord");
});

test("the light/dark switch moves to the opposite of what is showing, whatever the mode says", () => {
  expect([
    flipped("light", "solarr", true),
    flipped("dark", "solarr", false),
    flipped("system", "solarr", true),
    flipped("system", "solarr", false),
  ]).toEqual(["dark", "light", "light", "dark"]);
});

test("a scheme that is gone falls back to the default, and Nord is kept", () => {
  expect([resolve("dark", "jellyfin", true).id, resolve("light", "paper", true).id, resolve("light", "nord", false).id]).toEqual(["dark", "light", "nord"]);
});

test("index.html's copy of the schemes is the same list", () => {
  const block = /const SCHEMES = \{([\s\S]*?)\};/.exec(html)![1]!;
  const copy = [...block.matchAll(/(\w+): \[([^\]]*)\]/g)].map(([, id, pair]) => [id, pair!.split(",").map((part) => (part.trim() === "null" ? undefined : part.trim().replaceAll('"', "")))]);
  expect(copy).toEqual(SCHEMES.map((scheme) => [scheme.id, [scheme.light, scheme.dark]]));
  expect(/\|\| SCHEMES\.(\w+);/.exec(html)![1]).toBe(DEFAULT_SCHEME);
});
