import { describe, expect, it } from "vitest";

import { cropAspect, tileShape } from "./imageKinds";

describe("image kinds", () => {
  it("crops a picture only in the shape it is shown in, and a logo or disc not at all", () => {
    expect(cropAspect("logo", 1)).toBeNull();
    expect(cropAspect("disc", 1)).toBeNull();
    expect(cropAspect("backdrop", 1)).toBeCloseTo(16 / 9);
    expect(cropAspect("banner", 1)).toBeCloseTo(1000 / 185);
    expect(cropAspect("portrait", 1)).toBeCloseTo(2 / 3);
    expect(cropAspect(undefined, 1)).toBe(1);
    expect(cropAspect(undefined, 2 / 3)).toBeCloseTo(2 / 3);
  });

  it("shows each kind in its own shape, a logo whole", () => {
    expect(tileShape("logo", 1)).toContain("object-contain");
    expect(tileShape("banner", 1)).toContain("1000/185");
    expect(tileShape("backdrop", 2 / 3)).toContain("aspect-video");
    expect(tileShape(undefined, 1)).toContain("aspect-square");
  });
});
