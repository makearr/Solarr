import { describe, expect, it } from "vitest";

import { pendingDefaults } from "./recommendedDefaults";

describe("pendingDefaults", () => {
  it("lists only switches the library has and that differ", () => {
    const settings = [{ key: "audio.checks", value: true }, { key: "audio.gate_silence", value: false }, { key: "files.media_server_files", value: false }];
    expect(pendingDefaults(settings, "on").map((one) => one.key)).toEqual(["audio.gate_silence"]);
  });

  it("offers lyrics only where the type has them, and never ticks the switch that rewrites tags", () => {
    expect(pendingDefaults([], undefined)).toEqual([]);
    expect(pendingDefaults([], "off").map((one) => one.key)).toEqual(["lyrics"]);
    expect(pendingDefaults([{ key: "tagging.write_metadata_to_tags", value: false }], "on")).toEqual([
      { key: "tagging.write_metadata_to_tags", value: true, ticked: false },
    ]);
  });
});
