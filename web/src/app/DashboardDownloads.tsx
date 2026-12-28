import { tr } from "@/lib/i18nRich";
import { useWhenChanged } from "@/lib/useWhenChanged";
import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { t } from "@/lib/i18n";
import { useIsAdministrator } from "@/lib/useAdministrator";

import { appendSample, ownSpeed, sparkPath, type SpeedSample } from "@/lib/speedHistory";
import { labelStyle } from "@/ui/form";

import { formatDuration, ProgressBar, statusLabel, useQueue, GLANCE_REFRESH_MS } from "./Queue";
import { formatBytes } from "@/lib/format";

/** How many downloads the dashboard lists before "All downloads". */
const SHOWN = 6;

/** The download clients' speed over the last minutes and what is downloading, as fillarr's dashboard shows it; the
 *  graph is drawn from the readings taken while the page is open. */
export function DashboardDownloads() {
  const queue = useQueue(undefined, GLANCE_REFRESH_MS);
  const administrator = useIsAdministrator();
  const [samples, setSamples] = useState<SpeedSample[]>([]);
  const clients = queue.data?.clients;
  const ownItems = queue.data?.items;
  const updatedAt = queue.dataUpdatedAt;

  useWhenChanged([clients, ownItems, updatedAt], () => {
    if (clients === undefined || clients.length === 0 || ownItems === undefined) return;
    setSamples((previous) => appendSample(previous, { at: updatedAt, bytesPerSec: ownSpeed(ownItems) }));
  });

  if (!queue.data) return null;
  const { items } = queue.data;
  if (queue.data.clients.length === 0) {
    if (!administrator) return <p className="text-sm text-ink-muted">{t("dashboardDownloads.noClientYet")}</p>;
    return (
      <p className="text-sm text-ink-muted">
        {tr("dashboardDownloads.noClient", { link: <Link to="/connections/downloaders" className="text-accent underline underline-offset-2">
          {t("dashboardDownloads.addOne")}
        </Link> })}
      </p>
    );
  }
  const speed = ownSpeed(items);
  // Clients download in parallel, so the last one to finish sets when the queue is empty.
  const etas = items.flatMap((item) => (item.eta_seconds != null ? [item.eta_seconds] : []));
  const drainSeconds = speed > 0 && etas.length > 0 ? Math.max(...etas) : undefined;
  const ordered = [...items].sort((a, b) => rank(a.client_state) - rank(b.client_state));

  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-baseline gap-x-3">
        <span className="text-xl font-semibold tabular-nums">{speed > 0 ? `${formatBytes(speed)}/s` : t("dashboardDownloads.idle")}</span>
        <span className="text-xs text-ink-muted">
          {items.length === 0 ? t("dashboardDownloads.nothingOfSolarrSIs") : t("dashboardDownloads.ofSolarrsDownloadsInFlight", { count: items.length, value: drainSeconds !== undefined ? `, all done in ${drainSeconds < 60 ? formatDuration(drainSeconds) : `about ${formatDuration(drainSeconds)}`}` : "" })}
        </span>
      </div>

      {ordered.length > 0 && (
        <ul className="flex flex-col divide-y divide-border-subtle border-t border-border-subtle">
          {ordered.slice(0, SHOWN).map((item) => (
            <li key={item.id} className="grid grid-cols-[minmax(0,1fr)_7rem] items-center gap-x-3 gap-y-1 py-2 text-xs">
              <div className="min-w-0">
                <div className="truncate text-sm text-ink">{item.work_title ?? item.release_title}</div>
                <div className="truncate text-ink-muted">{item.artist ?? item.release_title}</div>
              </div>
              <span className="col-span-2 row-start-2 text-ink-muted">
                {statusLabel(item)}
                {item.eta_seconds != null ? ` · ${formatDuration(item.eta_seconds)}` : ""}
              </span>
              <ProgressBar item={item} />
            </li>
          ))}
        </ul>
      )}
      <ul className={labelStyle}>
        {queue.data.clients.map((client) => {
          const mine = items.filter((item) => item.client === client.name);
          return (
          <li key={client.id} className="flex flex-wrap gap-x-2">
            <span className="text-ink">{client.name}</span>
            {client.error ? (
              <span className="text-danger">{client.error}</span>
            ) : (
              <span>
                {t("dashboardDownloads.ofSolarrsLeft", { value: client.paused ? t("dashboardDownloads.paused") : ownSpeed(mine) > 0 ? `${formatBytes(ownSpeed(mine))}/s` : t("dashboardDownloads.idle2"), count: mine.length, value2: formatBytes(mine.reduce((sum, item) => sum + (item.size_left_bytes ?? 0), 0)) })}
              </span>
            )}
          </li>
          );
        })}
      </ul>

      <SpeedGraph samples={samples} />
      {ordered.length > SHOWN && <Link to="/downloads" className="self-start text-xs text-ink-muted underline hover:text-ink">{t("dashboardDownloads.allDownloads", { count: ordered.length })}</Link>}
    </div>
  );
}

/** Downloading first, then waiting, then the rest. */
function rank(state: string | undefined): number {
  switch (state) {
    case "downloading":
      return 0;
    case "queued":
      return 1;
    case "paused":
      return 2;
    default:
      return 3;
  }
}

const GRAPH_WIDTH = 240;
const GRAPH_HEIGHT = 40;

function SpeedGraph({ samples }: { samples: readonly SpeedSample[] }) {
  const path = sparkPath(samples, GRAPH_WIDTH, GRAPH_HEIGHT);
  const peak = Math.max(0, ...samples.map((sample) => sample.bytesPerSec));
  return (
    <figure className="flex w-full flex-col items-start gap-0.5">
      <svg
        height={GRAPH_HEIGHT}
        viewBox={`0 0 ${GRAPH_WIDTH} ${GRAPH_HEIGHT}`}
        role="img"
        aria-label={t("dashboard.speedChart")}
        preserveAspectRatio="none"
        className="w-full rounded border border-border-subtle bg-canvas"
      >
        {path && <path d={path} className="fill-accent/30 stroke-accent" strokeWidth={1} />}
      </svg>
      <figcaption className="text-[10px] text-ink-muted">
        {samples.length < 2 ? t("dashboardDownloads.speedMeasuredWhileThis") : t("dashboardDownloads.lastPeakS", { samples: minutesOf(samples), peak: formatBytes(peak) })}
      </figcaption>
    </figure>
  );
}

function minutesOf(samples: readonly SpeedSample[]): string {
  const span = (samples.at(-1)?.at ?? 0) - (samples.at(0)?.at ?? 0);
  const minutes = Math.max(1, Math.round(span / 60_000));
  return minutes === 1 ? "minute" : `${minutes} minutes`;
}
