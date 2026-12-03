import { describe, expect, it } from "vitest";

import { centredCrop, movedCrop, resizedCrop } from "./CropImage";

// Every box keeps the aspect in pixels: width share times the picture's width over height share times its height.
const pixelAspect = (box: { width: number; height: number }, pictureAspect: number) => (box.width * pictureAspect) / box.height;

describe("crop box", () => {
  it("starts as the largest centred box of the aspect", () => {
    const wide = centredCrop(2 / 3, 16 / 9);
    expect(wide.height).toBe(1);
    expect(pixelAspect(wide, 16 / 9)).toBeCloseTo(2 / 3);
    expect(wide.x).toBeCloseTo((1 - wide.width) / 2);
    const tall = centredCrop(1, 2 / 3);
    expect(tall.width).toBe(1);
    expect(pixelAspect(tall, 2 / 3)).toBeCloseTo(1);
    expect(tall.y).toBeCloseTo((1 - tall.height) / 2);
  });

  it("moves with the pointer and never leaves the picture", () => {
    const start = { x: 0.2, y: 0.2, width: 0.4, height: 0.5 };
    expect(movedCrop(start, 0.1, -0.1)).toEqual({ x: 0.30000000000000004, y: 0.1, width: 0.4, height: 0.5 });
    expect(movedCrop(start, 5, 5)).toEqual({ x: 0.6, y: 0.5, width: 0.4, height: 0.5 });
    expect(movedCrop(start, -5, -5)).toEqual({ x: 0, y: 0, width: 0.4, height: 0.5 });
  });

  it("resizes from a corner keeping the opposite one, the aspect and the picture's edges", () => {
    const aspect = 2 / 3;
    const pictureAspect = 1.5;
    const grown = resizedCrop(0.1, 0.1, 0.5, 0.9, aspect, pictureAspect);
    expect(grown.x).toBe(0.1);
    expect(grown.y).toBe(0.1);
    expect(pixelAspect(grown, pictureAspect)).toBeCloseTo(aspect);
    const pulledOut = resizedCrop(0.1, 0.1, 3, 3, aspect, pictureAspect);
    expect(pulledOut.x + pulledOut.width).toBeLessThanOrEqual(1 + 1e-9);
    expect(pulledOut.y + pulledOut.height).toBeLessThanOrEqual(1 + 1e-9);
    expect(pixelAspect(pulledOut, pictureAspect)).toBeCloseTo(aspect);
    const fromTheOtherSide = resizedCrop(0.8, 0.8, 0.3, 0.3, aspect, pictureAspect);
    expect(fromTheOtherSide.x + fromTheOtherSide.width).toBeCloseTo(0.8);
    expect(fromTheOtherSide.y + fromTheOtherSide.height).toBeCloseTo(0.8);
    const tiny = resizedCrop(0.5, 0.5, 0.5, 0.5, aspect, pictureAspect);
    expect(tiny.width).toBeGreaterThanOrEqual(0.1);
  });
});
