import { expect, test } from "vitest";

import { subjectAspect } from "./ChooseImage";

test("a person's picture is square whatever the caller says, a poster type's cover is a poster", () => {
  expect(subjectAspect("people", "cover")).toBe(1);
  expect(subjectAspect("people", "poster")).toBe(1);
  expect(subjectAspect("works", "poster")).toBe(2 / 3);
  expect(subjectAspect("works", "cover")).toBe(1);
  expect(subjectAspect("organisations", "cover")).toBe(1);
});
