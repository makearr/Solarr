import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import { ownSpeed } from "@/lib/speedHistory";
import { useIsAdministrator } from "@/lib/useAdministrator";
import type { components } from "@/api/schema";
import { Download } from "lucide-react";
import { DataTable, type DataColumn } from "@/ui/DataTable";
import { EmptyState } from "@/ui/EmptyState";
import { Message } from "@/ui/Message";
import { formatBytes } from "@/lib/format";
import { Failed } from "@/ui/Failed";
import { Button } from "@/ui/Button";

type QueueItem = components["schemas"]["QueueItem"];
type QueueClient = components["schemas"]["QueueClient"];
type HeldRelease = components["schemas"]["HeldRelease"];

// Read live from the clients, so refreshed as Lidarr's queue is rather than on events alone.
const REFRESH_MS = 5_000;
// The dashboard and a work page only glance at the queue, so they poll at half the queue screen's rate (PERF-22).
export const GLANCE_REFRESH_MS = 10_000;

/** Activity → Queue, as in Lidarr: what is downloading now, and each client's own state. */
export function Queue() {
  const queue = useQueue();

  return (
    <div className="flex h-full flex-col overflow-y-auto">
      {/* The section tab already names the page on screen. */}
      <h1 className="sr-only">{t("transcode.tab.queue")}</h1>
      <div className="page-body flex flex-col gap-4">
        {queue.isLoading && <Message>{t("unidentified.loadingTheQueue")}</Message>}
        {queue.error !== null && <Message>{t("unidentified.theQueueCouldNot")}</Message>}
        {queue.data && (
          <>
            <ClientList clients={queue.data.clients} items={queue.data.items} />
            {queue.data.items.length === 0 ? (
              <EmptyState icon={<Download aria-hidden className="size-6" />} title={t("queue.nothingIsDownloadingWhat")} />
            ) : (
              <QueueTable items={queue.data.items} />
            )}
            <PeerTransfers />
          </>
        )}
      </div>
    </div>
  );
}

/** Releases found and chosen that wait because a client already has as many as it may. */
export function Waiting() {
  const queue = useQueue();
  return (
    <div className="flex h-full flex-col overflow-y-auto">
      <h1 className="sr-only">{t("nav.waiting")}</h1>
      <div className="flex flex-col gap-4 p-6">
        {queue.isLoading && <Message>{t("unidentified.loadingTheQueue")}</Message>}
        {queue.error !== null && <Message>{t("unidentified.theQueueCouldNot")}</Message>}
        {queue.data && <HeldList held={queue.data.held} />}
      </div>
    </div>
  );
}

/** Files on their way from paired instances, which no download client knows of. */
function PeerTransfers() {
  const administrator = useIsAdministrator();
  const transfers = useQuery({
    queryKey: ["peers", "transfers"],
    queryFn: () => ok(api.GET("/peers/transfers")),
    enabled: administrator === true,
    refetchInterval: REFRESH_MS,
    retry: false,
  });
  const queryClient = useQueryClient();
  const retry = useMutation({
    mutationFn: (id?: number) => ok(api.POST("/peers/transfers/retry", { body: { id } })),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["peers", "transfers"] }),
  });
  const items = transfers.data?.items ?? [];
  if (items.length === 0) return null;
  return (
    <section className="flex flex-col gap-1">
      <div className="flex items-center gap-3">
        <h2 className="text-sm font-semibold">{t("queue.fromInstances")}</h2>
        {items.some((item) => item.failed) && (
          <Button variant="secondary" disabled={retry.isPending} onClick={() => retry.mutate(undefined)}>{t("queue.fromInstance.retryAll")}</Button>
        )}
      </div>
      {retry.isError && <Failed error={retry.error}>{t("queue.fromInstance.retryFailed")}</Failed>}
      {items.map((item) => (
        <div key={item.id} className="flex flex-wrap items-center gap-2 text-sm">
          <Link to="/works/$id" params={{ id: String(item.work_id) }} className="hover:underline">
            {[item.artist, item.title].filter(Boolean).join(" — ")}
          </Link>
          <span className="max-w-64 truncate text-ink-muted" title={item.file}>{item.file}</span>
          <span className={item.failed ? "text-danger" : "text-ink-muted"}>
            {item.failed
              ? t("queue.fromInstance.failed", { name: item.peer })
              : item.importing
              ? t("queue.fromInstance.importing", { name: item.peer })
              : t("queue.fromInstance.receiving", { name: item.peer, percent: Math.floor((item.received_bytes / Math.max(item.size_bytes, 1)) * 100) })}
          </span>
          {item.problem && (
            <>
              {item.reason && <span className="text-danger">{t(`queue.fromInstance.reason.${item.reason}`)}</span>}
              <details className="text-xs text-ink-muted">
                <summary>{t("queue.fromInstance.details")}</summary>
                <span className="break-all">{item.problem}</span>
              </details>
            </>
          )}
          {item.failed && (
            <Button variant="secondary" disabled={retry.isPending} onClick={() => retry.mutate(item.id)}>{t("queue.fromInstance.retry")}</Button>
          )}
        </div>
      ))}
    </section>
  );
}

/** The queue's query, for a caller polling on its own interval. */
export function queueQuery(workId?: number) {
  return {
    queryKey: ["queue", workId],
    queryFn: () => ok(api.GET("/queue", { params: { query: { work_id: workId } } })),
  };
}

/** The queue, or one work's part of it. */
export function useQueue(workId?: number, refetchInterval = REFRESH_MS) {
  return useQuery({ ...queueQuery(workId), refetchInterval });
}

function ClientList({ clients, items }: { clients: readonly QueueClient[]; items: readonly QueueItem[] }) {
  if (clients.length === 0) {
    return <Message>{t("queue.noDownloadClientIs")}</Message>;
  }
  return (
    <ul className="flex flex-wrap gap-2 text-xs">
      {clients.map((client) => {
        const mine = items.filter((item) => item.client === client.name);
        return (
        <li key={client.id} className="flex items-center gap-2 rounded-md border border-border-subtle bg-surface px-3 py-2">
          <span className="font-medium text-ink">{client.name}</span>
          {client.error ? (
            <span className="text-danger" title={client.error}>
              {t("queue.notReachable")}
            </span>
          ) : client.paused ? (
            <span className="text-warn">{t("queue.pausedNothingDownloadsUntilItIs")}</span>
          ) : (
            <span className="text-ink-muted">
              {t("queue.ofSolarrsLeft", { value: ownSpeed(mine) > 0 ? `${formatBytes(ownSpeed(mine))}/s` : t("queue.idle"), count: mine.length, value2: formatBytes(mine.reduce((sum, item) => sum + (item.size_left_bytes ?? 0), 0)) })}
            </span>
          )}
          <PauseMine client={client} items={mine} />
        </li>
        );
      })}
    </ul>
  );
}

/** Pauses or resumes Solarr's own downloads in one client, never the client: other apps share it. */
function PauseMine({ client, items }: { client: QueueClient; items: readonly QueueItem[] }) {
  const administrator = useIsAdministrator();
  const queryClient = useQueryClient();
  const waiting = items.filter((item) => item.state === "QUEUED" || item.state === "DOWNLOADING");
  const allPaused = waiting.length > 0 && waiting.every((item) => item.client_state === "paused");
  const toggle = useMutation({
    mutationFn: async () => {
      await ok(api.POST("/queue/clients/{id}/{action}", {
        params: { path: { id: client.id, action: allPaused ? "resume" : "pause" } },
      }));
    },
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["queue"] }),
  });
  if (!administrator || waiting.length === 0) return null;
  return (
    <button
      type="button"
      disabled={toggle.isPending}
      onClick={() => toggle.mutate()}
      title={t("queue.onlySolarrSDownloads")}
      className="rounded-md border border-border-subtle px-2 py-0.5 text-ink-muted hover:text-ink disabled:opacity-50"
    >
      {allPaused ? t("queue.resumeSolarrSDownloads") : t("queue.pauseSolarrSDownloads")}
    </button>
  );
}

const statusRank = (item: QueueItem) => item.state;

const QUEUE_COLUMNS: readonly DataColumn<QueueItem>[] = [
  {
    key: "title",
    header: t("watched.columnTitle"),
    sortValue: (item) => [item.artist, item.work_title].filter(Boolean).join(" — "),
    render: (item) =>
      item.work_id != null ? (
        <Link to="/works/$id" params={{ id: String(item.work_id) }} className="text-ink hover:underline">
          {[item.artist, item.work_title].filter(Boolean).join(" — ") || t("history.untitled")}
        </Link>
      ) : (
        (item.work_title ?? "")
      ),
  },
  {
    key: "release",
    header: t("history.release"),
    width: 320,
    sortValue: (item) => item.release_title,
    render: (item) => (
      <>
        <span className="block truncate" title={item.release_title}>
          {item.release_title}
        </span>
        {item.error && (
          <span className={clientCannotUseItsDisk(item) ? "block text-warn" : "block text-danger"}>
            {item.error}
            {item.state === "IMPORTING" && (
              <>
                {" "}
                <Link to="/import" className="underline">
                  {t("setup.step.review")}
                </Link>
              </>
            )}
          </span>
        )}
      </>
    ),
  },
  {
    key: "status",
    header: t("libraryLevelList.status"),
    sortValue: statusRank,
    render: (item) => <span className={clientCannotUseItsDisk(item) ? "text-warn" : undefined}>{statusLabel(item)}</span>,
  },
  {
    key: "progress",
    header: t("queue.progress"),
    width: 160,
    sortValue: (item) => (item.size_bytes ? 1 - (item.size_left_bytes ?? 0) / item.size_bytes : null),
    render: (item) => <ProgressBar item={item} />,
  },
  {
    key: "left",
    header: t("queue.timeLeft"),
    sortValue: (item) => item.eta_seconds,
    render: (item) => <span className="text-ink-muted">{item.eta_seconds != null ? formatDuration(item.eta_seconds) : ""}</span>,
  },
  {
    key: "route",
    header: t("queue.fromTo"),
    sortValue: (item) => [item.indexer, item.client].filter(Boolean).join(" → "),
    render: (item) => <span className="text-ink-muted">{[item.indexer, item.client].filter(Boolean).join(" → ")}</span>,
  },
  { key: "actions", header: "", width: 140, align: "right", render: (item) => <RemoveCell item={item} /> },
];

function QueueTable({ items }: { items: readonly QueueItem[] }) {
  return <DataTable name="queue" columns={QUEUE_COLUMNS} rows={items} rowKey={(item) => item.id} />;
}

function RemoveCell({ item }: { item: QueueItem }) {
  const queryClient = useQueryClient();
  const [confirming, setConfirming] = useState(false);
  const [blocklist, setBlocklist] = useState(false);
  const remove = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      await ok(api.DELETE("/queue/{id}", {
        params: { path: { id: item.id }, query: { blocklist } },
      }));
    },
    onSuccess: () => {
      setConfirming(false);
      void queryClient.invalidateQueries({ queryKey: ["queue"] });
      void queryClient.invalidateQueries({ queryKey: ["history"] });
    },
  });
  // An import held for a person moves nothing; only that kind of importing item carries a note.
  const removable = item.state !== "IMPORTING" || Boolean(item.error);
  if (confirming) {
    return (
      <span className="flex flex-col items-end gap-1 whitespace-normal">
        <label className="flex items-center gap-1.5">
          <input type="checkbox" checked={blocklist} onChange={(event) => setBlocklist(event.target.checked)} />
          {t("queue.blocklistThisReleaseAnd")}
        </label>
        <span className="flex gap-1.5">
          <button type="button" disabled={remove.isPending} onClick={() => remove.mutate()} className="rounded-md bg-danger px-2 py-0.5 text-white dark:text-black disabled:opacity-50">
            {t("mediaServers.removePair")}
          </button>
          <button type="button" onClick={() => setConfirming(false)} className="rounded-md border border-border-subtle px-2 py-0.5 text-ink-muted hover:text-ink">
            {t("mediaServers.cancel")}
          </button>
        </span>
        {remove.isError && <Failed error={remove.error} inline className="text-danger">{t("queue.itCouldNotBe")}</Failed>}
      </span>
    );
  }
  return removable ? (
    <button type="button" onClick={() => setConfirming(true)} title={t("queue.removeFromTheDownload")} className="rounded-md border border-border-subtle px-2 py-0.5 text-ink-muted hover:text-danger">
      {t("mediaServers.removePair")}
    </button>
  ) : null;
}

const ORIGIN_LABELS: Record<HeldRelease["origin"], string> = { user: t("queue.you"), rss: t("queue.rss"), automatic: t("diskSettings.automatic") };

type HeldRow = { release: HeldRelease; position: number };

const HELD_COLUMNS: readonly DataColumn<HeldRow>[] = [
  { key: "position", header: "#", width: 48, align: "right", sortValue: (row) => row.position, render: (row) => <span className="text-ink-muted">{row.position}</span> },
  {
    key: "title",
    header: t("watched.columnTitle"),
    sortValue: (row) => [row.release.artist, row.release.work_title].filter(Boolean).join(" — "),
    render: ({ release }) =>
      release.work_id != null ? (
        <Link to="/works/$id" params={{ id: String(release.work_id) }} className="text-ink hover:underline">
          {[release.artist, release.work_title].filter(Boolean).join(" — ") || t("history.untitled")}
        </Link>
      ) : (
        (release.work_title ?? "")
      ),
  },
  { key: "release", header: t("history.release"), width: 320, sortValue: (row) => row.release.release_title, render: ({ release }) => <span className="text-ink-muted" title={release.release_title}>{release.release_title}</span> },
  { key: "size", header: t("transcode.files.size"), sortValue: (row) => row.release.size_bytes, render: ({ release }) => <span className="text-ink-muted">{release.size_bytes != null ? formatBytes(release.size_bytes) : ""}</span> },
  { key: "origin", header: t("queue.askedBy"), sortValue: (row) => ORIGIN_LABELS[row.release.origin], render: ({ release }) => ORIGIN_LABELS[release.origin] },
  { key: "indexer", header: t("queue.indexer"), sortValue: (row) => row.release.indexer, render: ({ release }) => <span className="text-ink-muted">{release.indexer ?? ""}</span> },
  { key: "since", header: t("queue.waitingSince"), sortValue: (row) => Date.parse(row.release.held_at), render: ({ release }) => <span className="text-ink-muted">{new Date(release.held_at).toLocaleString()}</span> },
];

/** ADR-57's HELD: found and chosen, waiting because the client already has as many as it may. */
function HeldList({ held }: { held: readonly HeldRelease[] }) {
  return (
    <section className="flex flex-col gap-2">
      <h3 className="text-xs font-medium uppercase tracking-wide text-ink-muted">
        {t("queue.waitingForRoomInThe", { held: held.length })}
      </h3>
      <p className="text-xs text-ink-muted">
        {t("queue.releasesFoundWhileTheClient")}
      </p>
      {held.length === 0 ? (
        <Message>{t("queue.nothingIsWaiting")}</Message>
      ) : (
        <DataTable name="queue-held" columns={HELD_COLUMNS} rows={held.map((release, index) => ({ release, position: index + 1 }))} rowKey={(row) => `${row.release.work_id ?? 0}-${row.release.release_title}`} searchPrefix="held_" />
      )}
    </section>
  );
}

export function ProgressBar({ item }: { item: QueueItem }) {
  if (!item.size_bytes) return null;
  const done = Math.max(0, Math.min(1, 1 - (item.size_left_bytes ?? 0) / item.size_bytes));
  return (
    <div className="flex items-center gap-2" title={`${formatBytes(item.size_bytes)}`}>
      <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-border-subtle">
        <div className="h-full bg-accent" style={{ width: `${Math.round(done * 100)}%` }} />
      </div>
      <span className="w-9 text-right text-ink-muted">{Math.round(done * 100)}%</span>
    </div>
  );
}

/** The client reports failed yet Solarr still counts the download as running: a local error of the client, not a bad release. */
export function clientCannotUseItsDisk(item: QueueItem): boolean {
  return item.state === "DOWNLOADING" && item.client_state === "failed";
}

/** Solarr's state, sharpened by the client's own where it says more. */
export function statusLabel(item: QueueItem): string {
  switch (item.state) {
    case "IMPORTING":
      return t("queueStatus.importing");
    case "COMPLETED":
      return item.error ? t("queue.downloadedWaiting") : t("queue.downloaded");
  }
  if (item.client_disabled) return t("queue.clientDisabled");
  switch (item.client_state) {
    case "paused":
      return t("queueStatus.paused");
    case "downloading":
      return t("queueStatus.downloading");
    case "processing":
      return t("queueStatus.unpacking");
    case "completed":
      return t("queueStatus.downloaded");
    case "failed":
      return clientCannotUseItsDisk(item) ? t("queue.clientCannotWrite") : t("dashboard.tile.failed");
    default:
      return t("queueStatus.queued");
  }
}

export function formatDuration(seconds: number): string {
  if (seconds < 60) return "under a minute";
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return `${minutes} min`;
  return `${Math.floor(minutes / 60)} h ${minutes % 60} min`;
}

