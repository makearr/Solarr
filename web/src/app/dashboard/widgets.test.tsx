import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";

import { Grid } from "./Grid";
import { disks } from "./disks";
import { visibleWidgets, type Widget } from "./widgets";

afterEach(cleanup);

test("role, level and switched-off features decide which widgets there are", () => {
  const member = [...visibleWidgets({ tier: "expert", administrator: false }, new Set()).keys()];
  expect(member).toEqual(["libraries_count", "available", "wanted", "downloads", "recent", "coming_soon", "suggested", "libraries", "scans", "clock", "month_calendar", "history", "subtitles", "on_this_day"]);
  const normal = visibleWidgets({ tier: "normal", administrator: true }, new Set(["coming_soon"]));
  expect(normal.has("storage")).toBe(false);
  expect(normal.has("nodes")).toBe(true);
  expect(normal.has("coming_soon")).toBe(false);
});

test("one failing widget leaves the others standing", () => {
  vi.spyOn(console, "error").mockImplementation(() => {});
  const broken: Widget = { id: "wanted", title: "dashboard.w.wanted", Body: () => { throw new Error("boom"); } };
  const fine: Widget = { id: "nodes", title: "dashboard.w.nodes", Body: () => <p>still here</p> };
  render(
    <QueryClientProvider client={new QueryClient()}>
      <Grid layout={[{ widget: "wanted", columns: 3, rows: 2 }, { widget: "nodes", columns: 3, rows: 5 }]} widgets={new Map([["wanted", broken], ["nodes", fine]])} editing={false} onChange={() => {}} />
    </QueryClientProvider>,
  );
  expect(screen.getByText("still here")).toBeTruthy();
});

test("folders on one filesystem are one disk, counted once; without an id each stands alone", () => {
  const folder = (id: number, filesystem: string | undefined, free: number, online = true) => ({ id, path: `/m/${id}`, online, filesystem_id: filesystem, total_bytes: 100, free_bytes: free });
  expect(disks([folder(1, "dev:1", 40, false), folder(2, "dev:1", 30), folder(3, undefined, 10), folder(4, undefined, 10)]).map((disk) => [disk.folders.map((entry) => entry.id), disk.free, disk.total])).toEqual([
    [[1, 2], 30, 100],
    [[3], 10, 100],
    [[4], 10, 100],
  ]);
});
