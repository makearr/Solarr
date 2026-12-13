import { expect, test } from "vitest";

import { fittedCrop } from "./CropImage";

// A 400x800 picture: a share of the height is worth half a share of the width.
const tall = 400 / 800;

test("a portrait crop saved earlier is refitted to a square inside it, same centre", () => {
  expect(fittedCrop({ x: 0.25, y: 0.25, width: 0.5, height: 0.5 }, 1, tall)).toEqual({ x: 0.25, y: 0.375, width: 0.5, height: 0.25 });
});

test("a crop already of the aspect is kept as it is", () => {
  const square = { x: 0.25, y: 0.5, width: 0.5, height: 0.25 };
  expect(fittedCrop(square, 1, tall)).toEqual(square);
});

test("a wide crop saved earlier is narrowed to a square inside it, same centre", () => {
  expect(fittedCrop({ x: 0, y: 0.5, width: 1, height: 0.25 }, 1, tall)).toEqual({ x: 0.25, y: 0.5, width: 0.5, height: 0.25 });
});
