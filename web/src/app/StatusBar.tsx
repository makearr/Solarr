import { underBase } from "@/lib/base";
import { t } from "@/lib/i18n";
import { Fragment, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Clapperboard, Download, Globe, LoaderCircle } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { SKEW_TOLERANCE_MS, useServerClock } from "@/lib/useServerClock";
import { useFooterItems, type FooterItem } from "@/lib/interfacePreferences";
import { ownSpeed } from "@/lib/speedHistory";
import { describe, historyNotification, useNotifications, type Connection } from "@/lib/useNotifications";

import { useRunningConversions } from "@/lib/runningConversions";

import { queueQuery } from "./Queue";
import { formatBytes } from "@/lib/format";

/** The bottom bar: what just happened on the left, the chosen items on the right (Settings -> Web UI).
 *  Persistent rather than transient -- covering content with a toast is one of
 *  the complaints this project exists to answer. */
export function StatusBar() {
  const { recent, unread, connection, markRead } = useNotifications();
  const clock = useServerClock();
  const administrator = useIsAdministrator();
  const [open, setOpen] = useState(false);
  const [items] = useFooterItems();
  const showing = (item: FooterItem) => items.some((entry) => entry.item === item && entry.shown);
  const queue = useQuery({ ...queueQuery(), refetchInterval: 15_000, enabled: showing("queue") });

  // Shares useServerClock's own ["about"] query cache -- one request either way.
  const about = useQuery({
    queryKey: ["about"],
    queryFn: () => ok(api.GET("/about")),
    staleTime: Infinity,
  });

  // The address this host connects out from, which says whether traffic leaves past a VPN. Asking is what
  // turns the server's check on; it asks its echo service at most once per its own interval. The host's address is an administrator's.
  const egress = useQuery({
    queryKey: ["egress"],
    queryFn: () => ok(api.GET("/system/egress")),
    staleTime: 5 * 60_000,
    refetchInterval: 30 * 60_000,
    retry: false,
    enabled: showing("ip") && administrator,
  });

  // A fresh page has heard nothing live yet; the last download is still what just happened. A conversion is not one, and is shown only while it runs.
  const lastDownload = useQuery({
    queryKey: ["history", "latest"],
    queryFn: async () => {
      const { data, error } = await api.GET("/history", { params: { query: { limit: 50 } } });
      if (error) throw error;
      return lastDownloadOf(data.items);
    },
    staleTime: 60_000,
  });

  // What is being worked on now (2026-09-29); in memory on the server, so polling is cheap.
  const activity = useQuery({
    queryKey: ["activity"],
    queryFn: async () => (await ok(api.GET("/system/activity"))).running,
    // A live stream already brings job changes; the poll is the fallback. Hidden tabs do not poll (TanStack's default).
    refetchInterval: connection === "live" ? 10_000 : 3_000,
    retry: false,
  });
  const conversions = useRunningConversions();
  // Waiting files are only counted while the switch is on: switched off, nothing waits for a turn.
  const transcodeSummary = useQuery({
    queryKey: ["transcode-summary"],
    queryFn: () => ok(api.GET("/transcode/summary")),
    enabled: administrator && showing("transcode") && conversions.length > 0,
    refetchInterval: 30_000,
    retry: false,
  });
  const [jobsOpen, setJobsOpen] = useState(false);
  const stop = useMutation({ mutationFn: (jobId: number) => ok(api.POST("/system/activity/{jobId}/stop", { params: { path: { jobId } } })) });
  const running = activity.data ?? [];

  const latest = recent[0];
  const idle = lastDownload.data ? describe(historyNotification(lastDownload.data)) : t("statusBar.noDownloadsYet");
  const queueItems = queue.data?.items.length ?? 0;
  const speed = queue.data ? ownSpeed(queue.data.items) : 0;
  const nodes: Record<FooterItem, React.ReactNode> = {
    events: (
      <button
        type="button"
        onClick={() => {
          setOpen(!open);
          markRead();
        }}
        disabled={recent.length === 0}
        aria-expanded={open}
        className="flex min-w-0 items-center gap-2 rounded-md px-1.5 py-0.5 text-ink-muted
                   hover:text-ink disabled:hover:text-ink-muted
                   focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
      >
        <Light connection={connection} />
        <span className={`truncate ${latest?.kind === "client.error" ? "text-danger" : ""}`}>
          {latest ? describe(latest) : idle}
        </span>
        {unread > 0 && (
          <span className="shrink-0 rounded-full bg-accent-fill px-1.5 py-px text-[0.6875rem]
                           font-medium text-accent-ink">
            {unread > 99 ? "99+" : unread}
          </span>
        )}
      </button>
    ),
    work: running[0] && (
      <button
        type="button"
        onClick={() => setJobsOpen(!jobsOpen)}
        aria-expanded={jobsOpen}
        title={t("statusBar.workRunningNow")}
        className="flex min-w-0 items-center gap-1.5 rounded-md px-1.5 py-0.5 text-ink-muted hover:text-ink
                   focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
      >
        <LoaderCircle aria-hidden className="size-3 shrink-0 animate-spin" />
        <span className="truncate">
          <RunningLine job={running[0]} />
        </span>
        {running.length > 1 && <span className="shrink-0">+{running.length - 1}</span>}
      </button>
    ),
    queue: queue.data && queue.data.clients.length > 0 && (
      <Link to="/activity/queue" title={t("statusBar.downloadQueue")} className="flex shrink-0 items-center gap-1.5 text-ink-muted hover:text-ink hover:underline">
        <Download aria-hidden className="size-3" />
        {queueItems === 0 ? t("statusBar.queueIdle") : t("statusBar.downloading", { queueItems, value: speed > 0 ? ` · ${formatBytes(speed)}/s` : "" })}
      </Link>
    ),
    transcode: conversions.length > 0 && (
      <Link to="/transcode" search={{ page: "files" }} title={t("statusBar.conversions")} className="flex min-w-0 shrink items-center gap-1.5 text-ink-muted hover:text-ink hover:underline">
        <Clapperboard aria-hidden className="size-3 shrink-0" />
        <span className="truncate">{conversionLine(conversions, transcodeSummary.data?.enabled === true ? transcodeSummary.data.counts.needed : 0)}</span>
      </Link>
    ),
    ip: egress.data?.public_ip && (
      <span
        className="hidden shrink-0 items-center gap-1.5 font-mono text-ink-muted sm:flex"
        title={
          t("statusBar.addressThisHostConnectsOutFrom", { source: egress.data.source ?? "the configured check" }) +
          (egress.data.error ? t("statusBar.lastCheckFailed", { error: egress.data.error }) : "")
        }
      >
        <Globe aria-hidden className="size-3" />
        {egress.data.public_ip}
        {egress.data.error && <span className="text-warn">{t("statusBar.stale")}</span>}
      </span>
    ),
    time: clock.time && (
      <span className="flex shrink-0 items-center gap-3 font-mono tabular-nums text-ink-muted">
        {clock.skewMs !== null && Math.abs(clock.skewMs) > SKEW_TOLERANCE_MS && (
          <span className="font-sans text-warn" title={t("statusBar.thisBrowserSClock")}>
            {t("statusBar.clockSkewS", { skewMs: Math.round(clock.skewMs / 1000) })}
          </span>
        )}
        <span>
          {clock.time}
          <span className="ml-1.5 hidden text-ink-muted/70 sm:inline">{clock.timezone}</span>
        </span>
      </span>
    ),
    version: about.data?.version && (
      <a href={underBase("/about")} className="shrink-0 font-mono text-ink-muted hover:text-ink hover:underline" title={t("statusBar.aboutSolarr")}>
        v{about.data.version}
      </a>
    ),
  };
  // The bar's text runs left, the compact items right: the gap opens after the last shown event or work line.
  const shown = items.filter((entry) => entry.shown && nodes[entry.item]).map((entry) => entry.item);
  const lastWide = shown.reduce((last, item, at) => (item === "events" || item === "work" ? at : last), -1);

  return (
    <footer className="relative shrink-0 border-t border-border-subtle bg-surface">
      {open && recent.length > 0 && (
        <ul className="absolute bottom-full left-0 max-h-64 w-96 max-w-full overflow-y-auto border border-b-0
                       border-border-subtle bg-surface text-xs shadow-lg">
          {recent.map((event) => (
            <li
              key={event.id}
              className="flex items-baseline gap-2 border-b border-border-subtle px-3 py-1.5 last:border-b-0"
            >
              <span className={`truncate ${event.kind === "client.error" ? "text-danger" : ""}`}>{describe(event)}</span>
              <time className="ml-auto shrink-0 font-mono text-ink-muted" dateTime={event.at}>
                {new Date(event.at).toLocaleTimeString(undefined, { hour12: false })}
              </time>
            </li>
          ))}
        </ul>
      )}

      {jobsOpen && running.length > 0 && (
        <ul className="absolute bottom-full left-0 w-[28rem] max-w-full border sm:left-1/3 border-b-0 border-border-subtle bg-surface
                       text-xs shadow-lg">
          {running.map((job) => (
            <li key={job.job_id} className="flex items-center gap-2 border-b border-border-subtle px-3 py-1.5 last:border-b-0">
              <span className="min-w-0 flex-1">
                <RunningLine job={job} />
              </span>
              {job.stoppable && (
                <button
                  type="button"
                  disabled={stop.isPending}
                  onClick={() => stop.mutate(job.job_id)}
                  className="shrink-0 rounded-md border border-border-subtle px-2 py-0.5 text-ink-muted hover:text-ink"
                >
                  {t("statusBar.stop")}
                </button>
              )}
            </li>
          ))}
        </ul>
      )}

      <div className="flex items-center gap-3 px-4 py-1.5 text-xs">
        {shown.map((item, at) => (
          <Fragment key={item}>
            {nodes[item]}
            {at === lastWide && <span className="flex-1" />}
          </Fragment>
        ))}
      </div>
    </footer>
  );
}

/** A stream that has died silently is the failure worth showing: the interface
 *  keeps looking correct while going stale. */
function Light({ connection }: { connection: Connection }) {
  const tone =
    connection === "live"
      ? "bg-ok"
      : connection === "dropped"
        ? "bg-danger"
        : "bg-ink-muted";
  const label =
    connection === "live"
      ? t("statusBar.live")
      : connection === "dropped"
        ? t("statusBar.reconnecting")
        : t("statusBar.connecting");
  return (
    <span
      title={t("statusBar.eventStream", { label: label.toLowerCase() })}
      className={`size-1.5 shrink-0 rounded-full ${tone}`}
    />
  );
}

type RunningJob = components["schemas"]["RunningJob"];

/** "Enriching metadata · 120 of 184 · about 2 min left": the count and the estimate where known. */
function RunningLine({ job }: { job: RunningJob }) {
  const parts = [job.name];
  if (job.total != null && job.total >= job.done) {
    parts.push(`${job.done.toLocaleString()} of ${job.total.toLocaleString()}`);
  } else if (job.done > 0) {
    parts.push(`${job.done.toLocaleString()} done`);
  }
  if (job.eta_seconds != null) parts.push(timeLeft(job.eta_seconds));
  return <>{parts.join(" · ")}</>;
}

function timeLeft(seconds: number): string {
  if (seconds < 60) return "under a minute left";
  const minutes = Math.round(seconds / 60);
  if (minutes < 60) return `about ${minutes} min left`;
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  return rest === 0 ? `about ${hours} h left` : `about ${hours} h ${rest} min left`;
}

/** A failed download stops being what "just happened" after a day; the bar goes back to the last one that worked. */
const STALE_FAILURE_MS = 24 * 60 * 60 * 1000;

/** The newest history entry that is a download: a finished conversion is not what "just happened" on a fresh page, nor is an old failure. */
export function lastDownloadOf<Entry extends { kind: string; at?: string }>(entries: Entry[], now: number = Date.now()): Entry | null {
  const staleFailure = (entry: Entry) => entry.kind === "failed" && entry.at !== undefined && now - new Date(entry.at).getTime() > STALE_FAILURE_MS;
  return entries.find((entry) => entry.kind !== "transcoded" && entry.kind !== "subtitled" && !staleFailure(entry)) ?? null;
}

/** "Converting 2 · 41% · Food Boy…" with the waiting count when there is one: the first file's own share and name. */
export function conversionLine(running: readonly { path: string; percent: number; total_seconds: number }[], waiting: number): string {
  const first = running[0];
  if (!first) return "";
  const name = first.path.split("/").pop() ?? first.path;
  const parts = [t("statusBar.converting", { count: running.length })];
  if (first.total_seconds > 0) parts.push(`${Math.floor(first.percent)}%`);
  parts.push(name.length > 24 ? `${name.slice(0, 24)}…` : name);
  if (waiting > 0) parts.push(t("statusBar.waiting", { count: waiting }));
  return parts.join(" · ");
}
