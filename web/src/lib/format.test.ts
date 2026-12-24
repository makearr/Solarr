import { expect, test } from "vitest";

import { formatBytes, formatPlaytime } from "./format";

test("sizes are in binary units, with a decimal only below ten", () => {
  expect([0, -1, 512, 1536 * 1024, 700 * 1024 * 1024, 3 * 1024 ** 5].map(formatBytes)).toEqual(["0 B", "0 B", "512 B", "1.5 MB", "700 MB", "3072 TB"]);
});

test("a playing time is minutes and two digits of seconds", () => {
  expect([0, 59_600, 187_000].map(formatPlaytime)).toEqual(["0:00", "1:00", "3:07"]);
});
