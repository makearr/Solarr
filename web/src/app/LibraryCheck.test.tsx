import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { LibraryCheckBody } from "./LibraryCheck";

const posted = vi.fn();
const work = (id: number, title: string) => ({ work_id: id, title, media_type: "movie", from_category_id: 1, suggestion: { category_id: 2, name: "Other", reason: "" } });

vi.mock("@tanstack/react-router", () => ({ Link: ({ children }: { children: React.ReactNode }) => <a>{children}</a>, useParams: () => ({}) }));
vi.mock("@/lib/useAdministrator", () => ({ useIsAdministrator: () => true }));
vi.mock("@/lib/useMediaTypes", () => ({ useMediaTypes: () => [] }));
// jsdom has no layout, so the virtualiser would draw no row.
vi.mock("@tanstack/react-virtual", () => ({
  useVirtualizer: ({ count }: { count: number }) => ({
    getTotalSize: () => count * 40,
    getVirtualItems: () => Array.from({ length: count }, (_, index) => ({ index, start: index * 40 })),
    measureElement: () => {},
  }),
}));
vi.mock("@/api/client", () => ({
  api: {
    GET: vi.fn(async () => ({ data: { checking: false, checked_at: "2027-01-01T00:00:00Z", missing_kinds: [], misplaced: [work(5, "One"), work(6, "Two")] } })),
    POST: vi.fn(async (_path: string, options: { body: unknown }) => {
      posted(options.body);
      return { data: undefined };
    }),
  },
  ok: async (call: Promise<{ data: unknown }>) => (await call).data,
}));

test("the ticked works are marked as in the right library in one request", async () => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <LibraryCheckBody id={1} />
    </QueryClientProvider>,
  );
  await waitFor(() => screen.getByText("One"));
  await act(async () => void fireEvent.click(screen.getByRole("checkbox", { name: "Select all that belong in Other" })));
  await act(async () => void fireEvent.click(screen.getAllByRole("button", { name: "This is the right library" })[0]!));
  expect(posted).toHaveBeenCalledWith({ work_ids: [5, 6] });
});
