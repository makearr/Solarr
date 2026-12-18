import { describe, expect, it } from "vitest";

import { trackLabel } from "./Subtitles";

describe("trackLabel", () => {
  it("names the language, where the track is and its marks", () => {
    expect(trackLabel({ source: "sidecar", language: "de", forced: true, hearing_impaired: false })).toEqual({ text: "DE", marks: ["beside it", "forced"] });
    expect(trackLabel({ source: "embedded", forced: false, hearing_impaired: true })).toEqual({ text: "language unknown", marks: ["in the file", "hearing impaired"] });
  });
});
