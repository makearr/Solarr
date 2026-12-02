import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { HashingSwitch } from "./VideoDuplicates";

const get = vi.hoisted(() => vi.fn());

vi.mock("@/api/client", () => ({
  api: { GET: get, PUT: vi.fn() },
  ok: async <T,>(call: Promise<{ data?: T }>) => (await call).data as T,
}));

test("hashing stays switchable and shows checked while previews are on", async () => {
  get.mockImplementation(async (path: string) => ({
    data: path === "/settings/general" ? { video_previews: true } : { enabled: false, parallel_files: 1, frame_bits: 8 },
  }));
  render(
    <QueryClientProvider client={new QueryClient()}>
      <HashingSwitch />
    </QueryClientProvider>,
  );
  const box = (await screen.findAllByRole("checkbox"))[0] as HTMLInputElement;
  await waitFor(() => expect(box.checked).toBe(true));
  expect(box.disabled).toBe(false);
});
