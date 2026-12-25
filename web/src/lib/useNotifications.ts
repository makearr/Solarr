import { useCallback, useEffect, useRef, useState } from "react";

import type { components } from "@/api/schema";
import { t, type MessageKey } from "@/lib/i18n";
import { subscribe, type Connection } from "./eventStream";

export type { Connection };

export interface Notification {
  readonly id: number;
  readonly topic: string;
  readonly entity: string;
  readonly kind: string;
  readonly at: string;
  /** Download history events carry what was grabbed, imported or failed; import progress its counts. */
  readonly data?: {
    readonly release_title?: string;
    readonly album?: string;
    readonly artist?: string;
    readonly detail?: string;
    readonly phase?: string;
    readonly current_unit?: string;
    readonly units_total?: number;
    readonly units_committed?: number;
    readonly units_waiting?: number;
    readonly units_queued?: number;
    readonly units_failed?: number;
  };
}

const DOWNLOAD_VERBS: Record<string, string> = {
  "download.grabbed": t("useNotifications.grabbed"),
  "download.imported": t("useNotifications.imported"),
  "download.failed": t("useNotifications.downloadFailed"),
  "download.removed": t("useNotifications.removedFromTheQueue"),
  "download.transcoded": t("useNotifications.converted"),
};

/** How much scrollback the bar keeps. Enough to answer "what just happened",
 *  far short of being a history view -- that is what the event log is for. */
const SCROLLBACK = 50;

const CLIENT_ERROR = "client.error";

const clientErrorListeners = new Set<(event: Notification) => void>();
let clientErrorId = 0;

/** A failure only this tab knows about, shown in the bar like a server event. Ids are negative: the server's are not. */
export function pushClientError(text: string) {
  const event: Notification = {
    id: --clientErrorId, topic: "client", entity: "client", kind: CLIENT_ERROR, at: new Date().toISOString(), data: { detail: text },
  };
  for (const listener of clientErrorListeners) listener(event);
}

/** What a problem body says to a person: its detail, else its title. */
export function problemText(error: unknown): string {
  const problem = error as { detail?: unknown; title?: unknown; type?: unknown } | null | undefined;
  if (problem?.type === "safe-mode") return t("safeMode.refused");
  if (problem?.type === "spoken-word") return t("problem.spokenWord");
  const transcode: Record<string, MessageKey | undefined> = {
    "transcode-read-only": "transcode.now.readOnly",
    "transcode-safe-mode": "transcode.now.safeMode",
    "transcode-file-missing": "transcode.now.missing",
    "transcode-linked-copies": "transcode.now.linked",
  };
  const known = typeof problem?.type === "string" ? transcode[problem.type] : undefined;
  if (known) return t(known);
  if (problem?.type === "transcode-held") return t("transcode.now.held", { reason: typeof problem.detail === "string" ? problem.detail : "" });
  for (const text of [problem?.detail, problem?.title]) if (typeof text === "string" && text !== "") return text;
  return error instanceof Error && error.message !== "" ? error.message : t("useNotifications.theRequestFailed");
}

interface Stream {
  readonly recent: readonly Notification[];
  readonly unread: number;
  readonly connection: Connection;
  readonly markRead: () => void;
}

/** The status bar's feed. The shared stream reconnects on its own, so this reports
 *  the connection rather than managing it -- a silently dead stream is the
 *  failure worth surfacing, because the UI keeps looking fine while going
 *  stale. */
export function useNotifications(): Stream {
  const [recent, setRecent] = useState<readonly Notification[]>([]);
  const [unread, setUnread] = useState(0);
  const [connection, setConnection] = useState<Connection>("connecting");
  // Held in a ref so arriving events do not re-subscribe the stream.
  const seen = useRef(0);

  useEffect(() => {
    const onClientError = (event: Notification) => {
      setRecent((held) => [event, ...held].slice(0, SCROLLBACK));
      setUnread((count) => count + 1);
    };
    clientErrorListeners.add(onClientError);
    const unsubscribe = subscribe<Notification>({
      topics: [],
      onConnection: setConnection,
      onEvents: (all) => {
        // A conversion's progress is the status bar's own item, and a paired instance's state is on its page: neither is news.
        const events = all.filter((event) => !event.entity.startsWith("transcode_progress:") && event.topic !== "peer");
        if (events.length === 0) return;
        // The bus does not order one flush's own batch, so oldest-to-newest is
        // sorted here before reversing it into "most recent first".
        const ordered = [...events].sort((a, b) => a.id - b.id).reverse();
        setRecent((held) => ordered.concat(held).slice(0, SCROLLBACK));
        setUnread((count) => count + events.length);
        seen.current += events.length;
      },
    });
    return () => {
      clientErrorListeners.delete(onClientError);
      unsubscribe();
    };
  }, []);

  const markRead = useCallback(() => setUnread(0), []);
  return { recent, unread, connection, markRead };
}

/** Plain language for the bar: downloads and imports read as sentences, anything else as "job:42 updated". */
export function describe(event: Notification): string {
  if (event.kind === CLIENT_ERROR) return event.data?.detail ?? t("useNotifications.theRequestFailed");
  const verb = DOWNLOAD_VERBS[event.kind];
  if (verb !== undefined && event.data) {
    const album = [event.data.artist, event.data.album].filter(Boolean).join(" — ");
    const what = album || event.data.release_title || event.entity;
    return event.data.detail ? `${verb}: ${what} (${event.data.detail})` : `${verb}: ${what}`;
  }
  if (event.entity.startsWith("import_session:") && event.kind === "progress" && event.data) {
    return describeImport(event.data);
  }
  if (event.entity.startsWith("transcode:") && event.kind === "converted") return t("useNotifications.aFileWasConverted");
  return `${event.entity} ${event.kind}`;
}

// The raw "import_session:1 progress" reached the bar (found 2026-09-28).
function describeImport(data: NonNullable<Notification["data"]>): string {
  const total = data.units_total ?? 0;
  const committed = data.units_committed ?? 0;
  if (data.phase === "cancelled") return t("useNotifications.importCancelled");
  if (data.phase === "done") {
    const parts = [`${committed} of ${total} added`];
    if (data.units_waiting) parts.push(`${data.units_waiting} waiting for a place`);
    if (data.units_queued) parts.push(`${data.units_queued} waiting for review`);
    if (data.units_failed) parts.push(`${data.units_failed} failed`);
    return t("useNotifications.importFinished", { parts: parts.join(", ") });
  }
  const where = data.current_unit ? ` ${data.current_unit}` : "";
  return total > 0 ? `Importing${where} (${committed} of ${total} added)` : `Importing${where}…`;
}

/** A stored history entry, shaped like the live event that announced it. */
export function historyNotification(entry: components["schemas"]["HistoryEntry"]): Notification {
  return {
    id: entry.id, topic: "acquisition", entity: `work:${entry.work_id ?? 0}`, kind: `download.${entry.kind}`, at: entry.at,
    data: { release_title: entry.release_title, album: entry.work_title, artist: entry.artist, detail: entry.detail },
  };
}
