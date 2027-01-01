import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { Findings } from "./Findings";

const toast = vi.fn();
let report = { finished: true, lost: true, done: 1, asked: 0, kept: [] as never[] };
let previewed = [{ check: "audio_corrupt", count: 2 }];
vi.mock("@/lib/toast", () => ({ showToast: (input: unknown) => toast(input) }));
vi.mock("@/lib/useAdministrator", () => ({ useIsAdministrator: () => true }));
vi.mock("@tanstack/react-router", () => ({
  Link: ({ children }: { children: React.ReactNode }) => <a>{children}</a>,
  useNavigate: () => vi.fn(),
  useSearch: () => ({}),
}));
vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  api: {
    GET: (path: string) => {
      if (path === "/library/findings/summary") {
        return Promise.resolve({ data: { checks: [{ key: "audio_corrupt", nature: "safe", open: 2 }] } });
      }
      if (path === "/library/findings/runs/{batchId}") {
        return Promise.resolve({ data: report });
      }
      return Promise.resolve({ data: { items: [] } });
    },
    POST: (_path: string, options: { body: { preview?: boolean } }) =>
      Promise.resolve({ data: options.body.preview ? { total: 2, checks: previewed } : { batch_id: "b1" } }),
  },
}));

async function fixAllSafe() {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <Findings />
    </QueryClientProvider>,
  );
  const fixAll = await screen.findByRole("button", { name: "Fix all safe" });
  await waitFor(() => expect(fixAll).toHaveProperty("disabled", false));
  fireEvent.click(fixAll);
  const confirm = await screen.findByRole("button", { name: "Fix and recycle" });
  await waitFor(() => expect(confirm).toHaveProperty("disabled", false));
  fireEvent.click(confirm);
}

// A restart loses the run's report; the page must say so instead of claiming the run finished as asked.
test("a run whose report was lost says so", async () => {
  await fixAllSafe();
  await waitFor(() => expect(toast).toHaveBeenCalledWith(expect.objectContaining({ message: expect.stringContaining("restarted") })));
});

test("a run that only asked the providers says so instead of claiming it fixed nothing", async () => {
  cleanup();
  toast.mockClear();
  report = { finished: true, lost: false, done: 0, asked: 3, kept: [] };
  await fixAllSafe();
  await waitFor(() => expect(toast).toHaveBeenCalledWith(expect.objectContaining({ message: "Asked again: 3." })));
});

test("accepting changes says nothing of recycling, and a mixed choice lists both kinds", async () => {
  cleanup();
  for (const [checks, button, lines] of [
    [[{ check: "title_changed", count: 1 }, { check: "parts_lost", count: 1 }], "Accept", ["taken over", "taken over"]],
    [[{ check: "work_switched", count: 1 }, { check: "audio_corrupt", count: 1 }], "Fix and recycle", ["taken over", "recycled"]],
  ] as const) {
    previewed = [...checks];
    render(
      <QueryClientProvider client={new QueryClient()}>
        <Findings />
      </QueryClientProvider>,
    );
    const fixAll = await screen.findByRole("button", { name: "Fix all safe" });
    await waitFor(() => expect(fixAll).toHaveProperty("disabled", false));
    fireEvent.click(fixAll);
    await screen.findByRole("button", { name: button });
    const listed = screen.getByRole("list", {}).textContent ?? "";
    for (const line of lines) expect(listed).toContain(line);
    if (button === "Accept") expect(screen.queryByText(/go to the recycle bin/)).toBeNull();
    cleanup();
  }
});
