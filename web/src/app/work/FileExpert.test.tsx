import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { describe, expect, test, vi } from "vitest";

import { ExpertFileInfo, type ExpertFiles } from "./FileExpert";

vi.mock("@tanstack/react-router", () => ({ Link: ({ to, children }: { to: string; children: React.ReactNode }) => <a href={to}>{children}</a> }));

vi.mock("@/api/client", () => ({
  api: {
    GET: vi.fn(async (path: string) =>
      path === "/transcode/summary"
        ? { data: { counts: { done: 0 }, libraries: [{ category_id: 3, name: "Films", kind: "video", enabled: false, counts: {}, savings: {} }] } }
        : { error: { status: 403 } },
    ),
    POST: vi.fn(async () => ({ data: { media_object_id: 9 } })),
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

  test("after it starts, the text carries a real link to the conversions", async () => {
    const lower = { expert: false, categoryId: "3", details: undefined, renames: undefined } as unknown as ExpertFiles;
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ExpertFileInfo mediaObjectId={9} expert={lower} />
      </QueryClientProvider>,
    );
    fireEvent.click(await screen.findByText("Transcode now"));
    // The dialog's own confirm button carries the same label.
    const labelled = await screen.findAllByText("Transcode now");
    fireEvent.click(labelled[labelled.length - 1] as HTMLElement);
    const link = await screen.findByText("Follow it under Manage, Transcode.");
    expect(link.closest("a")?.getAttribute("href")).toBe("/transcoding/files");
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
