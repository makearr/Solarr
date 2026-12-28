import { expect, it } from "vitest";

import type { components } from "@/api/schema";

import { diskSpace } from "./diskSpace";

let nextId = 1;
const root = (change: Partial<components["schemas"]["RootFolder"]>) => ({ id: nextId++, online: true, total_bytes: 100, free_bytes: 40, ...change }) as components["schemas"]["RootFolder"];

it("counts a shared filesystem once and leaves offline roots out", () => {
  const roots = [root({ filesystem_id: "a" }), root({ filesystem_id: "a" }), root({ filesystem_id: "b", free_bytes: 10 }), root({}), root({}), root({ filesystem_id: "c", online: false })];
  expect(diskSpace(roots)).toEqual({ total: 400, free: 130 });
  expect(diskSpace([])).toEqual({ total: 0, free: 0 });
});

it("counts what is free on a pool once, and what each of its datasets holds", () => {
  const pool = (id: string, used: number, free: number) => root({ filesystem_id: id, volume_id: "net:nas:fs:a", total_bytes: used + free, free_bytes: free });
  expect(diskSpace([pool("a", 10, 40), pool("b", 25, 39), pool("b", 25, 39), root({ filesystem_id: "c", volume_id: "fs:c" })])).toEqual({ total: 39 + 35 + 100, free: 39 + 40 });
});
