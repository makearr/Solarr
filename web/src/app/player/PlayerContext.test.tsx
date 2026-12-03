import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, render } from "@testing-library/react";
import { expect, test } from "vitest";

import { PlayerProvider, usePlayer } from "./PlayerContext";
import type { PlayerItem } from "./playerModel";

let player!: ReturnType<typeof usePlayer>;
function Capture() {
  player = usePlayer();
  return null;
}

const item = (workId: number | undefined, mediaObjectId = 5): PlayerItem => ({ mediaObjectId, title: "x", workId });

test("a work page hosts the player only for what its own launch queued", () => {
  render(<QueryClientProvider client={new QueryClient()}><PlayerProvider><Capture /></PlayerProvider></QueryClientProvider>);
  const hostOfWork2 = document.createElement("div");
  act(() => player.setInlineHost(hostOfWork2, 2));

  act(() => player.play([item(1)]));
  expect(player.inlineHost, "playback launched by work 1 must not move into work 2's card").toBeNull();

  act(() => player.play([item(2)]));
  expect(player.inlineHost).toBe(hostOfWork2);

  act(() => player.play([item(undefined)]));
  expect(player.inlineHost, "a launch from no work page plays in the page frame").toBeNull();
});

test("a work page that goes away stops hosting", () => {
  render(<QueryClientProvider client={new QueryClient()}><PlayerProvider><Capture /></PlayerProvider></QueryClientProvider>);
  const host = document.createElement("div");
  act(() => player.setInlineHost(host, 3));
  act(() => player.play([item(3)]));
  expect(player.inlineHost).toBe(host);
  act(() => player.setInlineHost(null, 3));
  expect(player.inlineHost).toBeNull();
});

test("playing the same file again is a new launch", () => {
  render(<QueryClientProvider client={new QueryClient()}><PlayerProvider><Capture /></PlayerProvider></QueryClientProvider>);
  act(() => player.play([item(1)]));
  const first = player.launch;
  act(() => player.play([{ ...item(1), startSecond: 125 }]));
  expect(player.launch).toBe(first + 1);
  expect(player.current?.startSecond).toBe(125);
});
