import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, createRootRoute, createRoute, createRouter, RouterProvider } from "@tanstack/react-router";
import { act, render, waitFor } from "@testing-library/react";
import { expect, test } from "vitest";

import { PlayerProvider, usePlayer } from "./PlayerContext";
import { useDockOnNavigation } from "./PlayerDock";

let player!: ReturnType<typeof usePlayer>;
function Watcher() {
  player = usePlayer();
  useDockOnNavigation();
  return null;
}

function mount() {
  const rootRoute = createRootRoute({ component: Watcher });
  const routes = ["/a", "/b"].map((path) => createRoute({ getParentRoute: () => rootRoute, path, component: () => null }));
  const router = createRouter({ routeTree: rootRoute.addChildren(routes), history: createMemoryHistory({ initialEntries: ["/a"] }) });
  const queryClient = new QueryClient();
  queryClient.setQueryData(["me", "preferences"], {});
  render(
    <QueryClientProvider client={queryClient}>
      <PlayerProvider>
        {/* eslint-disable-next-line @typescript-eslint/no-explicit-any */}
        <RouterProvider router={router as any} />
      </PlayerProvider>
    </QueryClientProvider>,
  );
  return (to: string) => (router as unknown as { navigate: (options: unknown) => Promise<void> }).navigate({ to });
}

test("going to another page while the player is full screen docks it into the bar", async () => {
  const goTo = mount();
  await waitFor(() => expect(player).toBeDefined());
  act(() => player.setMode("full"));
  await waitFor(() => expect(player.mode).toBe("full"));

  await act(async () => {
    await goTo("/b");
  });
  await waitFor(() => expect(player.mode).toBe("bar"));
});

test("a player the person placed in the corner stays there when they navigate", async () => {
  const goTo = mount();
  await waitFor(() => expect(player).toBeDefined());
  act(() => player.setMode("mini"));
  await waitFor(() => expect(player.mode).toBe("mini"));

  await act(async () => {
    await goTo("/b");
  });
  expect(player.mode).toBe("mini");
});
