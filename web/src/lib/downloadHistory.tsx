import { t } from "@/lib/i18n";
import type { components } from "@/api/schema";

export type HistoryEntry = components["schemas"]["HistoryEntry"];

const KIND_LABEL: Record<HistoryEntry["kind"], string> = {
  grabbed: t("downloadHistory.grabbed"),
  imported: t("downloadHistory.imported"),
  failed: t("downloadHistory.failed"),
  removed: t("downloadHistory.removed"),
  transcoded: t("downloadHistory.converted"),
  subtitled: t("downloadHistory.subtitled"),
};

const KIND_TONE: Record<HistoryEntry["kind"], string> = {
  grabbed: "text-accent",
  imported: "text-ok",
  failed: "text-danger",
  removed: "text-ink-muted",
  transcoded: "text-accent",
  subtitled: "text-accent",
};

/** What happened to a download, in the words Lidarr's history uses. */
export function HistoryKind({ kind }: { kind: HistoryEntry["kind"] }) {
  return <span className={KIND_TONE[kind]}>{KIND_LABEL[kind]}</span>;
}

/** Where the release came from and went to: "NZBgeek → SABnzbd". */
export function historySource(entry: HistoryEntry): string {
  return [entry.indexer, entry.client].filter(Boolean).join(" → ");
}

export function historyWhen(entry: HistoryEntry): string {
  return new Date(entry.at).toLocaleString(undefined, { hour12: false });
}
