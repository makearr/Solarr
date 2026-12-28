import { expect, test } from "vitest";

import { arrangeLibraries, moveTo } from "./sidebarLibraries";

const all = [{ id: 1 }, { id: 2 }, { id: 3 }, { id: 4 }];
const ids = (split: { shown: { id: number }[]; more: { id: number }[] }) => [split.shown.map((l) => l.id), split.more.map((l) => l.id)];

test("until the person chooses, every library is pinned in the server's order", () => {
  expect(ids(arrangeLibraries(all, null))).toEqual([[1, 2, 3, 4], []]);
});

test("pinned ones keep their order, the others go under More", () => {
  expect(ids(arrangeLibraries(all, { pinned: [3, 1], unpinned: [2, 4] }))).toEqual([[3, 1], [2, 4]]);
});

test("a library made later is appended as pinned, and one that is gone is ignored", () => {
  expect(ids(arrangeLibraries(all, { pinned: [9, 2], unpinned: [1, 8] }))).toEqual([[2, 3, 4], [1]]);
});

test("the current library shows although it is not pinned", () => {
  expect(ids(arrangeLibraries(all, { pinned: [1], unpinned: [2, 3, 4] }, 3))).toEqual([[1, 3], [2, 4]]);
});
test("a library moves to the place it is dropped on, up or down", () => {
  expect(moveTo([1, 2, 3], 3, 0)).toEqual([3, 1, 2]);
  expect(moveTo([1, 2, 3], 1, 2)).toEqual([2, 3, 1]);
  expect(moveTo([1, 2, 3], 2, 1)).toEqual([1, 2, 3]);
});
