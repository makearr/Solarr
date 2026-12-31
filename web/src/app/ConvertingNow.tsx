import { t } from "@/lib/i18n";
import { DataTable, type DataColumn } from "@/ui/DataTable";
import { useRunningConversions, type RunningConversion } from "@/lib/runningConversions";

/** m:ss or h:mm:ss for a whole number of seconds; a dash when unknown. */
export function clock(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return "-";
  const whole = Math.round(seconds);
  const hours = Math.floor(whole / 3600);
  const minutes = Math.floor((whole % 3600) / 60);
  const rest = String(whole % 60).padStart(2, "0");
  return hours > 0 ? `${hours}:${String(minutes).padStart(2, "0")}:${rest}` : `${minutes}:${rest}`;
}

/** Every running conversion with its file, library, engine, pass, share done, speed, time spent and time left, live. */
export function ConvertingNow({ title = true }: { title?: boolean }) {
  const running = useRunningConversions();
  return (
    <section aria-label={t("transcode.running.title")} className="flex flex-col gap-1 text-xs">
      {title && <h2 className="text-sm font-medium">{t("transcode.running.title")}</h2>}
      {running.length === 0 ? (
        <p className="text-ink-muted">{t("transcode.running.none")}</p>
      ) : (
        <DataTable name="transcode-running" columns={RUNNING_COLUMNS} rows={running} rowKey={(one) => one.media_object_id} searchPrefix="running_" />
      )}
    </section>
  );
}

const RUNNING_COLUMNS: readonly DataColumn<RunningConversion>[] = [
  { key: "file", header: t("transcode.running.file"), width: 320, render: (one) => <span title={one.path}>{one.path}</span>, sortValue: (one) => one.path },
  { key: "library", header: t("transcode.running.library"), render: (one) => one.library_name, sortValue: (one) => one.library_name },
  {
    key: "where", header: t("transcode.running.where"),
    render: (one) => (one.waiting ? t("transcode.running.waiting") : (one.node ?? t("transcode.running.here"))), sortValue: (one) => one.node ?? "",
  },
  { key: "engine", header: t("transcode.running.engine"), render: (one) => one.engine || "-", sortValue: (one) => one.engine },
  { key: "pass", header: t("transcode.running.pass"), render: (one) => one.pass, sortValue: (one) => one.pass, align: "right" },
  { key: "done", header: t("transcode.running.done"), render: (one) => (one.total_seconds > 0 ? `${Math.floor(one.percent)}%` : "-"), sortValue: (one) => one.percent, align: "right" },
  { key: "speed", header: t("transcode.running.speed"), render: (one) => (one.speed > 0 ? `${one.speed.toFixed(one.speed < 10 ? 1 : 0)}x` : "-"), sortValue: (one) => one.speed, align: "right" },
  { key: "elapsed", header: t("transcode.running.elapsed"), render: (one) => clock(one.elapsed_seconds), sortValue: (one) => one.elapsed_seconds, align: "right" },
  { key: "left", header: t("transcode.running.left"), render: (one) => clock(one.eta_seconds), sortValue: (one) => one.eta_seconds, align: "right" },
];
