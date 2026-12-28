import { Link } from "@tanstack/react-router";
import { BookOpen, Music, Play } from "lucide-react";
import { useCallback, useState } from "react";

import { API_PREFIX } from "@/api/client";
import { t } from "@/lib/i18n";
import type { components } from "@/api/schema";
import { useLibrary } from "@/lib/useLibrary";
import { useWorkUnsearched } from "@/lib/useUnsearched";

import { usePlayer } from "../player/PlayerContext";
import { formatClock, isPlayableExtension, isVideoExtension, resumeSecond, type PlayerItem } from "../player/playerModel";
import { pageUrl, readerKindOf } from "../reader/readerModel";
import { useReadingPosition } from "../reader/useReadingPosition";
import { useAllParts } from "./WorkParts";

type Work = components["schemas"]["WorkDetail"];
type PartFile = components["schemas"]["PartFile"];
type Entry = { file: PartFile; title: string; durationMs?: number };

/** The way into a work's own files, right of its cover above the description: video plays in a frame, audio and
 *  ebooks show where the caller stopped, comics show the page they are on; the same engines as the player and reader. */
export function WorkPlayer({ work, categoryId }: { work: Work; categoryId: string | undefined }) {
  const unsearched = useWorkUnsearched(work.media_type, categoryId);
  const { playable, readable } = useWorkEntries(work);
  if (playable.length > 0) return <PlayableStart work={work} entries={playable} unsearched={unsearched} />;
  return readable ? <ReadableStart entry={readable} categoryId={categoryId} /> : null;
}

/** The files of a work one can start from: what plays, and else the first thing to read. */
export function useWorkEntries(work: Work): { playable: Entry[]; readable: Entry | undefined } {
  const { parts } = useAllParts(work.id, undefined, work.part_count > 0);
  const entries: Entry[] = [
    ...(work.files ?? []).map((file) => ({ file, title: work.title, durationMs: work.runtime_ms ?? undefined })),
    ...parts.flatMap((part) => (part.file ? [{ file: part.file, title: part.title || work.title, durationMs: part.runtime_ms ?? undefined }] : [])),
  ];
  return {
    playable: entries.filter((entry) => isPlayableExtension(entry.file.extension)),
    readable: entries.find((entry) => readerKindOf(entry.file.extension) !== null),
  };
}

/** The queue a work's files make, taking up the first where it was left. */
function useStart(work: Work, entries: Entry[], unsearched: boolean) {
  const saved = useReadingPosition(entries[0]!.file.media_object_id).saved;
  const startSecond = resumeSecond(saved);
  const queue: PlayerItem[] = entries.map((entry, index) => ({
    unsearched,
    workId: work.id,
    mediaObjectId: entry.file.media_object_id,
    title: entry.title,
    durationMs: entry.durationMs,
    file: entry.file,
    ...(index === 0 && startSecond > 0 ? { startSecond } : {}),
  }));
  return { saved, startSecond, queue };
}

/** The title head's first button: play what is there, or read it. */
export function WorkStartAction({ work, entries, readable, categoryId }: { work: Work; entries: Entry[]; readable: Entry | undefined; categoryId: string | undefined }) {
  if (entries.length > 0) return <PlayAction work={work} entries={entries} categoryId={categoryId} />;
  return readable ? <ReadAction entry={readable} categoryId={categoryId} /> : null;
}

const FILLED = "inline-flex items-center gap-1.5 rounded-md border border-accent-fill bg-accent-fill px-3 py-1.5 text-sm font-semibold text-accent-ink hover:opacity-90 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent";

function PlayAction({ work, entries, categoryId }: { work: Work; entries: Entry[]; categoryId: string | undefined }) {
  const unsearched = useWorkUnsearched(work.media_type, categoryId);
  const player = usePlayer();
  const { startSecond, queue } = useStart(work, entries, unsearched);
  return (
    <button type="button" className={FILLED} onClick={() => player.play(queue)}>
      <Play aria-hidden className="size-4" />
      {startSecond > 0 ? t("player.resume") : t("player.play")}
    </button>
  );
}

function ReadAction({ entry, categoryId }: { entry: Entry; categoryId: string | undefined }) {
  const kind = useLibrary(categoryId)?.kind;
  const saved = useReadingPosition(entry.file.media_object_id).saved;
  const started = saved !== undefined && saved !== null && saved.progress > 0 && saved.progress < 1;
  return (
    <Link {...readerLink(entry, kind)} className={FILLED}>
      <BookOpen aria-hidden className="size-4" />
      {started ? t("reader.resume") : t("reader.read")}
    </Link>
  );
}

function readerLink(entry: Entry, libraryKind: string | undefined) {
  // Manga and hentai libraries read right to left.
  const rightToLeft = libraryKind === "manga" || libraryKind === "hentai";
  return {
    to: "/read/$mediaObjectId" as const,
    params: { mediaObjectId: String(entry.file.media_object_id) },
    search: { ext: (entry.file.extension ?? "").replace(/^\./, "").toLowerCase(), title: entry.title, ...(rightToLeft ? { rtl: "1" } : {}) },
  };
}

const CARD = "w-full max-w-xl overflow-hidden rounded-lg border border-border-subtle bg-surface";

/** How far through, as a thin bar under a start card. */
function Progress({ fraction }: { fraction: number }) {
  return (
    <div aria-hidden className="h-1 w-full bg-border-subtle">
      <div className="h-full bg-accent" style={{ width: `${Math.round(Math.min(Math.max(fraction, 0), 1) * 100)}%` }} />
    </div>
  );
}

function PlayableStart({ work, entries, unsearched }: { work: Work; entries: Entry[]; unsearched: boolean }) {
  const player = usePlayer();
  const target = entries[0]!;
  const { saved, startSecond, queue } = useStart(work, entries, unsearched);
  const { setInlineHost } = player;
  const hostRef = useCallback((host: HTMLElement | null) => setInlineHost(host, work.id), [setInlineHost, work.id]);
  const playing = player.current !== null && player.inlineHost !== null;
  const video = isVideoExtension(target.file.extension);
  const [noFrame, setNoFrame] = useState(false);
  const fraction = saved && saved.progress < 1 ? saved.progress : 0;
  return (
    <div className="flex flex-col gap-2">
      <div ref={hostRef} className={playing ? "w-full max-w-xl" : "hidden"} data-testid="work-player-host" />
      {!playing && (
        <div className={CARD}>
          <button
            type="button"
            onClick={() => player.play(queue)}
            aria-label={startSecond > 0 ? t("player.resume") : t("player.play")}
            className={`group relative flex w-full items-center justify-center bg-black text-white ${video ? "aspect-video" : "py-6"}`}
          >
            {video && !noFrame && (
              <img src={`${API_PREFIX}/files/${target.file.media_object_id}/preview/frame`} alt="" onError={() => setNoFrame(true)} className="absolute inset-0 size-full object-contain" />
            )}
            {!video && <Music aria-hidden className="absolute left-4 size-5 text-white/60" />}
            <span className="relative flex items-center gap-1.5 rounded-md bg-accent-fill px-3 py-1.5 text-sm text-accent-ink group-hover:opacity-90">
              <Play aria-hidden className="size-4" />
              {startSecond > 0 ? t("player.resumeAt", { time: formatClock(startSecond) }) : t("player.play")}
            </span>
          </button>
          {fraction > 0 && <Progress fraction={fraction} />}
          {entries.length > 1 && <p className="px-3 py-1.5 text-xs text-ink-muted">{t("player.queueOf", { count: entries.length })}</p>}
          {entries.length === 1 && work.runtime_ms ? <p className="px-3 py-1.5 text-xs text-ink-muted">{formatClock(work.runtime_ms / 1000)}</p> : null}
        </div>
      )}
    </div>
  );
}

function ReadableStart({ entry, categoryId }: { entry: Entry; categoryId: string | undefined }) {
  const kind = useLibrary(categoryId)?.kind;
  const saved = useReadingPosition(entry.file.media_object_id).saved;
  const comic = readerKindOf(entry.file.extension) === "comic";
  const page = comic ? Math.max(0, Math.trunc(Number(saved?.position ?? 0)) || 0) : 0;
  const started = saved !== undefined && saved !== null && saved.progress > 0 && saved.progress < 1;
  const [noPage, setNoPage] = useState(false);
  return (
    <Link
      {...readerLink(entry, kind)}
      className={`${CARD} flex items-stretch focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent`}
    >
      {comic && !noPage && (
        <img src={pageUrl(entry.file.media_object_id, page)} alt="" onError={() => setNoPage(true)} className="h-40 w-28 shrink-0 bg-black object-contain" />
      )}
      <span className="flex min-w-0 flex-1 flex-col justify-center gap-2 p-3">
        <span className="inline-flex w-fit items-center gap-1.5 rounded-md bg-accent-fill px-3 py-1.5 text-sm text-accent-ink">
          <BookOpen aria-hidden className="size-4" />
          {started ? t("reader.resume") : t("reader.read")}
        </span>
        {started && <Progress fraction={saved.progress} />}
      </span>
    </Link>
  );
}
