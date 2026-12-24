import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, expect, test, vi } from "vitest";

import { LibraryFolders } from "./LibraryFolders";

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

const folder = (id: number, order: number, weight = 1) => ({ id, path: `/media/${id}`, online: true, categories: [{ id: 7, name: "Music", order, weight }] });

function mount(strategy: string, folders = [folder(1, 1), folder(2, 0, 3)]) {
  get.mockImplementation((path: string) =>
    Promise.resolve({
      data:
        path === "/rootfolders"
          ? folders
          : { settings: [{ key: "storage.root_strategy", section: "storage", kind: "string", tier: "normal", default: "most_free_space", value: strategy, choices: ["most_free_space", "fill_order", "weighted"] }] },
    }),
  );
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <QueryClientProvider client={client}>
      <LibraryFolders category={{ id: 7, name: "Music", media_type: "music" } as never} />
    </QueryClientProvider>,
  );
}

beforeEach(() => {
  get.mockReset();
  patch.mockReset();
  patch.mockResolvedValue({ data: {}, response: new Response(null, { status: 204 }) });
});

test("filling in order lists the folders in that order and moves one", async () => {
  mount("fill_order");
  const up = await screen.findByRole("button", { name: "Move /media/1 up" });
  expect((screen.getByRole("button", { name: "Move /media/2 up" }) as HTMLButtonElement).disabled).toBe(true);
  fireEvent.click(up);
  await waitFor(() => expect(patch).toHaveBeenCalledWith("/categories/{id}/rootfolders", { params: { path: { id: 7 } }, body: { folders: [{ root_folder_id: 1, weight: 1 }, { root_folder_id: 2, weight: 3 }] } }));
});

test("a share is saved when the field is left, within its bounds", async () => {
  mount("weighted");
  const share = await screen.findByLabelText("Share of /media/2");
  fireEvent.change(share, { target: { value: "0" } });
  fireEvent.blur(share);
  await waitFor(() => expect(patch).toHaveBeenCalledWith("/categories/{id}/rootfolders", { params: { path: { id: 7 } }, body: { folders: [{ root_folder_id: 2, weight: 1 }, { root_folder_id: 1, weight: 1 }] } }));
});

test("one folder needs no choice", async () => {
  mount("weighted", [folder(1, 0)]);
  await screen.findByText("/media/1");
  expect(screen.queryByText("New items go to")).toBeNull();
});
