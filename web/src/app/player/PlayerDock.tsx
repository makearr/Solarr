import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useQuery } from "@tanstack/react-query";
import { useLocation } from "@tanstack/react-router";
import { Maximize2, PanelBottom, PictureInPicture2, Pause, Play, RectangleHorizontal, SkipBack, SkipForward, Volume2, VolumeX, X } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { Chip } from "@/ui/Chip";

import { useReadingPosition } from "../reader/useReadingPosition";
import { TargetChip } from "../work/TargetChip";
import { fileTagChips } from "../work/workFormat";

import { usePlayer } from "./PlayerContext";
import {
  QUALITIES,
  VOLUME_KEY,
  storedVolume,
  describeSource,
  audioTrackLabel,
  firstRoute,
  formatClock,
  isProduced,
  remuxUrl,
  routeAfterFailure,
  routeForAudioTrack,
  streamUrl,
  subtitleLabel,
  subtitleUrl,
  transcodeUrl,
  type PlaybackRoute,
  type PlayerItem,
  type PlayerMode,
  type Quality,
} from "./playerModel";

type FilePlayback = components["schemas"]["FilePlayback"];

/** The player's surface, kept in the page frame so it survives navigation: a bar under the page, a window in the
 *  lower right corner, or the whole screen. */
export function PlayerDock() {
  const player = usePlayer();
  useDockOnNavigation();
  if (!player.current) return null;
  // Keyed by the launch as well as the file, so playing the same file again (from another place in it, say) starts with a fresh route, position and error.
  return <Dock key={`${player.launch}:${player.current.mediaObjectId}`} item={player.current} />;
}

/** Going to another page while the player fills the screen docks it into the bar and shows the page; never the reverse. */
export function useDockOnNavigation() {
  const player = usePlayer();
  const path = useLocation({ select: (location) => location.pathname });
  const last = useRef(path);
  useEffect(() => {
    if (last.current === path) return;
    last.current = path;
    if (player.mode === "full") player.setMode("bar");
  }, [path, player]);
}

/** The placements of the page frame, and the one inside a work page. */
type Placement = PlayerMode | "inline";

const FRAME: Record<Placement, string> = {
  inline: "flex flex-col overflow-hidden rounded-lg border border-border-subtle bg-surface",
  bar: "shrink-0 flex items-center gap-3 border-t border-border-subtle bg-surface px-3 py-2",
  mini: "fixed z-40 flex flex-col overflow-hidden rounded-lg border border-border-subtle bg-surface shadow-xl",
  cinema: "fixed z-40 flex max-h-[92vh] flex-col overflow-hidden rounded-lg border border-border-subtle bg-surface shadow-2xl",
  full: "fixed inset-0 z-50 flex flex-col bg-black text-white",
};

const VIDEO: Record<Placement, string> = {
  inline: "aspect-video w-full bg-black object-contain",
  bar: "h-14 w-24 shrink-0 rounded bg-black object-contain",
  mini: "aspect-video w-full bg-black object-contain",
  cinema: "aspect-video max-h-[70vh] w-full bg-black object-contain",
  full: "min-h-0 w-full flex-1 bg-black object-contain",
};

function Dock({ item }: { item: PlayerItem }) {
  const player = usePlayer();
  const inlineHost = player.inlineHost;
  const mode: Placement = inlineHost ? "inline" : player.mode;
  const media = useRef<HTMLVideoElement>(null);
  const content = useContentBox();

  const info = useQuery({
    queryKey: ["playback", item.mediaObjectId],
    queryFn: () => ok(api.GET("/files/{mediaObjectId}/playback", { params: { path: { mediaObjectId: item.mediaObjectId } } })),
    retry: false,
    staleTime: 60_000,
  });

  const [chosenRoute, setChosenRoute] = useState<PlaybackRoute | null>(null);
  const [offset, setOffset] = useState(item.startSecond ?? 0);
  const [clock, setClock] = useState(0);
  const [playing, setPlaying] = useState(true);
  const [muted, setMuted] = useState(false);
  const [volume, setVolume] = useState(storedVolume);
  const [failed, setFailed] = useState(false);
  const [quality, setQuality] = useState<Quality>("original");
  const [subtitle, setSubtitle] = useState<number | null>(null);
  // Null plays the file's own first track; another one is a stream made by the server from the same place.
  const [audioTrack, setAudioTrack] = useState<number | null>(null);
  // Where a direct file resumes after a switch back from a converted stream, which restarts it at zero.
  const resumeAt = useRef(item.startSecond ?? 0);
  const place = useReadingPosition(item.mediaObjectId);
  const lastSaved = useRef(0);
  const lastHost = useRef(inlineHost);

  const facts: FilePlayback | undefined = info.data;
  const isVideo = facts?.kind === "video";
  // A lower quality is always a conversion; the original goes the way the file likes.
  const route: PlaybackRoute | null =
    quality !== "original" && isVideo
      ? "transcode"
      : audioTrack !== null && isVideo && facts
        ? (chosenRoute === "transcode" ? "transcode" : routeForAudioTrack(facts))
        : (chosenRoute ?? (facts ? firstRoute(facts) : null));
  const produced = isProduced(route);
  const position = produced ? offset + clock : clock;
  // Moving between the work page's frame and the bar re-creates the video element; it picks up where it was.
  const [seenHost, setSeenHost] = useState(inlineHost);
  if (seenHost !== inlineHost) {
    setSeenHost(inlineHost);
    if (produced) {
      setOffset(position);
      setClock(0);
    }
  }
  useEffect(() => {
    if (lastHost.current === inlineHost) return;
    lastHost.current = inlineHost;
    if (position > 0) resumeAt.current = position;
  }, [inlineHost, position]);
  const elementKey = `${route}-${offset}-${quality}-${audioTrack}`;
  // The element's own duration, kept from its events with the element it came from: a re-keyed element starts unknown.
  const [elementLength, setElementLength] = useState({ elementKey: "", seconds: 0 });
  const length = lengthOf(facts, item, elementLength.elementKey === elementKey ? elementLength.seconds : 0);
  // The place is kept every ten seconds and when playback pauses or ends, so the work page can offer to resume.
  const keepPlace = (second: number, finished: boolean) => {
    if (length > 0) place.save(finished ? "0" : String(Math.floor(second)), finished ? 1 : second / length);
  };

  // React sets `muted` only when the element is created, and the element is re-keyed on every source change.
  const chosenSource = sourceUrl(route, item.mediaObjectId, offset, quality, audioTrack ?? 0);
  useEffect(() => {
    if (!media.current) return;
    media.current.muted = muted;
    media.current.volume = volume;
  }, [muted, volume, chosenSource]);
  const changeVolume = (next: number) => {
    setVolume(next);
    setMuted(next === 0);
    try {
      localStorage.setItem(VOLUME_KEY, String(next));
    } catch {
      // storage unavailable: the volume lasts for this player only
    }
  };

  // Escape leaves the full screen for the bar rather than closing the player.
  useEffect(() => {
    if (mode !== "full") return;
    const onKey = (event: KeyboardEvent) => event.key === "Escape" && player.setMode("bar");
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [mode, player]);

  const seek = (second: number) => {
    if (produced) {
      setOffset(second);
      setClock(0);
    } else if (media.current) {
      media.current.currentTime = second;
    }
  };

  // Every place of a produced stream is a new conversion on the server, so one starts where the handle is let go, not on the way.
  const [dragged, setDragged] = useState<number | null>(null);
  const letGo = () => {
    if (dragged === null) return;
    setDragged(null);
    seek(dragged);
  };

  const chooseQuality = (next: Quality) => {
    resumeAt.current = position;
    setOffset(position);
    setClock(0);
    setFailed(false);
    setQuality(next);
  };

  const chooseAudioTrack = (next: number | null) => {
    resumeAt.current = position;
    setOffset(position);
    setClock(0);
    setFailed(false);
    setAudioTrack(next);
  };

  const failedRoute = () => {
    const other = facts && route ? routeAfterFailure(route, facts) : null;
    if (other) {
      // A file that never began to play still has its start to be resumed at.
      setOffset(Math.max(position, resumeAt.current));
      setClock(0);
      setChosenRoute(other);
    } else {
      setFailed(true);
      setPlaying(false);
    }
  };

  const audioTracks = facts?.audio_tracks ?? [];
  const tracks = facts?.subtitles ?? [];
  const chosenTrack = tracks.find((track) => track.id === subtitle);
  const src = chosenSource;
  const unplayable = info.isError || failed;

  const surface = (
    <section aria-label={t("player.label")} data-region="player" style={floatingStyle(mode, content)} className={`${mode === "bar" || mode === "inline" ? "relative" : ""} ${FRAME[mode]}`}>
      <video
        ref={media}
        key={elementKey}
        src={src}
        autoPlay
        muted={muted}
        playsInline
        className={isVideo ? VIDEO[mode] : "hidden"}
        onTimeUpdate={(event) => {
          setClock(event.currentTarget.currentTime);
          if (event.timeStamp - lastSaved.current > 10_000) {
            lastSaved.current = event.timeStamp;
            keepPlace(produced ? offset + event.currentTarget.currentTime : event.currentTarget.currentTime, false);
          }
        }}
        onPlay={() => setPlaying(true)}
        onPause={(event) => {
          setPlaying(false);
          keepPlace(produced ? offset + event.currentTarget.currentTime : event.currentTarget.currentTime, false);
        }}
        onDurationChange={(event) => {
          const seconds = event.currentTarget.duration;
          setElementLength({ elementKey, seconds: Number.isFinite(seconds) ? seconds : 0 });
        }}
        onLoadedMetadata={(event) => {
          if (route === "direct" && resumeAt.current > 0) event.currentTarget.currentTime = resumeAt.current;
          resumeAt.current = 0;
        }}
        onError={failedRoute}
        onEnded={() => {
          keepPlace(0, true);
          if (player.hasNext) player.next();
        }}
        onClick={() => togglePlay(media.current)}
      >
        {isVideo && chosenTrack && (
          <track key={chosenTrack.id} kind="subtitles" default src={subtitleUrl(item.mediaObjectId, chosenTrack.id, produced ? offset : 0)} srcLang={chosenTrack.language || undefined} label={subtitleLabel(chosenTrack)} />
        )}
      </video>
      {mode !== "bar" && mode !== "inline" && (
        <div className="absolute right-2 top-2 z-10 rounded-md bg-black/60 p-0.5 text-white">
          <Modes mode={mode} onClose={player.close} />
        </div>
      )}
      <div className={mode === "bar" ? "flex min-w-0 flex-1 items-center gap-3" : `flex flex-col gap-2 p-3 ${mode === "full" ? "mt-auto" : ""}`}>
        <div className={mode === "bar" ? "min-w-0 basis-56" : "flex items-start gap-2"}>
          <div className="min-w-0 flex-1">
            <div className="truncate text-sm font-medium">{item.title}</div>
            <div className={`truncate text-xs ${mode === "full" ? "text-white/70" : "text-ink-muted"}`}>
              {[unplayable ? t("player.failed") : item.subtitle, facts ? describeSource(facts) : ""].filter(Boolean).join(" · ")}
              {!unplayable && route === "transcode" && ` · ${t("player.converted")}${quality === "original" ? "" : ` ${quality}`}`}
              {!unplayable && route === "remux" && ` · ${t("player.otherAudio")}`}
            </div>
          </div>
          {mode === "inline" && <Modes mode={mode} onClose={player.close} />}
        </div>
        {mode !== "bar" && (item.file || facts) && (
          <div className="flex flex-wrap items-center gap-1">
            {item.file ? (
              <>
                {fileTagChips(item.file).map((chip) => (
                  <Chip key={chip.text} tone={chip.tone} title={chip.title}>{chip.text}</Chip>
                ))}
                {!item.unsearched && <TargetChip file={item.file} />}
              </>
            ) : (
              facts && describeSource(facts) !== "" && <Chip>{describeSource(facts)}</Chip>
            )}
          </div>
        )}
        <div className="flex items-center gap-1">
          <Button variant="icon" aria-label={t("player.previous")} disabled={!player.hasPrevious} onClick={player.previous}>
            <SkipBack aria-hidden className="size-4" />
          </Button>
          <Button variant="icon" aria-label={playing ? t("player.pause") : t("player.play")} onClick={() => togglePlay(media.current)}>
            {playing ? <Pause aria-hidden className="size-5" /> : <Play aria-hidden className="size-5" />}
          </Button>
          <Button variant="icon" aria-label={t("player.next")} disabled={!player.hasNext} onClick={player.next}>
            <SkipForward aria-hidden className="size-4" />
          </Button>
        </div>
        <div className="flex min-w-0 flex-1 items-center gap-2 text-xs tabular-nums">
          <span>{formatClock(dragged ?? position)}</span>
          <input
            type="range"
            aria-label={t("player.seek")}
            className="min-w-0 flex-1 accent-accent"
            min={0}
            max={length > 0 ? length : 1}
            step={1}
            value={length > 0 ? Math.min(dragged ?? position, length) : 0}
            disabled={length <= 0}
            onChange={(event) => (produced ? setDragged(Number(event.target.value)) : seek(Number(event.target.value)))}
            onPointerUp={letGo}
            onKeyUp={letGo}
            onBlur={letGo}
          />
          <span>{length > 0 ? formatClock(length) : "--:--"}</span>
        </div>
        {isVideo && facts?.transcode_available && (
          <select
            aria-label={t("player.quality")}
            title={t("player.quality")}
            value={quality}
            onChange={(event) => chooseQuality(event.target.value as Quality)}
            className="shrink-0 self-start rounded border border-border-subtle bg-transparent px-1 py-0.5 text-xs"
          >
            {QUALITIES.map((choice) => (
              <option key={choice} value={choice} className="text-black">
                {choice === "original" ? t("player.quality.original") : choice}
              </option>
            ))}
          </select>
        )}
        {isVideo && audioTracks.length > 1 && (
          <select
            aria-label={t("player.audio")}
            title={t("player.audio")}
            value={audioTrack ?? audioTracks.find((track) => track.default)?.id ?? 0}
            onChange={(event) => chooseAudioTrack(Number(event.target.value))}
            className="shrink-0 self-start rounded border border-border-subtle bg-transparent px-1 py-0.5 text-xs"
          >
            {audioTracks.map((track) => (
              <option key={track.id} value={track.id} className="text-black">
                {audioTrackLabel(track)}
              </option>
            ))}
          </select>
        )}
        {isVideo && tracks.length > 0 && (
          <select
            aria-label={t("player.subtitles")}
            title={t("player.subtitles")}
            value={subtitle ?? ""}
            onChange={(event) => setSubtitle(event.target.value === "" ? null : Number(event.target.value))}
            className="shrink-0 self-start rounded border border-border-subtle bg-transparent px-1 py-0.5 text-xs"
          >
            <option value="" className="text-black">{t("player.subtitles")}: {t("player.subtitles.off")}</option>
            {tracks.map((track) => (
              <option key={track.id} value={track.id} className="text-black">
                {subtitleLabel(track)}
              </option>
            ))}
          </select>
        )}
        <div className="flex shrink-0 items-center gap-1">
          <Button variant="icon" aria-label={muted ? t("player.unmute") : t("player.mute")} onClick={() => setMuted(!muted)}>
            {muted ? <VolumeX aria-hidden className="size-4" /> : <Volume2 aria-hidden className="size-4" />}
          </Button>
          <input
            type="range"
            aria-label={t("player.volume")}
            className="w-20 accent-accent"
            min={0}
            max={1}
            step={0.05}
            value={muted ? 0 : volume}
            onChange={(event) => changeVolume(Number(event.target.value))}
          />
        </div>
      </div>
      {mode === "bar" && <Modes mode={mode} onClose={player.close} />}
    </section>
  );
  return inlineHost ? createPortal(surface, inlineHost) : surface;
}

/** The page area beside the sidebar and above the status bar, which the floating modes stay inside. */
function useContentBox(): DOMRect | null {
  const [box, setBox] = useState<DOMRect | null>(null);
  useEffect(() => {
    const area = document.querySelector('[data-region="content"]');
    if (!area) return;
    const measure = () => setBox(area.getBoundingClientRect());
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(area);
    window.addEventListener("resize", measure);
    return () => {
      observer.disconnect();
      window.removeEventListener("resize", measure);
    };
  }, []);
  return box;
}

const FLOAT_GAP = 16;
const CINEMA_MAX_WIDTH = 1024;
const MINI_WIDTH = 576;

/** Mini and cinema sit in the content area's lower right corner; cinema is up to half its width, capped at the library's. */
function floatingStyle(mode: Placement, box: DOMRect | null): React.CSSProperties | undefined {
  if (mode !== "mini" && mode !== "cinema") return undefined;
  const right = box ? window.innerWidth - box.right + FLOAT_GAP : FLOAT_GAP;
  const bottom = box ? window.innerHeight - box.bottom + FLOAT_GAP : FLOAT_GAP;
  const available = (box ? box.width : window.innerWidth) - 2 * FLOAT_GAP;
  const wanted = mode === "mini" ? MINI_WIDTH : Math.min(CINEMA_MAX_WIDTH, (box ? box.width : window.innerWidth) / 2);
  return { right, bottom, width: Math.max(0, Math.min(wanted, available)) };
}

function sourceUrl(route: PlaybackRoute | null, mediaObjectId: number, offset: number, quality: Quality, audioTrack: number): string | undefined {
  switch (route) {
    case null:
      return undefined;
    case "direct":
      return streamUrl(mediaObjectId);
    case "remux":
      return remuxUrl(mediaObjectId, offset, audioTrack);
    default:
      return transcodeUrl(mediaObjectId, offset, quality, audioTrack);
  }
}

function lengthOf(facts: FilePlayback | undefined, item: PlayerItem, elementSeconds: number): number {
  if (facts?.duration_ms) return facts.duration_ms / 1000;
  if (item.durationMs) return item.durationMs / 1000;
  return elementSeconds;
}

function togglePlay(element: HTMLVideoElement | null) {
  if (!element) return;
  if (element.paused) void element.play().catch(() => undefined);
  else element.pause();
}

const MODE_ICONS = { bar: PanelBottom, mini: PictureInPicture2, cinema: RectangleHorizontal, full: Maximize2 } as const;

/** Where the player sits, and closing it. */
function Modes({ mode, onClose }: { mode: Placement; onClose: () => void }) {
  const player = usePlayer();
  return (
    <div className="flex shrink-0 items-center gap-0.5" role="group" aria-label={t("player.placement")}>
      {(["bar", "mini", "cinema", "full"] as const).map((choice) => {
        const Icon = MODE_ICONS[choice];
        return (
          <Button
            key={choice}
            variant="icon"
            aria-pressed={choice === mode}
            aria-label={t(`player.mode.${choice}`)}
            title={t(`player.mode.${choice}`)}
            className={choice === mode ? "text-accent" : ""}
            onClick={() => (mode === "inline" ? player.leaveInline(choice) : player.setMode(choice))}
          >
            <Icon aria-hidden className="size-4" />
          </Button>
        );
      })}
      <Button variant="icon" aria-label={t("player.close")} title={t("player.close")} onClick={onClose}>
        <X aria-hidden className="size-4" />
      </Button>
    </div>
  );
}
