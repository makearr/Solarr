import { afterEach, expect, it, vi } from "vitest";

import { api } from "@/api/client";
import { addArrFolders } from "./arrFolders";

afterEach(() => vi.restoreAllMocks());

function answering(attach: number) {
  return vi.spyOn(api, "POST").mockImplementation((async (path: string) =>
    path === "/rootfolders"
      ? { data: { id: 4 }, response: new Response(null, { status: 201 }) }
      : { error: "", response: new Response(null, { status: attach }) }) as never);
}

it("names a folder whose attach was not confirmed, and takes a conflict as done", async () => {
  answering(502);
  expect(await addArrFolders(["/m"], 7, true)).toEqual(["/m: added, but not to the library"]);
  vi.restoreAllMocks();
  const post = answering(409);
  expect(await addArrFolders(["/m"], 7, true)).toEqual([]);
  expect(post.mock.calls[0]).toEqual(["/rootfolders", { body: { path: "/m", read_only: true } }]);
});
