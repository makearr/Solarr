import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { FuzzySearchCard } from "./FuzzySearchCard";

const patch = vi.fn();
vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  api: {
    GET: () => Promise.resolve({ data: { settings: [{ key: "search.fuzzy", section: "search", kind: "boolean", tier: "normal", default: true, value: true }] } }),
    PATCH: (...args: unknown[]) => patch(...args),
  },
  API_PREFIX: "/api/v1",
}));

test("the fuzzy search is switched off for one library and stays off", async () => {
  patch.mockResolvedValue({ data: { settings: [{ key: "search.fuzzy", section: "search", kind: "boolean", tier: "normal", default: true, value: false }] }, response: new Response(null, { status: 200 }) });
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <FuzzySearchCard libraries={[{ category_id: 7, name: "Films" }]} />
    </QueryClientProvider>,
  );
  const box = (await screen.findByLabelText("Films")) as HTMLInputElement;
  expect(box.checked).toBe(true);
  fireEvent.click(box);
  await waitFor(() => expect(patch).toHaveBeenCalledWith("/libraries/{id}/settings", { params: { path: { id: 7 } }, body: { values: { "search.fuzzy": false } } }));
  await waitFor(() => expect(box.checked).toBe(false));
});
