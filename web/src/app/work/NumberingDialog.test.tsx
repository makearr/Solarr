import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { NumberingDialog } from "./NumberingDialog";

const post = vi.fn();
vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  api: {
    GET: () => Promise.resolve({ data: { current: "aired", choices: [{ key: "aired", label: "Aired" }, { key: "dvd", label: "DVD" }] }, response: new Response(null, { status: 200 }) }),
    POST: (...args: unknown[]) => post(...args),
  },
  API_PREFIX: "/api/v1",
}));

test("after applying, the rename of the same work is previewed in the dialog", async () => {
  post.mockImplementation((path: string) =>
    Promise.resolve({
      data: path === "/works/{id}/numbering" ? { moves: [], set_aside: [], unmatched: [], doubtful: [], blocked: [], unchanged: 1, new: 0 } : { roots: [] },
      response: new Response(null, { status: 200 }),
    }),
  );
  render(
    <QueryClientProvider client={new QueryClient()}>
      <NumberingDialog workId={5} categoryId={7} title="Show" onClose={() => {}} />
    </QueryClientProvider>,
  );
  fireEvent.change(await screen.findByLabelText("Number the episodes by"), { target: { value: "dvd" } });
  fireEvent.click(screen.getByRole("button", { name: "Preview" }));
  fireEvent.click(await screen.findByRole("button", { name: "Apply" }));
  await waitFor(() => expect(post).toHaveBeenLastCalledWith("/categories/{id}/rename", { params: { path: { id: 7 } }, body: { preview: true, work_id: 5 } }));
});
