import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Activity, Cake, CalendarDays, Captions, Clock3, Database, History as HistoryIcon } from "lucide-react";
import { useEffect, useState } from "react";

import { api, ok } from "@/api/client";
import { formatBytes } from "@/lib/format";
import { t, type MessageKey } from "@/lib/i18n";

import { addDays, isoDate, parseIso, weekStart } from "../CalendarViews";
import { ItemPath } from "../ItemPath";
import { Card, Status } from "./Card";

const REFRESH_MS = 30_000;
const USAGE_MS = 5_000;
const LIST = 6;

function useNow(every: number): Date {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(new Date()), every);
    return () => window.clearInterval(timer);
  }, [every]);
  return now;
}

export function ClockWidget() {
  const now = useNow(1000);
  return (
    <Card icon={Clock3} title={t("dashboard.w.clock")}>
      <p className="text-3xl font-semibold tabular-nums">{now.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" })}</p>
      <p className="text-xs text-ink-muted">{now.toLocaleDateString(undefined, { weekday: "long", day: "numeric", month: "long" })}</p>
    </Card>
  );
}

export function MonthCalendar() {
  const today = isoDate(useNow(60_000));
  const anchor = parseIso(today);
  const first = new Date(anchor.getFullYear(), anchor.getMonth(), 1);
  const start = weekStart(first);
  const last = new Date(anchor.getFullYear(), anchor.getMonth() + 1, 0);
  // Rounded, as the week the clocks change is an hour longer or shorter.
  const weeks = Math.round((weekStart(last).getTime() - start.getTime()) / (7 * 86_400_000)) + 1;
  const range = { from: isoDate(start), to: isoDate(addDays(start, weeks * 7 - 1)) };
  const dates = useQuery({ queryKey: ["calendar-dates", range.from, range.to], queryFn: () => ok(api.GET("/calendar/dates", { params: { query: range } })) });
  const releases = new Map((dates.data ?? []).map((entry) => [entry.date, entry.releases]));
  return (
    <Card icon={CalendarDays} title={anchor.toLocaleDateString(undefined, { month: "long", year: "numeric" })} to="/calendar">
      <Status query={dates} />
      <div className="grid grid-cols-7 gap-0.5 text-center text-xs tabular-nums">
        {Array.from({ length: 7 }, (_, index) => (
          <span key={index} className="text-ink-muted">{addDays(start, index).toLocaleDateString(undefined, { weekday: "narrow" })}</span>
        ))}
        {Array.from({ length: weeks * 7 }, (_, index) => {
          const date = addDays(start, index);
          const iso = isoDate(date);
          const count = releases.get(iso) ?? 0;
          return (
            <Link
              key={iso}
              to="/calendar"
              search={{ view: "day", date: iso }}
              title={count > 0 ? t("dashboard.releases", { count }) : undefined}
              className={`flex flex-col items-center rounded py-0.5 hover:bg-surface ${iso === today ? "bg-accent-fill text-accent-ink" : date.getMonth() === anchor.getMonth() ? "text-ink" : "text-ink-muted"}`}
            >
              {date.getDate()}
              <span aria-hidden className={`size-1 rounded-full ${count > 0 ? "bg-current" : ""}`} />
            </Link>
          );
        })}
      </div>
    </Card>
  );
}

/** The processor line of one machine, scaled to its own highest point. */
function Sparkline({ values }: { values: readonly number[] }) {
  const top = Math.max(100, ...values);
  const points = values.map((value, index) => `${(index * 100) / Math.max(1, values.length - 1)},${20 - (value / top) * 20}`).join(" ");
  return (
    <svg viewBox="0 0 100 20" preserveAspectRatio="none" aria-hidden className="h-6 w-full text-accent">
      <polyline points={points} fill="none" stroke="currentColor" strokeWidth="1" vectorEffect="non-scaling-stroke" />
    </svg>
  );
}

export function SystemUsage() {
  const usage = useQuery({ queryKey: ["system-usage"], queryFn: () => ok(api.GET("/system/usage")), refetchInterval: USAGE_MS });
  return (
    <Card icon={Activity} title={t("dashboard.w.system")} to="/statistics/process">
      <Status query={usage} />
      <ul className="flex flex-col gap-3">
        {(usage.data ?? []).map((machine) => {
          const latest = machine.points.at(-1);
          return (
            <li key={machine.node_id} className="flex flex-col gap-0.5">
              <span className="truncate font-medium">{machine.name || t("dashboard.thisInstance")}</span>
              {latest === undefined ? (
                <span className="text-xs text-ink-muted">{t("dashboard.noUsage")}</span>
              ) : (
                <>
                  <span className="text-xs tabular-nums text-ink-muted">
                    {t("dashboard.usage", {
                      cpu: Math.round(latest.cpu_percent),
                      memory: formatBytes(latest.resident_bytes),
                      read: formatBytes(latest.disk_read_bytes_per_sec),
                      write: formatBytes(latest.disk_write_bytes_per_sec),
                    })}
                  </span>
                  <Sparkline values={machine.points.map((point) => point.cpu_percent)} />
                </>
              )}
            </li>
          );
        })}
      </ul>
    </Card>
  );
}

export function RecentHistory() {
  const history = useQuery({ queryKey: ["history", "dashboard"], queryFn: () => ok(api.GET("/history", { params: { query: { limit: LIST } } })), refetchInterval: REFRESH_MS });
  return (
    <Card icon={HistoryIcon} title={t("dashboard.w.history")} to="/history">
      <Status query={history} empty={history.data && history.data.items.length === 0 ? t("history.empty") : undefined} />
      <ul className="flex flex-col gap-1.5">
        {(history.data?.items ?? []).map((entry) => {
          const title = [entry.artist, entry.work_title].filter(Boolean).join(" - ") || entry.release_title;
          return (
            <li key={entry.id} className="flex items-baseline gap-2">
              <span className={`shrink-0 text-xs ${entry.kind === "failed" ? "text-danger" : "text-ink-muted"}`}>{t(`dashboard.history.${entry.kind}` as MessageKey)}</span>
              {entry.work_id != null ? (
                <Link to="/works/$id" params={{ id: String(entry.work_id) }} className="min-w-0 flex-1 truncate hover:text-accent">{title}</Link>
              ) : (
                <span className="min-w-0 flex-1 truncate">{title}</span>
              )}
            </li>
          );
        })}
      </ul>
    </Card>
  );
}

export function Subtitles() {
  const missing = useQuery({ queryKey: ["subtitles", "dashboard"], queryFn: () => ok(api.GET("/subtitles/missing", { params: { query: { limit: LIST } } })), refetchInterval: REFRESH_MS });
  const items = missing.data?.items ?? [];
  return (
    <Card icon={Captions} title={t("dashboard.w.subtitles")} to="/wanted/subtitles">
      <Status query={missing} empty={missing.data && items.length === 0 && !missing.data.next_cursor ? t("subtitleSettings.nothingMissing") : undefined} />
      <ul className="flex flex-col gap-1.5">
        {items.map((item) => (
          <li key={item.media_object_id} className="flex items-baseline gap-2">
            <ItemPath workId={item.work_id} path={item.title} className="min-w-0 flex-1 truncate" />
            <span className="shrink-0 text-xs text-ink-muted">{item.missing.map((want) => want.language).join(", ")}</span>
          </li>
        ))}
      </ul>
    </Card>
  );
}

export function CacheFigures() {
  const cache = useQuery({ queryKey: ["cache"], queryFn: () => ok(api.GET("/cache")), refetchInterval: REFRESH_MS });
  const report = cache.data;
  const size = (bytes: number | undefined) => (bytes === undefined ? "–" : formatBytes(bytes));
  return (
    <Card icon={Database} title={t("dashboard.w.cache")} to="/settings/cache">
      <Status query={cache} />
      {report && (
        <ul className="flex flex-col gap-1">
          <li>{t("dashboard.cachePictures", { size: size(report.images_bytes) })}</li>
          <li>{t("dashboard.cacheAnswers", { size: size(report.metadata_bytes) })}</li>
          {!!report.pictures_missing && <li className="text-xs text-ink-muted">{t("dashboard.cacheMissing", { count: report.pictures_missing.toLocaleString() })}</li>}
        </ul>
      )}
    </Card>
  );
}

export function OnThisDay() {
  const today = isoDate(useNow(60_000));
  const entries = useQuery({ queryKey: ["on-this-day", today], queryFn: () => ok(api.GET("/calendar/on-this-day", { params: { query: { date: today } } })) });
  return (
    <Card icon={Cake} title={t("dashboard.w.on_this_day")}>
      <Status query={entries} empty={entries.data && entries.data.length === 0 ? t("dashboard.nothingThisDay") : undefined} />
      <ul className="flex flex-col gap-1.5">
        {(entries.data ?? []).map((entry) => (
          <li key={entry.work_id} className="flex items-baseline gap-2">
            <Link to="/works/$id" params={{ id: String(entry.work_id) }} className="min-w-0 flex-1 truncate hover:text-accent">
              {[entry.artist, entry.title].filter(Boolean).join(" - ")}
            </Link>
            <span className="shrink-0 text-xs tabular-nums text-ink-muted">{entry.release_date.slice(0, 4)}</span>
          </li>
        ))}
      </ul>
    </Card>
  );
}
