import { createContext, useCallback, useContext, useMemo, useState, type ReactNode } from "react";

import { usePreference } from "@/lib/usePreference";

import { PLAYER_MODES, type PlayerItem, type PlayerMode } from "./playerModel";

type Player = {
  current: PlayerItem | null;
  hasPrevious: boolean;
  hasNext: boolean;
  mode: PlayerMode;
  /** Starts playing `items` at `start`; the rest queue up behind it. */
  play: (items: readonly PlayerItem[], start?: number) => void;
  next: () => void;
  previous: () => void;
  close: () => void;
  /** The element on a work page the player plays in, while the page shows one and the player was not moved out of it. */
  inlineHost: HTMLElement | null;
  setInlineHost: (host: HTMLElement | null) => void;
  /** Moves the player out of its work page into a placement of the page frame. */
  leaveInline: (mode: PlayerMode) => void;
  setMode: (mode: PlayerMode) => void;
};

const PlayerContext = createContext<Player | null>(null);

/** The one player of the page frame: what is queued, which one plays, and where the player sits (kept per account). */
export function PlayerProvider({ children }: { children: ReactNode }) {
  const [queue, setQueue] = useState<readonly PlayerItem[]>([]);
  const [index, setIndex] = useState(0);
  const [storedMode, setStoredMode] = usePreference<PlayerMode>("player.mode", "bar");
  const [host, setHost] = useState<HTMLElement | null>(null);
  const [detached, setDetached] = useState(false);
  const mode = PLAYER_MODES.includes(storedMode) ? storedMode : "bar";

  const play = useCallback((items: readonly PlayerItem[], start = 0) => {
    setQueue(items);
    setIndex(start);
    setDetached(false);
  }, []);
  const close = useCallback(() => setQueue([]), []);
  const next = useCallback(() => setIndex((at) => (at + 1 < queue.length ? at + 1 : at)), [queue.length]);
  const previous = useCallback(() => setIndex((at) => Math.max(0, at - 1)), []);

  const leaveInline = useCallback(
    (placement: PlayerMode) => {
      setDetached(true);
      setStoredMode(placement);
    },
    [setStoredMode],
  );

  const value = useMemo<Player>(
    () => ({
      current: queue[index] ?? null,
      hasPrevious: index > 0,
      hasNext: index + 1 < queue.length,
      mode,
      play,
      next,
      previous,
      close,
      inlineHost: detached ? null : host,
      setInlineHost: setHost,
      leaveInline,
      setMode: setStoredMode,
    }),
    [queue, index, mode, play, next, previous, close, setStoredMode, host, detached, leaveInline],
  );
  return <PlayerContext.Provider value={value}>{children}</PlayerContext.Provider>;
}

export function usePlayer(): Player {
  const player = useContext(PlayerContext);
  if (!player) throw new Error("usePlayer needs a PlayerProvider");
  return player;
}
