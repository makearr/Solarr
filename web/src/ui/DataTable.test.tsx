import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRootRoute, createRoute, createRouter, RouterProvider } from "@tanstack/react-router";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { DataTable, sortRows, type DataColumn } from "./DataTable";

interface Row {
  id: number;
  name: string;
  size: number | null;
}

const columns: DataColumn<Row>[] = [
  { key: "name", header: "Name", render: (row) => row.name, sortValue: (row) => row.name },
  { key: "size", header: "Size", render: (row) => String(row.size ?? ""), sortValue: (row) => row.size, align: "right" },
  { key: "note", header: "Note", render: () => "-" },
];
const rows: Row[] = [{ id: 1, name: "b", size: 20 }, { id: 2, name: "a", size: null }, { id: 3, name: "c", size: 5 }];

describe("sortRows", () => {
  it("orders numbers and text both ways and leaves rows without a value last", () => {
    expect(sortRows(rows, columns[1], "asc").map((row) => row.id)).toEqual([3, 1, 2]);
    expect(sortRows(rows, columns[1], "desc").map((row) => row.id)).toEqual([1, 3, 2]);
    expect(sortRows(rows, columns[0], "asc").map((row) => row.id)).toEqual([2, 1, 3]);
    expect(sortRows(rows, columns[2], "asc").map((row) => row.id)).toEqual([1, 2, 3]);
  });
});

function mount() {
  const rootRoute = createRootRoute();
  const route = createRoute({
    getParentRoute: () => rootRoute,
    path: "/",
    component: () => <DataTable name="test" columns={columns} rows={rows} rowKey={(row) => row.id} />,
    validateSearch: (search: Record<string, unknown>) => search,
  });
  const router = createRouter({ routeTree: rootRoute.addChildren([route]), history: createMemoryHistory({ initialEntries: ["/"] }) });
  render(
    <QueryClientProvider client={new QueryClient()}>
      {/* eslint-disable-next-line @typescript-eslint/no-explicit-any */}
      <RouterProvider router={router as any} />
    </QueryClientProvider>,
  );
  return router;
}

const order = () => screen.getAllByRole("row").slice(1).map((row) => row.textContent?.[0]);

describe("DataTable", () => {
  it("sorts by a header click, then descending, then as given, keeping it in the address", async () => {
    const router = mount();
    await waitFor(() => expect(order()).toEqual(["b", "a", "c"]));
    fireEvent.click(screen.getByRole("button", { name: "Name" }));
    await waitFor(() => expect(order()).toEqual(["a", "b", "c"]));
    expect(router.state.location.search).toMatchObject({ sort: "name" });
    fireEvent.click(screen.getByRole("button", { name: /Name/ }));
    await waitFor(() => expect(order()).toEqual(["c", "b", "a"]));
    expect(router.state.location.search).toMatchObject({ sort: "name", dir: "desc" });
    fireEvent.click(screen.getByRole("button", { name: /Name/ }));
    await waitFor(() => expect(order()).toEqual(["b", "a", "c"]));
  });

  it("gives a column without a sort value no sort button", async () => {
    mount();
    await waitFor(() => expect(screen.getByText("Note")).toBeTruthy());
    expect(screen.queryByRole("button", { name: "Note" })).toBeNull();
  });
});
