import { describe, expect, it } from "vitest";

import { canMigrate } from "./PeerMigrate";

describe("canMigrate", () => {
  const ready = { libraries: 1, keys: true, apiKey: "a-key", encrypted: true, confirmed: false };

  it("needs a library, and for keys a key and an encrypted or confirmed way", () => {
    expect(canMigrate(ready)).toBe(true);
    expect(canMigrate({ ...ready, libraries: 0 })).toBe(false);
    expect(canMigrate({ ...ready, apiKey: "  " })).toBe(false);
    expect(canMigrate({ ...ready, encrypted: false })).toBe(false);
    expect(canMigrate({ ...ready, encrypted: false, confirmed: true })).toBe(true);
    expect(canMigrate({ ...ready, keys: false, apiKey: "", encrypted: false })).toBe(true);
  });
});
