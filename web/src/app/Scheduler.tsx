import { t, type MessageKey } from "@/lib/i18n";
import { PageHeader } from "@/ui/PageHeader";
import { useState } from "react";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Pause, Play, Plus, X } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { problemText } from "@/lib/useNotifications";
import { isTierVisible, useTier } from "@/lib/useTier";
import { SubTabs } from "@/ui/SubTabs";
import { SafeModeBanner } from "./SafeModeBanner";
import { ToolbarSort } from "@/ui/Toolbar";

import { formatRuntime, greenLimit, heatColor, heatSlots, parseSortKey, poolLoad, slotOf, sortRunning, sortTasks, type RunningSortKey, type SortDirection, type SortKey } from "./schedulerLoad";
import { Failed, ReadFailed } from "@/ui/Failed";

type Schedule = components["schemas"]["Schedule"];
type RunningJob = components["schemas"]["RunningJob"];
type BackupRetention = components["schemas"]["BackupRetention"];

/** A cadence expressed the way a person thinks about it, not as a five-field cron string (asked
 *  for 2026-09-11, Jellyfin's trigger editor as the reference; weekly and monthly 2026-09-19).
 *  Anything else stays editable as "Advanced" rather than becoming unrepresentable. */
type Trigger =
  | { mode: "minutes"; minutes: number }
  | { mode: "hours"; hours: number; minute: number }
  | { mode: "daily"; hour: number; minute: number }
  | { mode: "weekly"; weekday: number; hour: number; minute: number }
  | { mode: "monthly"; day: number; hour: number; minute: number }
  | { mode: "advanced"; cadence: string };

const WEEKDAYS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];

const number = /^\d+$/;

export function parseCadence(cadence: string): Trigger {
  const fields = cadence.trim().split(/\s+/);
  if (fields.length !== 5) return { mode: "advanced", cadence };
  const [minute, hour, dayOfMonth, month, dayOfWeek] = fields as [string, string, string, string, string];
  if (month !== "*") return { mode: "advanced", cadence };

  // A bare "*" is every minute: Check Downloads' own default read as "Advanced" (2026-09-25).
  const everyMinutes = minute === "*" ? ["*", "1"] : /^\*\/(\d+)$/.exec(minute);
  if (everyMinutes && hour === "*" && dayOfMonth === "*" && dayOfWeek === "*") {
    return { mode: "minutes", minutes: Number(everyMinutes[1]) };
  }
  if (!number.test(minute)) return { mode: "advanced", cadence };
  const at = { minute: Number(minute) };
  if (dayOfMonth === "*" && dayOfWeek === "*") {
    if (hour === "*") return { mode: "hours", hours: 1, ...at };
    const everyHours = /^\*\/(\d+)$/.exec(hour);
    if (everyHours) return { mode: "hours", hours: Number(everyHours[1]), ...at };
    if (number.test(hour)) return { mode: "daily", hour: Number(hour), ...at };
  }
  if (!number.test(hour)) return { mode: "advanced", cadence };
  if (dayOfMonth === "*" && /^[0-6]$/.test(dayOfWeek)) {
    return { mode: "weekly", weekday: Number(dayOfWeek), hour: Number(hour), ...at };
  }
  if (dayOfWeek === "*" && number.test(dayOfMonth)) {
    return { mode: "monthly", day: Number(dayOfMonth), hour: Number(hour), ...at };
  }
  return { mode: "advanced", cadence };
}

function cadenceOf(trigger: Trigger): string {
  switch (trigger.mode) {
    case "minutes":
      return `*/${trigger.minutes} * * * *`;
    case "hours":
      return trigger.hours === 1 ? `${trigger.minute} * * * *` : `${trigger.minute} */${trigger.hours} * * *`;
    case "daily":
      return `${trigger.minute} ${trigger.hour} * * *`;
    case "weekly":
      return `${trigger.minute} ${trigger.hour} * * ${trigger.weekday}`;
    case "monthly":
      return `${trigger.minute} ${trigger.hour} ${trigger.day} * *`;
    case "advanced":
      return trigger.cadence;
  }
}

const clock = (hour: number, minute: number) =>
  `${String(hour).padStart(2, "0")}:${String(minute).padStart(2, "0")}`;

function describeTrigger(trigger: Trigger): string {
  switch (trigger.mode) {
    case "minutes":
      return trigger.minutes === 1 ? t("scheduler.everyMinute") : t("scheduler.everyMinutes2", { minutes: trigger.minutes });
    case "hours": {
      const past = trigger.minute === 0 ? "on the hour" : `at :${String(trigger.minute).padStart(2, "0")}`;
      return trigger.hours === 1 ? t("scheduler.everyHour", { past }) : t("scheduler.everyHours2", { hours: trigger.hours, past });
    }
    case "daily":
      return t("scheduler.dailyAt2", { hour: clock(trigger.hour, trigger.minute) });
    case "weekly":
      return `${WEEKDAYS[trigger.weekday]}s at ${clock(trigger.hour, trigger.minute)}`;
    case "monthly":
      return t("scheduler.dayOfEachMonthAt", { day: trigger.day, hour: clock(trigger.hour, trigger.minute) });
    case "advanced":
      return trigger.cadence;
  }
}

const CATEGORIES: readonly { id: Schedule["category"]; label: string }[] = [
  { id: "library", label: t("addDialog.library") },
  { id: "metadata", label: t("mediaServers.useMetadata") },
  { id: "downloads", label: t("dashboard.section.downloads") },
  { id: "statistics", label: t("nav.statistics") },
  { id: "maintenance", label: t("databaseSettings.maintenance") },
];

/** todo 4.19, ADR-59: every periodic action this process runs, made visible
 *  and runnable from the interface -- seven schedules existed with no
 *  screen before this. Run now is also what closes todo 4.8's own
 *  "trigger a scan, a probe sweep or a metadata refresh from the interface". */
export function SchedulerPage() {
  const tier = useTier();
  return (
    <div className="h-full overflow-y-auto">
      <div className="mx-auto flex max-w-5xl flex-col gap-6 p-6">
        <header className="flex flex-col gap-1">
          <PageHeader title={t("systemStatistics.tab.scheduler")} />
        </header>
        <SafeModeBanner />
        <Scheduler />
        {isTierVisible(tier, "expert") && <PoolSizesEditor />}
      </div>
    </div>
  );
}

const DAY_ORDER = [1, 2, 3, 4, 5, 6, 0];

/** What ran when: the last seven days hour by hour, white when idle, green to red by the run time of the hour's jobs. */
function useTaskHistory() {
  return useQuery({
    queryKey: ["task-history"],
    queryFn: () => ok(api.GET("/schedules/history")),
    refetchInterval: 60_000,
    retry: false,
  });
}

/** The five longest single runs of the last seven days: which task, when it began, how long, and how it ended. */
function LongestRuns() {
  const history = useTaskHistory();
  if (history.isError && !history.data) return null;
  const runs = history.data?.longest_runs ?? [];
  return (
    <section className="flex flex-col gap-2" aria-label={t("scheduler.longestRuns")}>
      <h2 className="text-sm font-medium">{t("scheduler.longestRuns")}</h2>
      {runs.length === 0 ? (
        <p className="text-xs text-ink-muted">{t("scheduler.noRuns")}</p>
      ) : (
        <ol className="flex flex-col gap-1 text-xs">
          {runs.map((run) => (
            <li key={`${run.job_type}:${run.started_at}`} className="flex flex-wrap items-baseline gap-x-3 rounded-md border border-border-subtle px-2 py-1">
              <span className="font-medium text-ink">{run.name}</span>
              <span className="text-ink-muted">{new Date(run.started_at * 1000).toLocaleString([], { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" })}</span>
              <span className="tabular-nums text-ink">{formatRuntime(run.duration_seconds * 1000)}</span>
              <span className="text-ink-muted">{t(`scheduler.run.${run.outcome}` as MessageKey)}</span>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}

/** What the scheduler is doing: the week's heat map, the longest runs and what runs now; shown under Settings > Scheduler and Statistics. */
export function SchedulerOverview() {
  return (
    <div className="flex flex-col gap-6">
      <Heatmap />
      <LongestRuns />
      <RunningJobs />
    </div>
  );
}

function Heatmap() {
  const [active, setActive] = useState<number | null>(null);
  const history = useTaskHistory();
  if (history.isError && !history.data) return <ReadFailed error={history.error} />;
  const slots = heatSlots(history.data?.hours ?? []);
  const runtimes = slots.map((slot) => slot?.runtimeMs ?? 0);
  const busiest = Math.max(0, ...runtimes);
  const green = greenLimit(runtimes);
  const current = slotOf(new Date());
  const describe = (slot: number) => {
    const here = slots[slot];
    const when = here ? new Date(here.hourStart * 1000) : null;
    const label = `${WEEKDAYS[Math.floor(slot / 24)]} ${String(slot % 24).padStart(2, "0")}:00${when ? ` (${when.toLocaleDateString([], { day: "numeric", month: "short" })})` : ""}${slot === current ? ", this hour" : ""}`;
    return !here || here.runtimeMs <= 0
      ? `${label}: nothing ran`
      : `${label}, ${here.names.length} ${here.names.length === 1 ? "kind of job" : "kinds of job"}, ${formatRuntime(here.runtimeMs)} total: ${here.names.join(", ")}`;
  };
  return (
    <section className="flex flex-col gap-2" aria-label={t("scheduler.scheduleHeatmap")}>
      <p className="text-xs text-ink-muted">
        {t("scheduler.runTimePerHourOver")}
      </p>
      <div className="overflow-x-auto">
        <table className="border-separate border-spacing-0.5 text-[10px] text-ink-muted">
          <thead>
            <tr>
              <th />
              {Array.from({ length: 24 }, (_, hour) => (
                <th key={hour} className="w-6 font-normal">
                  {hour % 3 === 0 ? hour : ""}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {DAY_ORDER.map((weekday) => (
              <tr key={weekday}>
                <th className="pr-2 text-right font-normal">{WEEKDAYS[weekday]!.slice(0, 3)}</th>
                {Array.from({ length: 24 }, (_, hour) => {
                  const slot = weekday * 24 + hour;
                  return (
                    <td
                      key={hour}
                      tabIndex={0}
                      aria-label={describe(slot)}
                      aria-current={slot === current ? "time" : undefined}
                      onMouseEnter={() => setActive(slot)}
                      onMouseLeave={() => setActive(null)}
                      onFocus={() => setActive(slot)}
                      onBlur={() => setActive(null)}
                      className="h-5 w-6 rounded-sm border border-border-subtle focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-accent"
                      title={describe(slot)}
                      // An outline is drawn inside the box without moving it, so the grid keeps its size and lines.
                      style={{ background: heatColor(runtimes[slot]!, busiest, green), ...(slot === current ? { outline: "2px solid #000", outlineOffset: "-2px" } : {}) }}
                    />
                  );
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <p role="status" className="min-h-8 rounded-md border border-border-subtle bg-surface px-2 py-1 text-xs text-ink">
        {active === null ? t("scheduler.hoverOrFocusAnHour") : describe(active)}
      </p>
      <div className="flex items-center gap-2 text-xs text-ink-muted" role="group" aria-label={t("scheduler.legend")}>
        <span className="size-3 rounded-sm border border-border-subtle bg-white" aria-hidden />
        <span>{t("scheduler.nothingRan")}</span>
        <span className="ml-2">{t("scheduler.light")}</span>
        <span
          aria-hidden
          className="h-3 w-24 rounded-sm border border-border-subtle"
          style={{ background: "linear-gradient(to right, hsl(120 75% 50%), hsl(120 75% 50%) 20%, hsl(60 75% 50%) 60%, hsl(0 75% 50%))" }}
        />
        <span>{t("scheduler.busiestHourGreenUpTo", { busiest: formatRuntime(busiest), green: formatRuntime(green) })}</span>
      </div>
    </section>
  );
}

const RUNNING_SORTS: readonly { key: RunningSortKey; label: string }[] = [
  { key: "runtime", label: t("external.fact.runtime_min") },
  { key: "started", label: t("scheduler.startTime") },
  { key: "remaining", label: t("scheduler.remainingTime") },
  { key: "cpu", label: t("scheduler.cpuLoad") },
  { key: "io", label: t("scheduler.ioLoad") },
];

const LOAD_WORDS = ["none", "low", "medium", "high"];

function formatSpan(seconds: number): string {
  const minutes = Math.floor(seconds / 60);
  if (minutes < 1) return "under 1 min";
  if (minutes < 60) return `${minutes} min`;
  const hours = Math.floor(minutes / 60);
  return minutes % 60 === 0 ? `${hours} h` : `${hours} h ${minutes % 60} min`;
}

/** Every job running now, oldest start first: the live counterpart of the heatmap above it. */
function RunningJobs() {
  const [sort, setSort] = useState<RunningSortKey>("runtime");
  const [direction, setDirection] = useState<SortDirection>("asc");
  const activity = useQuery({
    queryKey: ["activity"],
    queryFn: async () => (await ok(api.GET("/system/activity"))).running,
    refetchInterval: 3_000,
    retry: false,
  });
  const jobs = sortRunning(activity.data ?? [], sort, direction);
  return (
    <section className="flex flex-col gap-2" aria-label={t("scheduler.runningNow")}>
      <h2 className="text-sm font-medium">{t("scheduler.runningNow")}</h2>
      <div className="flex flex-wrap items-center gap-2 text-xs">
        <ToolbarSort
          sort={sort}
          descending={direction === "desc"}
          choices={RUNNING_SORTS.map(({ key, label }) => [key, label] as const)}
          onSort={(key) => setSort(key as RunningSortKey)}
          onTurn={() => setDirection(direction === "asc" ? "desc" : "asc")}
        />
      </div>
      {activity.isError && !activity.data ? (
        <ReadFailed error={activity.error} />
      ) : jobs.length === 0 ? (
        <p className="rounded-lg border border-border-subtle bg-surface p-3 text-xs text-ink-muted">{t("scheduler.nothingIsRunning")}</p>
      ) : (
        <ul className="flex flex-col gap-2">
          {jobs.map((job) => (
            <RunningJobRow key={job.job_id} job={job} now={activity.dataUpdatedAt} />
          ))}
        </ul>
      )}
      <p className="text-xs text-ink-muted">{t("scheduler.cpuAndIoLoadAre")}</p>
    </section>
  );
}

function RunningJobRow({ job, now }: { job: RunningJob; now: number }) {
  const started = new Date(job.started_at);
  const runningFor = Math.max(0, Math.round((now - started.getTime()) / 1000));
  const known = job.total != null && job.total >= job.done;
  const percent = known && job.total! > 0 ? Math.min(100, (job.done / job.total!) * 100) : null;
  const progress = known ? `${job.done.toLocaleString()}/${job.total!.toLocaleString()}` : job.done > 0 ? `${job.done.toLocaleString()} done` : "working";
  return (
    <li className="flex flex-col gap-1.5 rounded-lg border border-border-subtle bg-surface p-3">
      <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1 text-xs text-ink-muted">
        <span className="text-sm font-medium text-ink">{job.name}</span>
        {job.subject && <span className="min-w-0 max-w-full truncate text-ink" title={job.subject}>{job.subject}</span>}
        <span>{progress}</span>
        <span>{t("scheduler.runningFor", { runningFor: formatSpan(runningFor) })}</span>
        <span>{job.eta_seconds != null ? t("scheduler.left", { eta_seconds: formatSpan(job.eta_seconds) }) : t("scheduler.timeLeftUnknown")}</span>
        <span>{t("scheduler.since", { started: started.toLocaleString([], { hour: "2-digit", minute: "2-digit", ...(runningFor > 12 * 3600 ? { month: "short", day: "numeric" } : {}) }) })}</span>
        <span>
          {t("scheduler.cpuIo", { value: LOAD_WORDS[poolLoad(job.pool, "cpu")] ?? "", value2: LOAD_WORDS[poolLoad(job.pool, "io")] ?? "" })}
        </span>
      </div>
      {percent !== null && (
        <div role="progressbar" aria-label={t("scheduler.progress", { name: job.name })} aria-valuenow={Math.round(percent)} aria-valuemin={0} aria-valuemax={100} className="h-1.5 overflow-hidden rounded-full bg-border-subtle">
          <div className="h-full bg-accent" style={{ width: `${percent}%` }} />
        </div>
      )}
    </li>
  );
}

const SORT_CHOICES: readonly (readonly [SortKey, string])[] = [
  ["name", "Name"],
  ["next", t("scheduler.nextRun")],
  ["last", t("scheduler.lastRun")],
  ["duration", t("scheduler.lastDuration")],
];

/** Sort control for a task list, as the libraries have it; the choice lives in the address (`?sort=&dir=`). */
function SortBar({ sort, direction }: { sort: SortKey; direction: SortDirection }) {
  const navigate = useNavigate();
  const change = (next: { sort?: SortKey; dir?: SortDirection }) =>
    void navigate({ to: ".", replace: true, search: (previous: Record<string, unknown>) => ({ ...previous, ...next }) });
  return (
    <div className="flex flex-wrap items-center gap-2 text-xs">
      <ToolbarSort
        sort={sort}
        descending={direction === "desc"}
        choices={SORT_CHOICES}
        onSort={(key) => change({ sort: parseSortKey(key) ?? "name" })}
        onTurn={() => change({ dir: direction === "asc" ? "desc" : "asc" })}
      />
    </div>
  );
}

export function Scheduler() {
  const queryClient = useQueryClient();
  const tier = useTier();
  const search = useSearch({ strict: false }) as { sort?: string; dir?: string };
  const schedules = useQuery({
    queryKey: ["schedules"],
    queryFn: () => ok(api.GET("/schedules")),
    refetchInterval: 15_000,
  });

  const invalidate = () => queryClient.invalidateQueries({ queryKey: ["schedules"] });

  const update = useMutation({
    mutationFn: async (args: { key: string; cadences?: string[]; enabled?: boolean; paused?: boolean }) => {
      await ok(api.PATCH("/schedules/{key}", {
        params: { path: { key: args.key } },
        body: { cadences: args.cadences, enabled: args.enabled, paused: args.paused },
      }));
    },
    meta: { handlesErrors: true },
    onSuccess: invalidate,
  });

  const pauseAll = useMutation({
    mutationFn: async (paused: boolean) => {
      await ok(api.PUT("/schedules/paused", { body: { paused } }));
    },
    meta: { handlesErrors: true },
    onSuccess: invalidate,
  });

  const run = useMutation({
    mutationFn: async (args: { key: string; full?: boolean }) => {
      await ok(api.POST("/schedules/{key}/run", {
        params: { path: { key: args.key }, query: args.full ? { full: true } : undefined },
      }));
    },
    meta: { handlesErrors: true },
    onSuccess: invalidate,
  });

  if (schedules.isError) return <ReadFailed error={schedules.error} />;
  const visible = (schedules.data ?? []).filter((schedule) => isTierVisible(tier, schedule.tier));

  const sort = parseSortKey(search.sort) ?? "name";
  const direction: SortDirection = search.dir === "desc" ? "desc" : "asc";

  const allPaused = (schedules.data ?? []).some((schedule) => schedule.paused_by_all);
  const pauseBar = (
    <div className="flex flex-wrap items-center gap-2 text-xs text-ink-muted">
      <button
        type="button"
        onClick={() => pauseAll.mutate(!allPaused)}
        disabled={pauseAll.isPending}
        className="flex shrink-0 items-center gap-1 rounded-md border border-border-subtle px-2 py-1 hover:text-ink
                   disabled:opacity-50 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
      >
        {allPaused ? <Play aria-hidden className="size-3.5" /> : <Pause aria-hidden className="size-3.5" />}
        {allPaused ? t("scheduler.resumeAllTasks") : t("scheduler.pauseAllTasks")}
      </button>
      {allPaused && <span>{t("scheduler.everyTaskIsPausedRunning")}</span>}
      {pauseAll.isError && <span className="text-danger">{problemText(pauseAll.error)}</span>}
    </div>
  );

  const categoryTab = (category: (typeof CATEGORIES)[number]) => {
    const tasks = sortTasks(
      visible.filter((schedule) => schedule.category === category.id),
      sort,
      direction,
    );
    return (
      <section className="flex flex-col gap-3">
        {pauseBar}
        <p className="text-xs text-ink-muted">
          {t("scheduler.aTaskCanRunAtSeveral")}
        </p>
        <SortBar sort={sort} direction={direction} />
        <ul className="flex flex-col gap-2">
          {tasks.map((schedule) => (
            <ScheduleRow
              key={`${schedule.key}:${schedule.cadences.join("|")}`}
              schedule={schedule}
              onSaveCadences={(cadences) => update.mutate({ key: schedule.key, cadences })}
              onToggleEnabled={() => update.mutate({ key: schedule.key, enabled: !schedule.enabled })}
              onToggleStartup={() => update.mutate({ key: schedule.key, cadences: withStartup(schedule.cadences, !schedule.cadences.includes(STARTUP)) })}
              onTogglePaused={() => update.mutate({ key: schedule.key, paused: !schedule.paused })}
              onRunNow={() => run.mutate({ key: schedule.key })}
              onRunFull={() => run.mutate({ key: schedule.key, full: true })}
              busy={update.isPending || run.isPending}
            />
          ))}
        </ul>
        {(update.isError || run.isError) && <p className="text-xs text-danger">{problemText(update.error ?? run.error)}</p>}
      </section>
    );
  };

  return (
    <SubTabs
      tabs={[
        { key: "overview", label: t("tab.overview"), content: (
            <div className="flex flex-col gap-6">
              {pauseBar}
              <SchedulerOverview />
            </div>
          ),
        },
        ...CATEGORIES.map((category) => ({
          key: category.id,
          label: category.label,
          hidden: !visible.some((schedule) => schedule.category === category.id),
          content: categoryTab(category),
        })),
      ]}
    />
  );
}

// The schedule that fires once when Solarr starts, listed among the cron expressions.
const STARTUP = "startup";

export function withStartup(cadences: string[], on: boolean): string[] {
  const timed = cadences.filter((cadence) => cadence !== STARTUP);
  return on ? [STARTUP, ...timed] : timed;
}

function ScheduleRow({
  schedule,
  onSaveCadences,
  onToggleEnabled,
  onToggleStartup,
  onTogglePaused,
  onRunNow,
  onRunFull,
  busy,
}: {
  schedule: Schedule;
  onSaveCadences: (cadences: string[]) => void;
  onToggleEnabled: () => void;
  onToggleStartup: () => void;
  onTogglePaused: () => void;
  onRunNow: () => void;
  onRunFull: () => void;
  busy: boolean;
}) {
  const startup = schedule.cadences.includes(STARTUP);
  const timed = schedule.cadences.filter((cadence) => cadence !== STARTUP);
  const [triggers, setTriggers] = useState<Trigger[]>(() => timed.map(parseCadence));
  const cadences = triggers.map(cadenceOf);
  const dirty = cadences.join("|") !== timed.join("|");

  return (
    <li className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-3">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{schedule.name}</span>
        <span className="rounded-full border border-border-subtle px-1.5 py-px text-[0.6875rem] text-ink-muted">
          {schedule.tier}
        </span>
        {schedule.last_outcome && (
          <span
            className={`rounded-full border px-1.5 py-px text-[0.6875rem] ${
              schedule.last_outcome === "error"
                ? "border-danger text-danger"
                : "border-border-subtle text-ink-muted"
            }`}
          >
            {schedule.last_outcome}
          </span>
        )}

        {schedule.paused && (
          <span className="rounded-full border border-warn px-1.5 py-px text-[0.6875rem] text-warn">
            {t("scheduler.paused", { value: schedule.held_jobs > 0 ? t("scheduler.waiting", { held_jobs: schedule.held_jobs }) : "" })}
          </span>
        )}
        <button
          type="button"
          onClick={onTogglePaused}
          disabled={busy || schedule.paused_by_all}
          title={
            schedule.paused_by_all
              ? t("scheduler.allPausedHint")
              : schedule.paused
                ? t("scheduler.letsTheTaskSJobs")
                : t("scheduler.stopsTheTaskSRunning")
          }
          className="ml-auto flex shrink-0 items-center gap-1 rounded-md border border-border-subtle
                     px-2 py-1 text-xs text-ink-muted hover:text-ink disabled:opacity-50
                     focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
        >
          {schedule.paused ? <Play aria-hidden className="size-3.5" /> : <Pause aria-hidden className="size-3.5" />}
          {schedule.paused ? t("player.resume") : t("player.pause")}
        </button>
        {schedule.supports_full && (
          <button
            type="button"
            onClick={onRunFull}
            disabled={busy || schedule.paused}
            title={t("scheduler.reReadsEveryDirectoryRegardlessOf")}
            className="flex shrink-0 items-center gap-1 rounded-md border border-border-subtle
                       px-2 py-1 text-xs text-ink-muted hover:text-ink disabled:opacity-50
                       focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
          >
            <Play aria-hidden className="size-3.5" />
            {t("scheduler.fullRescan")}
          </button>
        )}
        <button
          type="button"
          onClick={onRunNow}
          disabled={busy || schedule.paused}
          className="flex shrink-0 items-center gap-1 rounded-md border border-border-subtle
                     px-2 py-1 text-xs text-ink-muted hover:text-ink disabled:opacity-50
                     focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
        >
          <Play aria-hidden className="size-3.5" />
          {t("importLists.runNow")}
        </button>
      </div>

      <div className="flex flex-wrap items-center gap-3 text-xs text-ink-muted">
        <label className="flex items-center gap-1.5">
          <input
            type="checkbox"
            checked={schedule.enabled}
            disabled={busy}
            onChange={onToggleEnabled}
            className="size-3.5"
          />
          {t("scheduler.enabled")}
        </label>

        <span className="ml-auto">
          {schedule.last_run_at
            ? `last ran ${new Date(schedule.last_run_at).toLocaleString()}` +
              (schedule.last_duration_ms !== undefined ? ` (${formatRuntime(schedule.last_duration_ms)})` : "")
            : t("scheduler.neverRun")}
          {schedule.next_run_at && t("scheduler.next", { value: new Date(schedule.next_run_at).toLocaleString() })}
        </span>
      </div>

      <div className="flex flex-col gap-1.5 text-xs text-ink-muted">
        {startup && (
          <span className="flex flex-wrap items-center gap-1.5">
            <span className="rounded-md border border-border-subtle bg-canvas px-2 py-0.5 text-ink">{t("scheduler.atStartup")}</span>
            <button
              type="button"
              aria-label={t("scheduler.removeScheduleAtStartup")}
              disabled={busy || timed.length === 0}
              onClick={onToggleStartup}
              className="rounded p-0.5 text-ink-muted hover:text-danger disabled:opacity-50"
            >
              <X aria-hidden className="size-3.5" />
            </button>
          </span>
        )}
        {triggers.map((trigger, index) => (
          <span key={index} className="flex flex-wrap items-center gap-1.5">
            <TriggerEditor
              trigger={trigger}
              busy={busy}
              onChange={(next) => setTriggers(triggers.map((entry, at) => (at === index ? next : entry)))}
            />
            {(triggers.length > 1 || startup) && (
              <button
                type="button"
                aria-label={t("scheduler.removeSchedule", { trigger: describeTrigger(trigger) })}
                disabled={busy}
                onClick={() => setTriggers(triggers.filter((_, at) => at !== index))}
                className="rounded p-0.5 text-ink-muted hover:text-danger disabled:opacity-50"
              >
                <X aria-hidden className="size-3.5" />
              </button>
            )}
          </span>
        ))}
        <span className="flex items-center gap-2">
          <button
            type="button"
            disabled={busy || triggers.length >= 12}
            onClick={() => setTriggers([...triggers, { mode: "daily", hour: 12, minute: 0 }])}
            className="flex w-fit items-center gap-1 rounded-md border border-border-subtle px-2 py-0.5
                       hover:text-ink disabled:opacity-50"
          >
            <Plus aria-hidden className="size-3.5" />
            {t("scheduler.addATime")}
          </button>
          {!startup && (
            <button
              type="button"
              disabled={busy}
              onClick={onToggleStartup}
              title={t("scheduler.alsoRunOnceWhenever")}
              className="flex w-fit items-center gap-1 rounded-md border border-border-subtle px-2 py-0.5
                         hover:text-ink disabled:opacity-50"
            >
              <Plus aria-hidden className="size-3.5" />
              {t("scheduler.addAtStartup")}
            </button>
          )}
          {dirty && (
            <>
              <button
                type="button"
                onClick={() => onSaveCadences(withStartup(cadences, startup))}
                disabled={busy}
                className="rounded-md bg-accent-fill px-2 py-0.5 text-accent-ink disabled:opacity-50
                           focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
              >
                {t("mediaServers.save")}
              </button>
              <button
                type="button"
                onClick={() => setTriggers(timed.map(parseCadence))}
                disabled={busy}
                className="rounded-md border border-border-subtle px-2 py-0.5 hover:text-ink"
              >
                {t("discover.undo")}
              </button>
            </>
          )}
          {timed.join("|") !== schedule.default_cadence && !dirty && (
            <button
              type="button"
              onClick={() => onSaveCadences(withStartup([schedule.default_cadence], startup))}
              disabled={busy}
              title={describeTrigger(parseCadence(schedule.default_cadence))}
              className="rounded-md border border-border-subtle px-2 py-0.5 hover:text-ink"
            >
              {t("scheduler.resetToDefault")}
            </button>
          )}
        </span>
      </div>

      {schedule.last_outcome === "error" && schedule.last_error && (
        <p className="text-xs text-danger">{schedule.last_error}</p>
      )}
    </li>
  );
}

const triggerInputStyle =
  "rounded-md border border-border-subtle bg-canvas px-1.5 py-1 text-xs text-ink " +
  "focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent";

/** One trigger's editor; "Advanced" edits the raw cron expression for any shape the others cannot show. */
function TriggerEditor({
  trigger,
  onChange,
  busy,
}: {
  trigger: Trigger;
  onChange: (trigger: Trigger) => void;
  busy: boolean;
}) {
  return (
    <span className="flex flex-wrap items-center gap-1.5">
      <select
        value={trigger.mode}
        disabled={busy}
        onChange={(event) => {
          const mode = event.target.value as Trigger["mode"];
          switch (mode) {
            case "minutes":
              onChange({ mode, minutes: 15 });
              break;
            case "hours":
              onChange({ mode, hours: 1, minute: 0 });
              break;
            case "daily":
              onChange({ mode, hour: 3, minute: 0 });
              break;
            case "weekly":
              onChange({ mode, weekday: 0, hour: 3, minute: 0 });
              break;
            case "monthly":
              onChange({ mode, day: 1, hour: 3, minute: 0 });
              break;
            case "advanced":
              onChange({ mode, cadence: cadenceOf(trigger) });
              break;
          }
        }}
        className={triggerInputStyle}
      >
        <option value="minutes">{t("scheduler.everyMinutes")}</option>
        <option value="hours">{t("scheduler.everyHours")}</option>
        <option value="daily">{t("scheduler.dailyAt")}</option>
        <option value="weekly">{t("scheduler.weeklyOn")}</option>
        <option value="monthly">{t("scheduler.monthlyOnDay")}</option>
        <option value="advanced">{t("scheduler.advancedCron")}</option>
      </select>

      {trigger.mode === "minutes" && (
        <input
          type="number"
          min={1}
          max={59}
          value={trigger.minutes}
          disabled={busy}
          onChange={(event) => onChange({ mode: "minutes", minutes: Number(event.target.value) || 1 })}
          className={`${triggerInputStyle} w-16`}
        />
      )}
      {trigger.mode === "hours" && (
        <>
          <input
            type="number"
            min={1}
            max={23}
            aria-label={t("scheduler.hoursBetweenRuns")}
            value={trigger.hours}
            disabled={busy}
            onChange={(event) => onChange({ ...trigger, hours: Number(event.target.value) || 1 })}
            className={`${triggerInputStyle} w-16`}
          />
          {t("scheduler.atMinute")}
          <input
            type="number"
            min={0}
            max={59}
            aria-label={t("scheduler.minutePastTheHour")}
            value={trigger.minute}
            disabled={busy}
            onChange={(event) => onChange({ ...trigger, minute: Math.min(59, Number(event.target.value) || 0) })}
            className={`${triggerInputStyle} w-16`}
          />
        </>
      )}
      {trigger.mode === "weekly" && (
        <select
          aria-label={t("scheduler.dayOfTheWeek")}
          value={trigger.weekday}
          disabled={busy}
          onChange={(event) => onChange({ ...trigger, weekday: Number(event.target.value) })}
          className={triggerInputStyle}
        >
          {WEEKDAYS.map((day, index) => (
            <option key={day} value={index}>
              {day}
            </option>
          ))}
        </select>
      )}
      {trigger.mode === "monthly" && (
        <input
          type="number"
          min={1}
          max={28}
          aria-label={t("scheduler.dayOfTheMonth")}
          title={t("scheduler.upToThe28th")}
          value={trigger.day}
          disabled={busy}
          onChange={(event) =>
            onChange({ ...trigger, day: Math.min(28, Math.max(1, Number(event.target.value) || 1)) })
          }
          className={`${triggerInputStyle} w-16`}
        />
      )}
      {(trigger.mode === "daily" || trigger.mode === "weekly" || trigger.mode === "monthly") && (
        <input
          type="time"
          aria-label={t("scheduler.timeOfDay")}
          value={clock(trigger.hour, trigger.minute)}
          disabled={busy}
          onChange={(event) => {
            const [hour, minute] = event.target.value.split(":").map(Number);
            onChange({ ...trigger, hour: hour || 0, minute: minute || 0 });
          }}
          className={triggerInputStyle}
        />
      )}
      {trigger.mode === "advanced" && (
        <input
          value={trigger.cadence}
          disabled={busy}
          onChange={(event) => onChange({ mode: "advanced", cadence: event.target.value })}
          placeholder="* * * * *"
          className={`${triggerInputStyle} font-mono`}
        />
      )}
      <span className="text-ink-muted">{describeTrigger(trigger)}</span>
    </span>
  );
}

/** The Clean old backups rule: the newest N, or everything younger than N days (asked for 2026-09-19). */
export function BackupRetentionEditor() {
  const queryClient = useQueryClient();
  const saved = useQuery({
    queryKey: ["settings", "backups"],
    queryFn: () => ok(api.GET("/settings/backups")),
  });
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (body: BackupRetention) => {
      await ok(api.PUT("/settings/backups", { body }));
    },
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["settings", "backups"] }),
  });
  const [draft, setDraft] = useState<BackupRetention | null>(null);

  if (saved.isError && !saved.data) return <ReadFailed error={saved.error} />;
  if (!saved.data) return null;
  const current = draft ?? saved.data;
  const dirty =
    draft !== null &&
    (draft.mode !== saved.data.mode ||
      draft.keep_count !== saved.data.keep_count ||
      draft.keep_days !== saved.data.keep_days);

  return (
    <div className="flex flex-wrap items-center gap-1.5 text-xs text-ink-muted">
      {t("duplicates.keep")}
      <select
        aria-label={t("scheduler.keepBackupsBy")}
        value={current.mode}
        disabled={save.isPending}
        onChange={(event) => setDraft({ ...current, mode: event.target.value as BackupRetention["mode"] })}
        className={triggerInputStyle}
      >
        <option value="count">{t("scheduler.theLast")}</option>
        <option value="days">{t("scheduler.theBackupsOfTheLast")}</option>
      </select>
      {current.mode === "count" ? (
        <>
          <input
            type="number"
            min={3}
            max={1000}
            aria-label={t("scheduler.backupsToKeep")}
            value={current.keep_count}
            disabled={save.isPending}
            onChange={(event) => setDraft({ ...current, keep_count: Number(event.target.value) || 3 })}
            className={`${triggerInputStyle} w-16`}
          />
          {t("scheduler.backups")}
        </>
      ) : (
        <>
          <input
            type="number"
            min={1}
            max={3650}
            aria-label={t("scheduler.daysToKeepBackups")}
            value={current.keep_days}
            disabled={save.isPending}
            onChange={(event) => setDraft({ ...current, keep_days: Number(event.target.value) || 1 })}
            className={`${triggerInputStyle} w-16`}
          />
          {t("scheduler.daysAndAlwaysTheNewest3")}
        </>
      )}
      {dirty && (
        <>
          <button
            type="button"
            onClick={() => save.mutate(current, { onSuccess: () => setDraft(null) })}
            disabled={save.isPending}
            className="rounded-md bg-accent-fill px-2 py-0.5 text-accent-ink disabled:opacity-50
                       focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
          >
            {t("mediaServers.save")}
          </button>
          <button
            type="button"
            onClick={() => setDraft(null)}
            disabled={save.isPending}
            className="rounded-md border border-border-subtle px-2 py-0.5 hover:text-ink"
          >
            {t("discover.undo")}
          </button>
        </>
      )}
      {save.isError && <Failed error={save.error} inline className="text-danger">{t("scheduler.refusedAtLeastBackups")}</Failed>}
    </div>
  );
}

/** How many workers each sizable job pool runs; a change applies at the next start. */
function PoolSizesEditor() {
  const queryClient = useQueryClient();
  const saved = useQuery({ queryKey: ["scheduler", "pools"], queryFn: () => ok(api.GET("/scheduler/pools")) });
  const save = useMutation({
    mutationFn: (body: components["schemas"]["PoolSize"]) => ok(api.PUT("/scheduler/pools", { body })),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["scheduler", "pools"] }),
  });
  if (saved.isError && !saved.data) return <ReadFailed error={saved.error} />;
  if (!saved.data) return null;
  return (
    <section className="flex flex-col gap-2" aria-label={t("scheduler.poolSizes")}>
      <h2 className="text-sm font-medium">{t("scheduler.poolSizes")}</h2>
      <p className="text-xs text-ink-muted">{t("scheduler.poolSizesHelp")}</p>
      <div className="flex flex-wrap gap-3 text-xs text-ink-muted">
        {saved.data.pools.map((pool) => (
          <label key={pool.pool} className="flex items-center gap-1.5">
            {pool.pool}
            <input
              type="number"
              min={1}
              max={32}
              defaultValue={pool.size}
              aria-label={pool.pool}
              disabled={save.isPending}
              onBlur={(event) => {
                const size = Math.max(1, Math.min(32, Number(event.target.value) || pool.default));
                if (size !== pool.size) save.mutate({ pool: pool.pool, size, default: pool.default });
              }}
              className={`${triggerInputStyle} w-16`}
            />
          </label>
        ))}
      </div>
    </section>
  );
}
