import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { describe, expect, test, vi } from "vitest";

import { ExpertFileInfo, type ExpertFiles } from "./FileExpert";

vi.mock("@/api/client", () => ({
  api: {
    GET: vi.fn(async (path: string) =>
      path === "/transcode/summary"
        ? { data: { libraries: [{ category_id: 3, name: "Films", kind: "video", enabled: false, counts: {}, savings: {} }] } }
        : { error: { status: 403 } },
    ),
    POST: vi.fn(),
  },
  ok: async (call: Promise<{ data?: unknown; error?: unknown }>) => {
    const { data, error } = await call;
    if (error) throw error;
    return data;
  },
}));

// Below the expert tier the file's details stay hidden, but an administrator still gets "Transcode now".
describe("Transcode now is offered at every tier", () => {
  test("a library with a video target shows it without the expert details", async () => {
    const lower = { expert: false, categoryId: "3", details: undefined, renames: undefined } as unknown as ExpertFiles;
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ExpertFileInfo mediaObjectId={9} expert={lower} />
      </QueryClientProvider>,
    );
    await waitFor(() => expect(screen.getByText("Transcode now")).toBeTruthy());
    expect(screen.queryByText(/other file/)).toBeNull();
  });

  test("a panel with no expert state at all (the Overview's File panel, a parts list) shows it too", async () => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ExpertFileInfo mediaObjectId={9} categoryId="3" />
      </QueryClientProvider>,
    );
    await waitFor(() => expect(screen.getByText("Transcode now")).toBeTruthy());
  });

  test("a library without a conversion target shows nothing", async () => {
    const other = { expert: false, categoryId: "99", details: undefined, renames: undefined } as unknown as ExpertFiles;
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ExpertFileInfo mediaObjectId={9} expert={other} />
      </QueryClientProvider>,
    );
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.queryByText("Transcode now")).toBeNull();
  });
});
