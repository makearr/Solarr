import { t } from "@/lib/i18n";
import { useState } from "react";
import { Link, useSearch } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronLeft, ChevronRight } from "lucide-react";

import { api, API_PREFIX, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { useNarrow } from "@/list/useNarrow";
import { useLibraries } from "@/lib/resources";
import { addDays, DayView, DaysView, entryKey, entryTarget, isoDate, MonthView, parseIso, weekStart, wednesdayStart } from "./CalendarViews";
import { PageHeader } from "@/ui/PageHeader";
import { NewReleases } from "./NewReleases";
import { copyText } from "@/lib/copyText";
import { useConfirm } from "@/ui/useConfirm";
import { Message } from "@/ui/Message";

type CalendarEntry = components["schemas"]["CalendarEntry"];

const WINDOWS = [
  { label: t("calendar.thisMonth"), back: 0, forward: 31 },
  { label: t("calendar.30Days"), back: 30, forward: 30 },
  { label: t("calendar.90Days"), back: 90, forward: 90 },
] as const;

const MONTHS = ["January", "February", "March", "April", "May", "June", "July", "August", "September",
  "October", "November", "December"] as const;
const WEEKDAYS = ["M", "T", "W", "T", "F", "S", "S"] as const;

const VIEWS = [
  ["month", "Month"],
  ["week", "Week"],
  ["pull", t("calendar.pullList")],
  ["forecast", "Forecast"],
  ["day", "Day"],
  ["agenda", "Agenda"],
  ["year", "Year"],
] as const;
type View = (typeof VIEWS)[number][0];

/** Releases in the libraries the caller can see, Lidarr-style: month, week, a seven-day forecast,
 *  one day, an agenda list, and a year of month squares with a dot on every release day. */
export function Calendar() {
  const search = useSearch({ strict: false }) as { view?: string; year?: string; date?: string };
  const requested = search.view === "list" ? "agenda" : search.view;
  // A phone opens on the agenda, as Sonarr's does: a month grid that narrow shows one letter per release.
  const fallback: View = useNarrow() ? "agenda" : "month";
  const view: View = VIEWS.some(([id]) => id === requested) ? (requested as View) : fallback;
  const year = Number(search.year) || new Date().getFullYear();
  const comicLibraries = new Set((useLibraries().data ?? []).filter((library) => library.media_type === "comic").map((library) => library.id));
  const isComicRelease = (entry: components["schemas"]["CalendarEntry"]) => entry.category_id != null && comicLibraries.has(entry.category_id);
  const today = isoDate(new Date());
  const anchor = parseIso(search.date);
  const moved = (direction: number) => {
    const next = new Date(anchor);
    if (view === "month") next.setMonth(next.getMonth() + direction, 1);
    else next.setDate(next.getDate() + direction * (view === "week" || view === "pull" ? 7 : 1));
    return isoDate(next);
  };
  const heading =
    view === "month"
      ? `${MONTHS[anchor.getMonth()]} ${anchor.getFullYear()}`
      : view === "pull"
        ? `${wednesdayStart(anchor).toLocaleDateString(undefined, { day: "numeric", month: "short" })} - ${addDays(wednesdayStart(anchor), 6).toLocaleDateString(undefined, { day: "numeric", month: "short", year: "numeric" })}`
      : view === "week"
        ? `${weekStart(anchor).toLocaleDateString(undefined, { day: "numeric", month: "short" })} - ${addDays(weekStart(anchor), 6).toLocaleDateString(undefined, { day: "numeric", month: "short", year: "numeric" })}`
        : view === "day"
          ? anchor.toLocaleDateString()
          : view === "forecast"
            ? t("calendar.next7Days")
            : view === "year"
              ? String(year)
              : t("calendar.comingAndRecent");
  const stepped = view === "month" || view === "week" || view === "pull" || view === "day";

  return (
    <div className="flex h-full flex-col gap-3 overflow-y-auto p-4">
      <PageHeader
        title={t("nav.calendar")}
        subtitle={<span className="tabular-nums">{heading}</span>}
        facts={
      <div className="flex flex-wrap items-center gap-3">
        {stepped && (
          <div className="flex items-center gap-1">
            <Link
              to="/calendar"
              search={{ view, date: moved(-1) }}
              aria-label={t("player.previous")}
              className="rounded-md border border-border-subtle p-1 text-ink-muted hover:text-ink"
            >
              <ChevronLeft aria-hidden className="size-4" />
            </Link>
            <Link
              to="/calendar"
              search={{ view, date: today }}
              className="rounded-md border border-border-subtle px-2 py-1 text-xs text-ink-muted hover:text-ink"
            >
              {t("calendarViews.today")}
            </Link>
            <Link
              to="/calendar"
              search={{ view, date: moved(1) }}
              aria-label={t("player.next")}
              className="rounded-md border border-border-subtle p-1 text-ink-muted hover:text-ink"
            >
              <ChevronRight aria-hidden className="size-4" />
            </Link>
          </div>
        )}
        <div className="ml-auto flex flex-wrap gap-1">
          {VIEWS.map(([id, label]) => (
            <Link
              key={id}
              to="/calendar"
              search={{ view: id, year: String(year), date: search.date }}
              aria-current={view === id ? "page" : undefined}
              className={`rounded-md border px-2 py-1 text-xs ${
                view === id
                  ? "border-accent bg-active text-active-ink"
                  : "border-border-subtle text-ink-muted hover:text-ink"
              }`}
            >
              {label}
            </Link>
          ))}
        </div>
      </div>
        }
      />
      <p className="flex flex-wrap items-center gap-x-3 text-xs text-ink-muted">
        <span>
          {t("calendar.whatYouFollowOrHave")}
        </span>
        <span className="flex items-center gap-2">
          <Key className="border-l-ok" label={t("calendar.haveIt")} />
          <Key className="border-l-accent" label={t("calendar.wantedNotOutYet")} />
          <Key className="border-l-danger" label={t("calendar.wantedOut")} />
        </span>
      </p>
      <FeedPanel />
      {view === "month" && <MonthView anchor={anchor} today={today} />}
      {view === "week" && <DaysView start={weekStart(anchor)} days={7} today={today} />}
      {view === "pull" && (
        <>
          <DaysView start={wednesdayStart(anchor)} days={7} today={today} only={isComicRelease} />
          <NewReleases date={isoDate(wednesdayStart(anchor))} />
        </>
      )}
      {view === "forecast" && <DaysView start={parseIso(today)} days={7} today={today} />}
      {view === "day" && <DayView date={anchor} today={today} />}
      {view === "agenda" && <ListView />}
      {view === "year" && <YearView year={year} />}
    </div>
  );
}

function Key({ className, label }: { className: string; label: string }) {
  return (
    <span className="flex items-center gap-1">
      <span aria-hidden className={`inline-block h-3 w-1 rounded-sm border-l-4 ${className}`} />
      {label}
    </span>
  );
}

/** A link for a calendar client (2026-09-19): the per-user token in it is the credential, so
 *  it carries only this user's libraries, and a new link revokes the old one. */
function FeedPanel() {
  const { ask, dialog } = useConfirm();
  const queryClient = useQueryClient();
  const [copied, setCopied] = useState(false);
  const feed = useQuery({
    queryKey: ["calendarFeed"],
    queryFn: () => ok(api.GET("/me/calendar-feed")),
  });
  const update = (data: { token?: string }) => queryClient.setQueryData(["calendarFeed"], data);
  const create = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/me/calendar-feed")),
    onSuccess: update,
  });
  const revoke = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      await ok(api.DELETE("/me/calendar-feed"));
    },
    onSuccess: () => update({}),
  });

  const token = feed.data?.token;
  const link = token ? `${window.location.origin}${API_PREFIX}/calendar/feed.ics?token=${token}` : undefined;

  return (
    <section className="flex flex-wrap items-center gap-2 rounded-lg border border-border-subtle bg-surface px-3 py-2 text-xs">
      {dialog}
      <span className="font-medium">{t("calendar.calendarLink")}</span>
      {link ? (
        <>
          <input
            readOnly
            value={link}
            aria-label={t("calendar.calendarLink")}
            onFocus={(event) => event.target.select()}
            className="min-w-0 flex-1 rounded-md border border-border-subtle bg-canvas px-2 py-1 font-mono text-[0.6875rem]"
          />
          <button
            type="button"
            onClick={() => {
              void copyText(link).then(setCopied);
            }}
            className="rounded-md border border-border-subtle px-2 py-1 text-ink-muted hover:text-ink"
          >
            {copied ? t("webhooks.copied") : t("webhooks.copy")}
          </button>
          <button
            type="button"
            disabled={create.isPending}
            onClick={() =>
              ask({
                title: t("calendar.makeANewLink"),
                consequence: t("calendar.theCurrentOneStopsWorking"),
                confirmLabel: t("calendar.makeANewLink2"),
                danger: false,
                run: () => {
                  setCopied(false);
                  create.mutate();
                },
              })
            }
            className="rounded-md border border-border-subtle px-2 py-1 text-ink-muted hover:text-ink"
          >
            {t("calendar.newLink")}
          </button>
          <button
            type="button"
            disabled={revoke.isPending}
            onClick={() => revoke.mutate()}
            className="rounded-md border border-border-subtle px-2 py-1 text-ink-muted hover:text-danger"
          >
            {t("calendar.revoke")}
          </button>
        </>
      ) : (
        <>
          <span className="text-ink-muted">
            {t("calendar.subscribeFromACalendarApp")}
          </span>
          <button
            type="button"
            disabled={create.isPending || feed.isLoading}
            onClick={() => create.mutate()}
            className="ml-auto rounded-md bg-accent-fill px-2 py-1 text-accent-ink disabled:opacity-50"
          >
            {t("calendar.getALink")}
          </button>
        </>
      )}
      {(create.isError || revoke.isError) && (
        <span className="text-danger">
          {((create.error ?? revoke.error) as { detail?: string } | null)?.detail ?? t("setup.test.other")}
        </span>
      )}
    </section>
  );
}

type Pick = { label: string; from: string; to: string };

function YearView({ year }: { year: number }) {
  const [picked, setPicked] = useState<Pick | undefined>();
  const dates = useQuery({
    queryKey: ["calendar", "dates", year],
    queryFn: () => ok(api.GET("/calendar/dates", {
      params: { query: { from: String(year), to: `${year}-12-31` } },
    })),
  });

  const counts = new Map<string, number>();
  for (const row of dates.data ?? []) counts.set(row.date, row.releases);
  const yearOnly = counts.get(String(year)) ?? 0;
  const today = isoDate(new Date());

  return (
    <>
      <div className="flex items-center gap-2">
        <Link
          to="/calendar"
          search={{ view: "year", year: String(year - 1) }}
          aria-label={t("calendar.previousYear")}
          className="rounded-md border border-border-subtle p-1 text-ink-muted hover:text-ink"
        >
          <ChevronLeft aria-hidden className="size-4" />
        </Link>
        <span className="w-14 text-center text-sm font-medium tabular-nums">{year}</span>
        <Link
          to="/calendar"
          search={{ view: "year", year: String(year + 1) }}
          aria-label={t("calendar.nextYear")}
          className="rounded-md border border-border-subtle p-1 text-ink-muted hover:text-ink"
        >
          <ChevronRight aria-hidden className="size-4" />
        </Link>
        {yearOnly > 0 && (
          <button
            type="button"
            onClick={() => setPicked({ label: t("calendar.datedOnly", { year }), from: String(year), to: String(year) })}
            className="text-xs text-ink-muted underline-offset-2 hover:text-ink hover:underline"
          >
            {t("calendar.datedOnly2", { yearOnly, year })}
          </button>
        )}
        {dates.isLoading && <span className="text-xs text-ink-muted">{t("mediaServers.loading")}</span>}
        {dates.error !== null && <span className="text-xs text-danger">{t("calendarViews.theCalendarCouldNot")}</span>}
      </div>

      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4">
        {MONTHS.map((name, index) => (
          <MonthSquare
            key={name}
            year={year}
            month={index}
            name={name}
            counts={counts}
            today={today}
            picked={picked}
            onPick={setPicked}
          />
        ))}
      </div>

      {picked && <PickedReleases pick={picked} onClose={() => setPicked(undefined)} />}
    </>
  );
}

function MonthSquare({
  year,
  month,
  name,
  counts,
  today,
  picked,
  onPick,
}: {
  year: number;
  month: number;
  name: string;
  counts: Map<string, number>;
  today: string;
  picked: Pick | undefined;
  onPick: (pick: Pick) => void;
}) {
  const prefix = `${year}-${String(month + 1).padStart(2, "0")}`;
  const daysInMonth = new Date(year, month + 1, 0).getDate();
  // Monday-first, as a European calendar reads.
  const leading = (new Date(year, month, 1).getDay() + 6) % 7;
  const monthOnly = counts.get(prefix) ?? 0;
  let total = monthOnly;
  for (let day = 1; day <= daysInMonth; day++) total += counts.get(`${prefix}-${String(day).padStart(2, "0")}`) ?? 0;

  return (
    <section className="flex flex-col gap-1.5 rounded-lg border border-border-subtle bg-surface p-3">
      <button
        type="button"
        onClick={() => onPick({ label: `${name} ${year}`, from: prefix, to: `${prefix}-31` })}
        className="flex items-baseline gap-2 text-left text-sm font-medium hover:text-accent"
      >
        {name}
        {total > 0 && <span className="text-xs font-normal text-ink-muted">{total}</span>}
      </button>
      <div className="grid grid-cols-7 gap-0.5 text-center text-[0.625rem] text-ink-muted">
        {WEEKDAYS.map((weekday, index) => (
          <span key={index}>{weekday}</span>
        ))}
        {Array.from({ length: leading }, (_, index) => (
          <span key={`blank-${index}`} />
        ))}
        {Array.from({ length: daysInMonth }, (_, index) => {
          const date = `${prefix}-${String(index + 1).padStart(2, "0")}`;
          const releases = counts.get(date) ?? 0;
          const isPicked = picked?.from === date && picked.to === date;
          return (
            <button
              key={date}
              type="button"
              disabled={releases === 0}
              title={releases > 0 ? `${releases} ${releases === 1 ? "release" : "releases"}` : undefined}
              onClick={() => onPick({ label: parseIso(date).toLocaleDateString(), from: date, to: date })}
              className={`flex h-6 flex-col items-center justify-center rounded tabular-nums ${
                date === today ? "ring-1 ring-accent" : ""
              } ${isPicked ? "bg-accent/15" : ""} ${releases > 0 ? "text-ink hover:bg-canvas" : ""}`}
            >
              {index + 1}
              <span
                aria-hidden
                className={`size-1.5 rounded-full ${
                  releases === 0 ? "bg-transparent" : date < today ? "bg-ink-muted" : "bg-accent"
                }`}
              />
            </button>
          );
        })}
      </div>
      {monthOnly > 0 && (
        <button
          type="button"
          onClick={() => onPick({ label: t("calendar.datedOnly3", { name, year }), from: prefix, to: prefix })}
          className="self-start text-[0.6875rem] text-ink-muted hover:text-ink"
        >
          {t("calendar.datedOnly4", { monthOnly, name })}
        </button>
      )}
    </section>
  );
}

function PickedReleases({ pick, onClose }: { pick: Pick; onClose: () => void }) {
  const entries = useQuery({
    queryKey: ["calendar", pick.from, pick.to],
    queryFn: () => ok(api.GET("/calendar", {
      params: { query: { from: pick.from, to: pick.to, limit: 500 } },
    })),
  });
  return (
    <section className="flex flex-col gap-2">
      <div className="flex items-center gap-2">
        <h3 className="text-sm font-medium">{pick.label}</h3>
        <button type="button" onClick={onClose} className="text-xs text-ink-muted hover:text-ink">
          {t("action.close")}
        </button>
      </div>
      {entries.isLoading && <Message>{t("mediaServers.loading")}</Message>}
      {entries.data && entries.data.length === 0 && <Message>{t("calendar.nothingHere")}</Message>}
      {entries.data && <ReleaseList entries={entries.data} />}
    </section>
  );
}

function ListView() {
  const [windowIndex, setWindowIndex] = useState(1);
  const chosen = WINDOWS[windowIndex] ?? WINDOWS[1]!;
  const { from, to } = windowDates(chosen.back, chosen.forward);

  const entries = useQuery({
    queryKey: ["calendar", from, to],
    queryFn: () => ok(api.GET("/calendar", {
      params: { query: { from, to, limit: 300 } },
    })),
  });

  return (
    <>
      <div className="flex gap-1">
        {WINDOWS.map((option, index) => (
          <button
            key={option.label}
            type="button"
            aria-pressed={windowIndex === index}
            onClick={() => setWindowIndex(index)}
            className={`rounded-md border px-2 py-1 text-xs ${
              windowIndex === index
                ? "border-accent bg-active text-active-ink"
                : "border-border-subtle text-ink-muted hover:text-ink"
            }`}
          >
            {option.label}
          </button>
        ))}
      </div>
      {entries.isLoading && <Message>{t("mediaServers.loading")}</Message>}
      {entries.error !== null && <Message>{t("calendarViews.theCalendarCouldNot")}</Message>}
      {entries.data && entries.data.length === 0 && (
        <Message>
          {t("calendar.nothingInThisWindow")}
        </Message>
      )}
      {entries.data && <ReleaseList entries={entries.data} />}
    </>
  );
}

function ReleaseList({ entries }: { entries: readonly CalendarEntry[] }) {
  const byDate = new Map<string, CalendarEntry[]>();
  for (const entry of entries) {
    const existing = byDate.get(entry.release_date);
    if (existing) existing.push(entry);
    else byDate.set(entry.release_date, [entry]);
  }
  return (
    <ul className="flex flex-col gap-3">
      {[...byDate.entries()].map(([date, releases]) => (
        <li key={date} className="flex flex-col gap-1">
          <span className="text-xs font-medium text-ink-muted">{formatDate(date)}</span>
          <ul className="flex flex-col gap-1">
            {releases.map((release) => (
              <li
                key={entryKey(release)}
                className="flex flex-wrap items-center gap-x-3 gap-y-0.5 rounded-md border border-border-subtle bg-surface px-3 py-2 text-sm sm:flex-nowrap"
              >
                <Link
                  {...entryTarget(release)}
                  className="min-w-0 basis-full truncate hover:underline sm:flex-1 sm:basis-0"
                >
                  {release.title}
                </Link>
                {release.artist != null && release.artist !== "" && (
                  <span className="min-w-0 flex-1 truncate text-xs text-ink-muted sm:flex-none sm:shrink-0">{release.artist}</span>
                )}
                {release.primary_type != null && (
                  <span className="shrink-0 text-xs text-ink-muted">{release.primary_type}</span>
                )}
                <span className={`shrink-0 text-xs ${release.on_disk ? "text-ink-muted" : "text-accent"}`}>
                  {release.on_disk ? t("calendar.haveIt") : release.elsewhere ? t("albumStatus.elsewhereUnnamed") : t("calendar.wanted")}
                </span>
              </li>
            ))}
          </ul>
        </li>
      ))}
    </ul>
  );
}

/** A partial date is shown as given: "2024-03" means the month is all the
 *  provider knows, and inventing a day would be a claim nobody made. */
function formatDate(date: string): string {
  if (date.length === 10) return parseIso(date).toLocaleDateString();
  return date;
}

function windowDates(back: number, forward: number): { from: string; to: string } {
  const now = new Date();
  const start = new Date(now);
  start.setDate(start.getDate() - back);
  const end = new Date(now);
  end.setDate(end.getDate() + forward);
  return { from: isoDate(start), to: isoDate(end) };
}

