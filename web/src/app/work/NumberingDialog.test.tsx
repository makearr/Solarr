import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { NumberingDialog } from "./NumberingDialog";

const post = vi.fn();
vi.mock("@tanstack/react-router", () => ({ Link: (props: { children: unknown }) => <a>{props.children as never}</a> }));
vi.mock("@/api/client", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/api/client")>()),
  api: {
    GET: () => Promise.resolve({ data: { current: "aired", choices: [{ key: "aired", label: "Aired" }, { key: "dvd", label: "DVD" }] }, response: new Response(null, { status: 200 }) }),
    POST: (...args: unknown[]) => post(...args),
  },
  API_PREFIX: "/api/v1",
}));

const move = { media_object_id: 1, source_rel_path: "Show/S01E01.mkv", dest_rel_path: "Show/S01E02.mkv", companions: [] };
const plan = {
  moves: [], set_aside: [], unmatched: [], doubtful: [], blocked: [], unchanged: 1, new: 0, rename_off: false,
  renames: { roots: [{ root_folder_id: 1, plan: { moves: [move], refused: [] } }] },
};

async function previewed() {
  post.mockReset();
  post.mockImplementation(() => Promise.resolve({ data: plan, response: new Response(null, { status: 200 }) }));
  render(
    <QueryClientProvider client={new QueryClient()}>
      <NumberingDialog workId={5} title="Show" onClose={() => {}} />
    </QueryClientProvider>,
  );
  fireEvent.change(await screen.findByLabelText("Number the episodes by"), { target: { value: "dvd" } });
  fireEvent.click(screen.getByRole("button", { name: "Preview" }));
  await screen.findByRole("button", { name: "Apply" });
}

const sent = (keep: boolean) => ["/works/{id}/numbering", { params: { path: { id: 5 } }, body: { basis: "dvd", preview: false, keep_files: keep } }];

test("the preview names the files renamed with the change, and applying renames them in the same step", async () => {
  await previewed();
  expect(screen.getByText("Show/S01E02.mkv")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Apply" }));
  await waitFor(() => expect(post).toHaveBeenLastCalledWith(...sent(false)));
});

test("the files can be left as they are", async () => {
  await previewed();
  fireEvent.click(screen.getByRole("checkbox"));
  expect(screen.queryByText("Show/S01E02.mkv")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Apply" }));
  await waitFor(() => expect(post).toHaveBeenLastCalledWith(...sent(true)));
});
