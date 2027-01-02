import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRootRoute, createRoute, createRouter, RouterProvider } from "@tanstack/react-router";
import { render, waitFor } from "@testing-library/react";
import { describe, expect, test, vi } from "vitest";

import { useRouteView } from "./useRouteView";

vi.mock("@/api/client", () => ({
  api: {
    GET: vi.fn(async () => ({ data: { "list.view.list": JSON.stringify({ state: "failed", sort: "added", dir: "desc" }) }, response: new Response() })),
    PUT: vi.fn(async () => ({ data: undefined, response: new Response() })),
  },
  ok: async (call: Promise<{ data: unknown }>) => (await call).data,
}));

const KEYS = ["state"];

function open(fixedSort: boolean) {
  function Screen() {
    useRouteView(KEYS, { fixedSort });
    return null;
  }
  const root = createRootRoute();
  const route = createRoute({ getParentRoute: () => root, path: "/list", component: Screen, validateSearch: (search: Record<string, unknown>) => search });
  const router = createRouter({ routeTree: root.addChildren([route]), history: createMemoryHistory({ initialEntries: ["/list"] }) });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      {/* eslint-disable-next-line @typescript-eslint/no-explicit-any */}
      <RouterProvider router={router as any} />
    </QueryClientProvider>,
  );
  return router;
}

describe("a list reached without a view of its own", () => {
  test("gets the filters and the order it was left with", async () => {
    const router = open(false);
    await waitFor(() => expect(router.state.location.search).toEqual({ state: "failed", sort: "added", dir: "desc" }));
  });

  test("with a default order of its own gets the filters alone", async () => {
    const router = open(true);
    await waitFor(() => expect(router.state.location.search).toEqual({ state: "failed" }));
  });
});
