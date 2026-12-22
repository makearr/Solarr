import { expect, test } from "vitest";

import { allPages } from "./pages";

test("allPages follows the cursor to the last page", async () => {
  const asked: (string | undefined)[] = [];
  const pages = await allPages(async (cursor) => {
    asked.push(cursor);
    return { rows: [asked.length], next_cursor: asked.length < 3 ? `c${asked.length}` : undefined };
  });
  expect(asked).toEqual([undefined, "c1", "c2"]);
  expect(pages.flatMap((page) => page.rows)).toEqual([1, 2, 3]);
});
