import { describe, expect, it } from "vitest";

const sources = import.meta.glob<string>(["../**/*.{ts,tsx}", "!../**/*.test.{ts,tsx}"], { query: "?raw", import: "default", eager: true });

// The server refuses a key with a capital letter, and a refused save is silent: the choice is just not kept.
describe("preference keys", () => {
  it("are spelled as the server accepts them", () => {
    const keys = Object.values(sources).flatMap((source) =>
      [...source.matchAll(/usePreference(?:<[^(]*>)?\(\s*["`]([^"`$]+)/g)].map((match) => match[1] ?? ""),
    );
    expect(keys.length).toBeGreaterThan(20);
    expect(keys.filter((key) => !/^[a-z][a-z0-9_.:-]*$/.test(key))).toEqual([]);
  });
});
