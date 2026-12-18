import { describe, expect, it } from "vitest";

import { parseLanguages } from "./SubtitleSettings";

describe("parseLanguages", () => {
  it("reads codes split on commas and spaces, lower-cased, without empty ones", () => {
    expect(parseLanguages("EN, de  fr,,")).toEqual(["en", "de", "fr"]);
    expect(parseLanguages("")).toEqual([]);
  });
});
