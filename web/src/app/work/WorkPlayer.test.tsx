import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { PlayerProvider, usePlayer } from "../player/PlayerContext";
import { WorkPlayer } from "./WorkPlayer";

const get = vi.hoisted(() => vi.fn());

vi.mock("@/api/client", () => ({
  api: { GET: get, PUT: vi.fn() },
  API_PREFIX: "/api/v1",
  ok: async <T,>(call: Promise<{ data?: T }>) => (await call).data as T,
}));
vi.mock("@/lib/useMediaTypes", () => ({ useMediaTypes: () => [{ key: "x", kinds: [{ key: "comics", unsearched: true }] }] }));
vi.mock("@/lib/useLibrary", () => ({ useLibrary: () => ({ kind: "comics" }) }));
vi.mock("@tanstack/react-router", () => ({
  Link: ({ to, params, children }: { to: string; params: Record<string, string>; children: React.ReactNode }) => (
    <a href={to.replace("$mediaObjectId", params.mediaObjectId ?? "")}>{children}</a>
  ),
}));

const file = (id: number, extension: string) => ({ media_object_id: id, extension }) as never;
const work = (extension: string) => ({ id: 1, title: "Example Work", media_type: "x", part_count: 0, files: [file(5, extension)], runtime_ms: 600000 }) as never;

function Probe() {
  const player = usePlayer();
  return <output data-testid="queued">{player.current?.mediaObjectId ?? "none"}:{player.current?.startSecond ?? 0}:{String(player.current?.unsearched)}</output>;
}

function show(extension: string, position: { position: string; progress: number } | null) {
  get.mockImplementation(async (path: string) =>
    path === "/files/{mediaObjectId}/reading-position"
      ? position ? { data: position, response: { status: 200 } } : { data: undefined, response: { status: 404 } }
      : { data: {} },
  );
  render(
    <QueryClientProvider client={new QueryClient()}>
      <PlayerProvider>
        <WorkPlayer work={work(extension)} categoryId="3" />
        <Probe />
      </PlayerProvider>
    </QueryClientProvider>,
  );
}

test("a video with a saved place offers Resume at that time and starts the player there", async () => {
  show("mkv", { position: "125", progress: 0.2 });
  fireEvent.click(await screen.findByRole("button", { name: "Resume" }));
  expect(screen.getByTestId("queued").textContent).toBe("5:125:true");
});

test("a comic shows the page it is on and resumes reading", async () => {
  show("cbz", { position: "7", progress: 0.4 });
  expect((await screen.findByText("Resume reading")).closest("a")?.getAttribute("href")).toBe("/read/5");
  await waitFor(() => expect(document.querySelector("img")?.getAttribute("src")).toBe("/api/v1/files/5/pages/7"));
});

test("a file nothing opens shows nothing", () => {
  show("nfo", null);
  expect(document.querySelector("a,button")).toBeNull();
});
