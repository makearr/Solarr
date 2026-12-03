import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { expect, test, vi } from "vitest";

import { PlayerProvider, usePlayer } from "../player/PlayerContext";
import { WorkStart } from "./WorkStart";

vi.mock("@/api/client", () => ({
  api: { GET: vi.fn(async () => ({ data: {} })), PUT: vi.fn() },
  API_PREFIX: "/api/v1",
  ok: async <T,>(call: Promise<{ data?: T }>) => (await call).data as T,
}));
vi.mock("@/lib/useMediaTypes", () => ({ useMediaTypes: () => [{ key: "x", kinds: [{ key: "podcasts", unsearched: true }] }] }));
vi.mock("@/lib/useLibrary", () => ({ useLibrary: () => ({ kind: "podcasts" }) }));
vi.mock("@tanstack/react-router", () => ({ Link: ({ children }: { children: React.ReactNode }) => <a href="/">{children}</a> }));

function Probe() {
  const player = usePlayer();
  return <output data-testid="queued">{String(player.current?.unsearched)}:{String(player.current?.workId)}</output>;
}

// The start button is a launch surface too: an unsearched library's player shows no target chip however it was started.
test("starting from the work's start button marks the queue unsearched and owned by the work", () => {
  const work = { id: 9, title: "Show", media_type: "x", part_count: 0, files: [{ media_object_id: 5, extension: "mp3" }], runtime_ms: 1000 } as never;
  render(
    <QueryClientProvider client={new QueryClient()}>
      <PlayerProvider>
        <WorkStart work={work} categoryId="3" />
        <Probe />
      </PlayerProvider>
    </QueryClientProvider>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Play" }));
  expect(screen.getByTestId("queued").textContent).toBe("true:9");
});
