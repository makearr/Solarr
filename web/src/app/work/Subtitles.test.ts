import { describe, expect, it } from "vitest";

import { trackLabel } from "./Subtitles";

describe("trackLabel", () => {
  it("names the language, where the track is and its marks", () => {
    expect(trackLabel({ source: "sidecar", language: "de", forced: true, hearing_impaired: false })).toEqual({ text: "DE", marks: ["beside it", "forced"] });
    expect(trackLabel({ source: "embedded", forced: false, hearing_impaired: true })).toEqual({ text: "language unknown", marks: ["in the file", "hearing impaired"] });
  });

  it("says how far a downloaded sidecar was moved, and nothing for an aligned one", () => {
    expect(trackLabel({ source: "sidecar", language: "en", forced: false, hearing_impaired: false, sync_offset_ms: -2500 }).marks).toEqual(["beside it", "moved -2.5 s"]);
    expect(trackLabel({ source: "sidecar", language: "en", forced: false, hearing_impaired: false, sync_offset_ms: 0 }).marks).toEqual(["beside it"]);
  });
});
