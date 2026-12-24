import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, expect, test, vi } from "vitest";

import { EditCategoryForm } from "./Categories";

const get = vi.fn();
const patch = vi.fn();
vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  api: {
    GET: (...args: unknown[]) => get(...args),
    PATCH: (...args: unknown[]) => patch(...args),
  },
  API_PREFIX: "/api/v1",
}));

const settings = [
  { key: "monitoring.tv_monitor", card: "library", rank: 1, text: "scanMonitor.tv", section: "monitoring", kind: "string", tier: "normal", default: "existing", value: "existing", choices: ["existing", "all", "none"] },
  { key: "access.max_age", card: "library", rank: 2, section: "access", kind: "int", tier: "normal", default: -1, value: -1, min: -1, max: 21, choices: ["-1", "12"] },
  { key: "access.allow_unrated", card: "library", rank: 3, show_when: "access.max_age", section: "access", kind: "bool", tier: "normal", default: false, value: false },
  { key: "search.share", section: "search", kind: "int", tier: "normal", default: 1, value: 1 },
];

const answers: Record<string, unknown> = {
  "/categories/{id}": { id: 7, media_type: "tv", name: "Series", priority_rank: 1, monitor_discovered: "monitored", rating_limit: { allow_unrated: false } },
  "/libraries/{id}/settings": { settings },
};

const onDone = vi.fn();

function mount() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <EditCategoryForm categoryId={7} onDone={onDone} onCancel={() => {}} />
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  onDone.mockReset();
  patch.mockReset();
  get.mockReset();
  get.mockImplementation((path: string) => Promise.resolve({ data: answers[path] ?? [] }));
  patch.mockResolvedValue({ data: {}, response: new Response(null, { status: 200 }) });
});

test("the registry's keys are drawn, and only the changed ones saved after the library", async () => {
  mount();
  const limit = await screen.findByRole("combobox", { name: "Maximum rating" });
  expect(screen.getByRole("combobox", { name: "Monitor series found by a scan" })).toBeTruthy();
  expect(screen.queryByText("Also allow unrated")).toBeNull();
  fireEvent.change(limit, { target: { value: "12" } });
  expect(screen.getAllByText("Also allow unrated").length).toBeGreaterThan(0);
  fireEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(onDone).toHaveBeenCalled());
  expect(patch.mock.calls.map(([path, options]) => [path, options.body])).toEqual([
    ["/categories/{id}", { name: "Series", priority_rank: 1 }],
    ["/libraries/{id}/settings", { values: { "access.max_age": 12 } }],
  ]);
});

test("a refused setting says that the library itself was saved", async () => {
  patch.mockImplementation((path: string) =>
    path === "/categories/{id}"
      ? Promise.resolve({ data: {}, response: new Response(null, { status: 200 }) })
      : Promise.resolve({ error: { detail: "Not that one." }, response: new Response(null, { status: 400 }) }),
  );
  mount();
  fireEvent.change(await screen.findByRole("combobox", { name: "Maximum rating" }), { target: { value: "12" } });
  fireEvent.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("The library was saved, but its settings below were not. Not that one.")).toBeTruthy();
  expect(onDone).not.toHaveBeenCalled();
});
