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
  /** Counts launches, so the same file played again is a new playback. */
  launch: number;
  /** The element on the launching work's page the player plays in, while that page shows one and the player was not moved out of it. */
  inlineHost: HTMLElement | null;
  /** A work page registers its player card as the host of the items its own launches queued (`workId`). */
  setInlineHost: (host: HTMLElement | null, workId: number) => void;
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
  const [host, setHost] = useState<{ element: HTMLElement; workId: number } | null>(null);
  const [detached, setDetached] = useState(false);
  const [launch, setLaunch] = useState(0);
  const mode = PLAYER_MODES.includes(storedMode) ? storedMode : "bar";

  const play = useCallback((items: readonly PlayerItem[], start = 0) => {
    setQueue(items);
    setIndex(start);
    setDetached(false);
    setLaunch((at) => at + 1);
  }, []);
  const setInlineHost = useCallback((element: HTMLElement | null, workId: number) => {
    setHost((current) => (element ? { element, workId } : current?.workId === workId ? null : current));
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

  const current = queue[index] ?? null;
  // Inline only while the page hosting the card is the one that launched what plays.
  const inlineHost = !detached && host && current?.workId === host.workId ? host.element : null;
  const value = useMemo<Player>(
    () => ({
      current,
      hasPrevious: index > 0,
      hasNext: index + 1 < queue.length,
      mode,
      play,
      next,
      previous,
      close,
      launch,
      inlineHost,
      setInlineHost,
      leaveInline,
      setMode: setStoredMode,
    }),
    [current, index, queue.length, mode, play, next, previous, close, setStoredMode, inlineHost, launch, setInlineHost, leaveInline],
  );
  return <PlayerContext.Provider value={value}>{children}</PlayerContext.Provider>;
}

export function usePlayer(): Player {
  const player = useContext(PlayerContext);
  if (!player) throw new Error("usePlayer needs a PlayerProvider");
  return player;
}
