import { expect, test } from "vitest";

import { DEFAULT_DASHBOARD } from "@/lib/interfacePreferences";

import { add, DEFAULT_LAYOUT, fillRows, fromSections, hide, moveOnto, normaliseLayout, notPlaced, resize, step, type Placed, type WidgetId } from "./layout";

const layout: Placed[] = [
  { widget: "wanted", columns: 3, rows: 2 },
  { widget: "nodes", columns: 3, rows: 5 },
  { widget: "recent", columns: 12, rows: 6 },
];
const ids = (entries: readonly Placed[]) => entries.map((entry) => entry.widget);

test("a stored layout loses unknown and repeated widgets and gets its sizes clamped", () => {
  expect(normaliseLayout([{ widget: "gone", columns: 3, rows: 2 }, { widget: "recent", columns: 40, rows: 1 }, { widget: "recent", columns: 6, rows: 6 }, { widget: "wanted" }, null])).toEqual([
    { widget: "recent", columns: 12, rows: 6 },
    { widget: "wanted", columns: 3, rows: 2 },
  ]);
  expect(normaliseLayout(null)).toEqual(DEFAULT_LAYOUT);
  expect(normaliseLayout([])).toEqual([]);
});

test("move, step, resize, hide and add", () => {
  expect(ids(moveOnto(layout, "recent", "wanted"))).toEqual(["recent", "wanted", "nodes"]);
  expect(ids(moveOnto(layout, "wanted", "recent"))).toEqual(["nodes", "recent", "wanted"]);
  const noNodes = (widget: WidgetId) => widget !== "nodes";
  expect(ids(step(layout, "recent", -1, noNodes))).toEqual(["recent", "wanted", "nodes"]);
  expect(ids(step(layout, "wanted", -1, noNodes))).toEqual(["wanted", "nodes", "recent"]);
  expect(resize(layout, "nodes", 1, 99)[1]).toEqual({ widget: "nodes", columns: 3, rows: 20 });
  expect(ids(hide(layout, "nodes"))).toEqual(["wanted", "recent"]);
  expect(add(layout, "scans")[3]).toEqual({ widget: "scans", columns: 6, rows: 4 });
  expect(add(layout, "nodes")).toEqual(layout);
  expect(notPlaced(layout)).toContain("libraries");
  expect(notPlaced(layout)).not.toContain("nodes");
});

test("an untouched released dashboard is the default", () => {
  expect(fromSections([])).toEqual(DEFAULT_LAYOUT);
});

test("an arranged released dashboard keeps what it hid and its order", () => {
  const stored = DEFAULT_DASHBOARD.map((entry) => ({ ...entry, shown: entry.widget !== "downloads" }));
  const reordered = [stored.find((entry) => entry.widget === "recent")!, ...stored.filter((entry) => entry.widget !== "recent")];
  const result = ids(fromSections(reordered));

  expect(result).not.toContain("downloads");
  // recent was first: it takes the first place one of their sections had.
  expect(result.indexOf("recent")).toBeLessThan(result.indexOf("attention"));
  // Sections that are gallery widgets now stay on the page for someone who kept them.
  expect(result).toContain("libraries");
  expect(result).toContain("scans");
  expect(new Set(result).size).toBe(result.length);
  expect(result.length).toBe(DEFAULT_LAYOUT.length - 1 + 2);
});

test("the default layout fills its rows when a viewer may not see some widgets", () => {
  const hidden: WidgetId[] = ["free_space", "transcoding", "attention"];
  const widths = Object.fromEntries(fillRows(DEFAULT_LAYOUT, (widget) => !hidden.includes(widget)).map((entry) => [entry.widget, entry.columns]));
  expect([widths.libraries_count, widths.available, widths.wanted, widths.downloads, widths.recent]).toEqual([4, 4, 4, 12, 12]);
  expect(fillRows(DEFAULT_LAYOUT, () => true)).toEqual(DEFAULT_LAYOUT);
});

test("the default page has these rows, each filling the grid", () => {
  const rows: Placed[][] = [];
  for (const entry of DEFAULT_LAYOUT) {
    const row = rows.at(-1);
    if (row && row.reduce((sum, placed) => sum + placed.columns, 0) < 12) row.push(entry);
    else rows.push([entry]);
  }
  expect(rows.map(ids)).toEqual([
    ["libraries_count", "available", "wanted", "free_space"],
    ["downloads", "transcoding", "attention"],
    ["recent"],
    ["coming_soon", "suggested"],
    ["requests", "imports", "duplicates"],
    ["nodes", "federation", "storage", "growth"],
  ]);
  for (const row of rows) {
    expect(row.reduce((sum, entry) => sum + entry.columns, 0)).toBe(12);
    expect(new Set(row.map((entry) => entry.rows)).size).toBe(1);
  }
});
