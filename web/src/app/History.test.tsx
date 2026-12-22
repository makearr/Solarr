import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { History } from "./History";

const get = vi.fn();
vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  api: { GET: (...args: unknown[]) => get(...args) },
}));
vi.mock("@tanstack/react-router", () => ({ Link: ({ children }: { children: React.ReactNode }) => <a>{children}</a> }));
vi.mock("@/list/useRouteView", () => ({ useRouteView: () => ({}) }));
vi.mock("@/list/useLibraryList", () => ({
  useLibraryList: () => ({
    isLoading: false,
    error: null,
    items: [
      { id: 1, kind: "imported", work_id: 7, work_title: "Harbor", release_title: "Harbor.2001", at: "2026-01-01T00:00:00Z" },
      { id: 2, kind: "grabbed", work_id: 7, release_title: "Harbor.2001", at: "2026-01-01T00:00:00Z" },
    ],
  }),
}));
// The virtual table draws no rows without a layout; the columns are what is under test.
vi.mock("@/list/ListTable", () => ({
  ListTable: ({ list, columns }: { list: { items: { id: number }[] }; columns: { key: string; render: (row: unknown) => React.ReactNode }[] }) => (
    <ul>
      {list.items.map((row) => (
        <li key={row.id}>{columns.find((column) => column.key === "why")?.render(row)}</li>
      ))}
    </ul>
  ),
}));

test("an imported entry answers why, a grab has nothing to answer", async () => {
  get.mockResolvedValue({ data: [] });
  render(
    <QueryClientProvider client={new QueryClient()}>
      <History />
    </QueryClientProvider>,
  );
  const buttons = screen.getAllByRole("button", { name: "Why" });
  expect(buttons).toHaveLength(1);
  fireEvent.click(buttons[0]!);
  expect(await screen.findByText(/No file has replaced another/)).toBeTruthy();
  expect(get).toHaveBeenCalledWith("/works/{id}/import-decisions", { params: { path: { id: 7 } } });
});
