import { t } from "@/lib/i18n";
import { PageHeader } from "@/ui/PageHeader";
import { useState } from "react";
import { useNarrow } from "@/list/useNarrow";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import { isTierVisible, useTier } from "@/lib/useTier";
import { problemText } from "@/lib/useNotifications";
import type { components } from "@/api/schema";

import { DataTable } from "@/ui/DataTable";
import { Button } from "@/ui/Button";

import { Card } from "./SettingsCard";
import { ReadFailed } from "@/ui/Failed";
import { formatBytes } from "@/lib/format";

type DiskReport = components["schemas"]["DiskReport"];

const RAISE_WATCHES_HELP =
  t("diskSettings.onTheHostNotInThe");

const SCAN_CHOICES = [
  { hours: 0, label: t("diskSettings.automatic") },
  { hours: 6, label: t("diskSettings.every6Hours") },
  { hours: 24, label: t("diskSettings.daily") },
  { hours: 168, label: t("diskSettings.weekly") },
];

const DEPTH_NAMES: Record<number, string> = { 0: t("diskSettings.depthRoot"), 1: t("diskSettings.depthWork"), 2: t("diskSettings.depthGroup") };

const WHY: Record<string, string> = {
  manual: "asked for",
  never_scanned: "never scanned",
  startup_stale: "last scan over 12 hours old at start",
  startup_recent: "scanned within 12 hours of start",
  watcher_lost: "the watcher lost events",
  interval_passed: "the interval has passed",
  within_interval: "within the interval",
  size_or_count_changed: "its size or entry count changed",
  size_and_count_unchanged: "size and entry count unchanged",
};

/** Settings -> Disk: what Solarr found about the disks under its folders, what a probe of each costs, and the inotify
 *  budget. Expert tier: the page exists to correct a wrong guess. */
export function DiskSettingsPage() {
  const tier = useTier();
  return (
    <div className="h-full overflow-y-auto">
      <div className="page-body flex flex-col gap-4">
        <header className="flex flex-col gap-1">
          <PageHeader title={t("diskSettings.disk")} />
        </header>
        {isTierVisible(tier, "expert") ? (
          <DiskSettings />
        ) : (
          <p className="text-sm text-ink-muted">{t("diskSettings.theDiskLayoutIs")}</p>
        )}
      </div>
    </div>
  );
}

function DiskSettings() {
  const queryClient = useQueryClient();
  const narrow = useNarrow();
  const report = useQuery({
    queryKey: ["disk"],
    queryFn: () => ok(api.GET("/settings/disk")),
    // The timings measurement runs in the background: look again while it does.
    refetchInterval: (query) => (query.state.data?.timings_measuring ? 3000 : false),
  });
  // Only what was typed: the report is read again while a measurement runs, and must not take it back.
  const [groups, setGroups] = useState<Record<string, string>>({});

  const store = (data: DiskReport) => queryClient.setQueryData(["disk"], data);
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (overrides: Record<string, string>) => ok(api.PUT("/settings/disk", { body: { groups: overrides } })),
    onSuccess: (data) => {
      store(data);
      setGroups({});
    },
  });
  const setScan = useMutation({
    mutationFn: (hours: number) => ok(api.PUT("/settings/disk/scan", { body: { interval_hours: hours } })),
    onSuccess: store,
  });
  const measure = useMutation({ mutationFn: () => ok(api.POST("/settings/disk/measure")), onSuccess: store });
  const measureTimings = useMutation({ mutationFn: () => ok(api.POST("/settings/disk/timings/measure")), onSuccess: store });

  if (report.isError) return <ReadFailed error={report.error} />;
  if (!report.data) return null;
  const data = report.data;

  // Only a label that differs from what was detected is a correction; the rest stay automatic.
  const typed = (row: { path: string; group: string }) => (groups[row.path] ?? row.group).trim();
  const corrections = Object.fromEntries(data.paths.filter((row) => typed(row) !== (row.detected_group ?? "")).map((row) => [row.path, typed(row)]));
  const dirty = JSON.stringify(corrections) !== JSON.stringify(Object.fromEntries(data.paths.filter((row) => row.overridden).map((row) => [row.path, row.group])));

  type Row = DiskReport["paths"][number];
  const groupField = (row: Row) => (
    <>
      <input
        aria-label={t("diskSettings.diskGroupOf", { path: row.path })}
        className="w-40 rounded border border-border-subtle bg-surface px-2 py-1 font-mono"
        value={groups[row.path] ?? row.group}
        placeholder={row.detected_group}
        onChange={(event) => setGroups({ ...groups, [row.path]: event.target.value })}
      />
      {row.overridden && <span className="ml-2 text-warn">{t("diskSettings.corrected")}</span>}
    </>
  );
  const filesystem = (row: Row) => `${row.fs_type || "unknown"}${row.pool ? `, ${row.pool}` : ""}${row.disk ? `, disk ${row.disk}` : ""}`;
  const space = (row: Row) => (row.total_bytes > 0 ? `${formatBytes(row.free_bytes)} free of ${formatBytes(row.total_bytes)}` : "-");

  return (
    <div className="settings-grid">
      <p className="max-w-2xl text-sm text-ink-muted">
        {t("diskSettings.pathsInTheSameGroup")}
      </p>

      <Card wide title={t("diskSettings.detectedLayout")} help={t("diskSettings.eachFolderSolarrUses")}>
        <div className="overflow-x-auto">
          <DataTable
            name="disk-paths"
            searchPrefix="paths_"
            rows={data.paths}
            rowKey={(row) => row.path}
            // A phone has no room for five columns, and the one that can be edited was the one cut off.
            columns={narrow ? [{
              key: "path",
              header: t("diskSettings.path"),
              sortValue: (row) => row.path,
              render: (row) => (
                <div className="flex flex-col items-start gap-1 py-1 whitespace-normal">
                  <span className="max-w-full font-mono break-all">{row.path}</span>
                  <span className="text-xs text-ink-muted">{[filesystem(row), space(row), row.evidence].join(" · ")}</span>
                  {groupField(row)}
                </div>
              ),
            }] : [
              { key: "path", header: t("diskSettings.path"), width: 280, sortValue: (row) => row.path, render: (row) => <span className="font-mono">{row.path}</span> },
              {
                key: "fs",
                header: t("diskSettings.filesystem"),
                sortValue: (row) => row.fs_type,
                render: filesystem,
              },
              { key: "space", header: t("diskSettings.space"), sortValue: (row) => row.free_bytes, render: space },
              { key: "why", header: t("transcode.files.why"), sortValue: (row) => row.evidence, render: (row) => <span className="text-ink-muted">{row.evidence}</span> },
              {
                key: "group",
                header: t("diskSettings.group"),
                width: 240,
                sortValue: (row) => groups[row.path] ?? row.group,
                render: groupField,
              },
            ]}
          />
        </div>
        <div className="flex items-center gap-3">
          <Button disabled={!dirty || save.isPending} onClick={() => save.mutate(corrections)}>{t("diskSettings.saveCorrections")}</Button>
          {save.error && <span className="text-xs text-danger">{problemText(save.error)}</span>}
        </div>
      </Card>

      <Card
        wide
        title={t("diskSettings.latency")}
        help={t("diskSettings.howLongADirectory")}
      >
        <DataTable
          name="disk-latency"
          searchPrefix="latency_"
          rows={data.latencies}
          rowKey={(row) => row.group}
          columns={[
            { key: "group", header: t("diskSettings.group"), sortValue: (row) => row.group, render: (row) => <span className="font-mono">{row.group}</span> },
            { key: "last", header: t("diskSettings.last"), sortValue: (row) => (row.measured_at ? row.last_ms : null), render: (row) => (row.measured_at ? `${row.last_ms.toFixed(1)} ms` : "-") },
            { key: "avg", header: t("diskSettings.average"), sortValue: (row) => (row.samples > 0 ? row.mean_ms : null), render: (row) => (row.samples > 0 ? `${row.mean_ms.toFixed(1)} ms` : "-") },
            { key: "readings", header: t("diskSettings.readings"), align: "right", sortValue: (row) => row.samples, render: (row) => row.samples },
            {
              key: "measured",
              header: t("diskSettings.measured"),
              sortValue: (row) => row.measured_at,
              render: (row) => (row.error ? <span className="text-danger">{row.error}</span> : row.measured_at ? new Date(row.measured_at * 1000).toLocaleString() : "never"),
            },
          ]}
        />
        <div>
          <Button disabled={measure.isPending} onClick={() => measure.mutate()}>{t("diskSettings.timingsMeasureNow")}</Button>
        </div>
      </Card>

      <Card
        wide
        title={t("diskSettings.timings")}
        help={t("diskSettings.timingsHelp")}
      >
        {data.timings.length === 0 ? (
          <p className="text-xs text-ink-muted">{t("diskSettings.timingsEmpty")}</p>
        ) : (
          <DataTable
            name="disk-timings"
            searchPrefix="timings_"
            rows={data.timings}
            rowKey={(row) => row.path}
            columns={[
              { key: "path", header: t("diskSettings.timingsFolder"), width: 280, sortValue: (row) => row.path, render: (row) => <span className="font-mono">{row.path}</span> },
              { key: "calls", header: t("diskSettings.timingsCalls"), align: "right", sortValue: (row) => row.ops_per_min, render: (row) => Math.round(row.ops_per_min) },
              { key: "recent", header: t("diskSettings.timingsRecent"), sortValue: (row) => row.recent_ms, render: (row) => (row.recent_ms > 0 ? `${row.recent_ms.toFixed(2)} ms` : "-") },
              { key: "baseline", header: t("diskSettings.timingsBaseline"), sortValue: (row) => row.baseline_ms, render: (row) => (row.baseline_ms > 0 ? `${row.baseline_ms.toFixed(2)} ms` : t("diskSettings.timingsLearning")) },
              {
                key: "load",
                header: t("diskSettings.timingsLoad"),
                sortValue: (row) => row.degradation,
                render: (row) => <span className={row.degradation > 1.5 ? "text-warn" : ""}>{row.degradation > 1.05 ? t("diskSettings.timingsSlower", { x: row.degradation.toFixed(1) }) : t("diskSettings.timingsNormal")}</span>,
              },
              { key: "throughput", header: t("diskSettings.timingsThroughput"), sortValue: (row) => row.bytes_per_sec, render: (row) => `${formatBytes(row.bytes_per_sec)}/s` },
            ]}
          />
        )}
        <div className="flex flex-col gap-1">
          <div>
            <Button disabled={measureTimings.isPending || data.timings_measuring} onClick={() => measureTimings.mutate()}>
              {measureTimings.isPending || data.timings_measuring ? t("diskSettings.timingsMeasuring") : t("diskSettings.timingsMeasureNow")}
            </Button>
          </div>
          <p className="text-xs text-ink-muted">{t("diskSettings.timingsMeasureHelp")}</p>
          {measureTimings.isError && <p className="text-xs text-danger">{problemText(measureTimings.error)}</p>}
        </div>
      </Card>

      <Card
        wide
        title={t("diskSettings.libraryScans")}
        help={t("diskSettings.solarrScansARootWhen")}
      >
        <label className="flex items-center gap-3 text-xs">
          {t("diskSettings.timeBetweenScans")}
          <select
            aria-label={t("diskSettings.timeBetweenScans")}
            className="rounded border border-border-subtle bg-surface px-2 py-1"
            value={SCAN_CHOICES.some((choice) => choice.hours === data.scan.interval_hours) ? data.scan.interval_hours : -1}
            disabled={setScan.isPending}
            onChange={(event) => setScan.mutate(Number(event.target.value))}
          >
            {SCAN_CHOICES.map((choice) => (
              <option key={choice.hours} value={choice.hours}>{choice.label}</option>
            ))}
            {!SCAN_CHOICES.some((choice) => choice.hours === data.scan.interval_hours) && (
              <option value={-1} disabled>{t("diskSettings.hours", { interval_hours: data.scan.interval_hours })}</option>
            )}
          </select>
        </label>
        <DataTable
          name="disk-scans"
          searchPrefix="scans_"
          rows={data.scan.roots}
          rowKey={(row) => row.root_folder_id}
          columns={[
            { key: "root", header: t("diskSettings.root"), width: 280, sortValue: (row) => row.path, render: (row) => <span className="font-mono">{row.path}</span> },
            { key: "last", header: t("diskSettings.lastScan"), sortValue: (row) => row.last_scan, render: (row) => (row.last_scan ? new Date(row.last_scan * 1000).toLocaleString() : "never") },
            {
              key: "watched",
              header: t("watch.watched"),
              render: (row) => (row.watching ? `yes, down to ${DEPTH_NAMES[row.covered_depth] ?? `level ${row.covered_depth}`}` : row.live ? t("diskSettings.watchingNotTrusted") : "no"),
            },
            {
              key: "now",
              header: t("diskSettings.now"),
              sortValue: (row) => (row.due ? 0 : 1),
              render: (row) => (
                <>
                  {row.due ? t("diskSettings.due") : t("diskSettings.upToDate")} <span className="text-ink-muted">({WHY[row.why] ?? row.why})</span>
                </>
              ),
            },
          ]}
        />
      </Card>

      <Card wide title={t("diskSettings.inotifyWatches")} help={t("diskSettings.solarrWatchesFoldersFor")}>
        <dl className="grid grid-cols-[max-content_1fr] gap-x-6 gap-y-1 text-xs">
          <dt className="text-ink-muted">{t("diskSettings.hostLimit")}</dt>
          <dd title={RAISE_WATCHES_HELP}>{data.inotify.max_user_watches > 0 ? data.inotify.max_user_watches.toLocaleString() : t("diskSettings.unreadable")}</dd>
          <dt className="text-ink-muted">{t("diskSettings.solarrsBudget50")}</dt>
          <dd>{data.inotify.budget_watches.toLocaleString()}</dd>
          <dt className="text-ink-muted">{t("diskSettings.heldBySolarr")}</dt>
          <dd>{t("diskSettings.ofFoldersWithFiles", { used_by_us: data.inotify.used_by_us.toLocaleString(), directories: data.inotify.directories.toLocaleString() })}</dd>
          <dt className="text-ink-muted">{t("diskSettings.recommendedHostLimit")}</dt>
          <dd title={RAISE_WATCHES_HELP}>
            {data.inotify.recommended_watches.toLocaleString()}
            {data.inotify.max_user_watches > 0 && data.inotify.max_user_watches < data.inotify.recommended_watches && (
              <span className="ml-2 text-warn">{t("diskSettings.higherThanTheHostAllowsThe")}</span>
            )}
          </dd>
        </dl>
        <p className="text-xs text-ink-muted">{RAISE_WATCHES_HELP}</p>
      </Card>
    </div>
  );
}
