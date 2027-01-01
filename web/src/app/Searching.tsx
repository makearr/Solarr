import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { ReadFailed } from "@/ui/Failed";
import { inputStyle } from "@/ui/form";

import { FuzzySearchCard } from "./FuzzySearchCard";
import { SafeModeBanner } from "./SafeModeBanner";
import { Card, Field, SaveBar } from "./SettingsCard";
import { Failed } from "@/ui/Failed";

type PrioritySettings = components["schemas"]["PrioritySettings"];
type HuntMode = NonNullable<PrioritySettings["hunt_mode"]>;
type SearchingLibrary = components["schemas"]["SearchingLibrary"];
type SearchSplit = components["schemas"]["SearchSplit"];
type SearchKind = keyof SearchSplit;

const SEARCH_KINDS: readonly SearchKind[] = ["new", "gap", "upgrade"];
const DEFAULT_SPLIT: SearchSplit = { new: 2, gap: 2, upgrade: 1 };

/** A weight's part of the whole, as a whole percent; "-" when nothing is weighed. */
function percentOf(weight: number, total: number): string {
  return total > 0 ? `${Math.round((weight / total) * 100)}%` : "-";
}

// The automatic search's run interval choices; each divides the hour, so the runs are evenly spaced.
const HUNT_MINUTES = [5, 10, 15, 20, 30, 60] as const;
const HUNT_TASK = "hunt";

/** The minutes between the hunt's runs when its cadence is a plain "every N minutes", else undefined. */
function huntMinutes(cadences: readonly string[] | undefined): number | undefined {
  if (cadences?.length !== 1) return undefined;
  if (cadences[0] === "0 * * * *") return 60;
  const every = /^\*\/(\d+) \* \* \* \*$/.exec(cadences[0] ?? "");
  return every ? Number(every[1]) : undefined;
}

function huntCadence(minutes: number): string {
  return minutes === 60 ? "0 * * * *" : `*/${minutes} * * * *`;
}

const HUNT_MODES: readonly (readonly [HuntMode, string])[] = [
  ["oldest_searched", t("searching.oldestSearchedFirst")],
  ["newest_searched", t("searching.newestSearchedFirst")],
  ["oldest_release", t("searching.oldestReleaseFirst")],
  ["newest_release", t("searching.newestReleaseFirst")],
  ["random_oldest_searched", t("searching.randomAmongTheOldestSearched")],
];

/** Settings > Searching: how much and in what order Solarr searches by itself, and each library's own part in it. */
export function Searching() {
  const queryClient = useQueryClient();
  const searching = useQuery({ queryKey: ["searching"], queryFn: () => ok(api.GET("/settings/searching")) });
  const priority = useQuery({ queryKey: ["priority"], queryFn: () => ok(api.GET("/priority")) });
  const schedules = useQuery({ queryKey: ["schedules"], queryFn: () => ok(api.GET("/schedules")) });
  const budget = useQuery({ queryKey: ["hunt-budget"], queryFn: () => ok(api.GET("/hunt/budget")), refetchInterval: 60_000 });
  const huntCadences = schedules.data?.find((schedule) => schedule.key === HUNT_TASK)?.cadences;

  const saveGlobal = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (change: { perHour: number; mode: HuntMode; minutes: number | undefined; oldMissing: boolean; split: SearchSplit }) => {
      if (!priority.data || !searching.data) return;
      await ok(api.PATCH("/priority", { body: { ...priority.data, searches_per_hour: change.perHour, hunt_mode: change.mode, search_split: change.split, search_shares: undefined } }));
      if (change.minutes !== undefined && change.minutes !== huntMinutes(huntCadences)) {
        await ok(api.PATCH("/schedules/{key}", { params: { path: { key: HUNT_TASK } }, body: { cadences: [huntCadence(change.minutes)] } }));
      }
      if (change.oldMissing !== searching.data.hunt_old_missing) {
        await ok(api.PATCH("/settings/general", { body: { hunt_old_missing: change.oldMissing } }));
      }
    },
    onSuccess: () => {
      for (const key of ["priority", "schedules", "searching", "general-settings"]) void queryClient.invalidateQueries({ queryKey: [key] });
    },
  });

  if (!searching.data || !priority.data || !schedules.data) {
    return <ReadFailed error={searching.error ?? priority.error ?? schedules.error} />;
  }
  return (
    <div className="settings-grid">
      <SafeModeBanner />
      <GlobalCard
        key={`${huntCadences?.join("|")}/${priority.data.searches_per_hour}/${priority.data.hunt_mode}/${searching.data.hunt_old_missing}/${JSON.stringify(priority.data.search_split)}`}
        priority={priority.data}
        minutes={huntMinutes(huntCadences)}
        oldMissing={searching.data.hunt_old_missing}
        busy={saveGlobal.isPending}
        onSave={(change) => saveGlobal.mutate(change)}
      />
      {budget.data?.queues_full && budget.data.per_hour > 0 && <p className="text-sm text-danger">{t("searching.queuesFull")}</p>}
      {budget.data && budget.data.per_hour > 0 && (
        <p className="text-xs text-ink-muted">
          {t("searching.spent", {
            spent: budget.data.new_release + budget.data.gap + budget.data.upgrade,
            budget: budget.data.per_hour,
            fresh: budget.data.new_release,
            gaps: budget.data.gap,
            upgrades: budget.data.upgrade,
          })}
        </p>
      )}
      {saveGlobal.isError && <Failed error={saveGlobal.error} className="text-sm text-danger">{t("importLists.refused")}</Failed>}
      <LibraryTable libraries={searching.data.libraries} general={priority.data.search_split ?? DEFAULT_SPLIT} generalOldMissing={searching.data.hunt_old_missing} />
      <FuzzySearchCard libraries={searching.data.libraries} />
    </div>
  );
}

function GlobalCard({
  priority,
  minutes: storedMinutes,
  oldMissing: storedOldMissing,
  busy,
  onSave,
}: {
  priority: PrioritySettings;
  /** Undefined when the hunt's cadence is a custom one, set under Scheduler. */
  minutes: number | undefined;
  oldMissing: boolean;
  busy: boolean;
  onSave: (change: { perHour: number; mode: HuntMode; minutes: number | undefined; oldMissing: boolean; split: SearchSplit }) => void;
}) {
  const [minutes, setMinutes] = useState(storedMinutes);
  const [perHour, setPerHour] = useState(priority.searches_per_hour ?? 30);
  const [mode, setMode] = useState<HuntMode>(priority.hunt_mode ?? "oldest_searched");
  const [oldMissing, setOldMissing] = useState(storedOldMissing);
  const storedSplit = priority.search_split ?? DEFAULT_SPLIT;
  const [split, setSplit] = useState<SearchSplit>(storedSplit);
  const splitTotal = split.new + split.gap + split.upgrade;
  const dirty =
    minutes !== storedMinutes ||
    perHour !== (priority.searches_per_hour ?? 30) ||
    mode !== (priority.hunt_mode ?? "oldest_searched") ||
    oldMissing !== storedOldMissing ||
    SEARCH_KINDS.some((kind) => split[kind] !== storedSplit[kind]);
  const submit = () => onSave({ perHour, mode, minutes, oldMissing, split });
  return (
    <form
      className="flex flex-col gap-3"
      onSubmit={(event) => {
        event.preventDefault();
        submit();
      }}
    >
      <Card title={t("priority.autoSearch")} help={t("searching.globalHelp")}>
        <div className="flex flex-wrap items-start gap-4">
          <Field label={t("searching.every")} help={t("searching.everyHelp")} className="w-36">
            <select value={minutes ?? ""} onChange={(event) => setMinutes(event.target.value ? Number(event.target.value) : undefined)} className={inputStyle}>
              {minutes === undefined && <option value="">{t("searching.customCadence")}</option>}
              {HUNT_MINUTES.map((choice) => (
                <option key={choice} value={choice}>
                  {choice === 60 ? t("searching.hour") : t("searching.minutes", { count: choice })}
                </option>
              ))}
            </select>
          </Field>
          <Field label={t("searching.perHour")} help={t("searching.perHourHelp")} className="w-44">
            <input type="number" min={0} max={1000} value={perHour} onChange={(event) => setPerHour(Number(event.target.value))} className={inputStyle} />
          </Field>
          <Field label={t("searching.order")} help={t("searching.orderHelp")} className="min-w-64 flex-1">
            <select value={mode} onChange={(event) => setMode(event.target.value as HuntMode)} className={`${inputStyle} max-w-sm`}>
              {HUNT_MODES.map(([id, label]) => (
                <option key={id} value={id}>
                  {label}
                </option>
              ))}
            </select>
          </Field>
        </div>
        <div className="flex flex-wrap items-start gap-4">
          {SEARCH_KINDS.map((kind) => (
            <Field key={kind} label={t(`searching.split.${kind}`)} help={percentOf(split[kind], splitTotal)} className="w-32">
              <input
                type="number"
                min={0}
                max={100}
                value={split[kind]}
                onChange={(event) => setSplit({ ...split, [kind]: Number(event.target.value) })}
                className={inputStyle}
              />
            </Field>
          ))}
          <p className="min-w-64 flex-1 text-xs text-ink-muted">{t("searching.splitHelp")}</p>
        </div>
        <label className="flex items-start gap-2 text-sm">
          <input type="checkbox" className="mt-1" checked={oldMissing} onChange={(event) => setOldMissing(event.target.checked)} />
          <span>
            {t("settings.searchOldMissing")}
            <span className="block text-xs text-ink-muted">{t("settings.theAutomaticSearchAlso")} {t("searching.libraryMayOverride")}</span>
          </span>
        </label>
      </Card>
      <SaveBar dirty={dirty} busy={busy} onSave={submit} sticky={false} />
    </form>
  );
}

function LibraryTable({ libraries, general, generalOldMissing }: { libraries: SearchingLibrary[]; general: SearchSplit; generalOldMissing: boolean }) {
  const shareTotal = libraries.reduce((sum, library) => sum + (library.enabled ? library.share : 0), 0);
  return (
    <Card wide title={t("searching.libraries")} help={t("searching.libraryHelp")}>
      <div className="overflow-x-auto">
        <table className="w-full text-sm">
          <thead>
            <tr className="text-left text-xs text-ink-muted">
              <th className="py-1 pr-3 font-normal">{t("searching.library")}</th>
              <th className="py-1 pr-3 font-normal">{t("searching.on")}</th>
              <th className="py-1 pr-3 font-normal">{t("searching.shareColumn")}</th>
              <th className="py-1 pr-3 font-normal">{t("searching.useDefault")}</th>
              {SEARCH_KINDS.map((kind) => (
                <th key={kind} className="py-1 pr-3 font-normal">
                  {t(`searching.split.${kind}`)}
                </th>
              ))}
              <th className="py-1 pr-3 font-normal">{t("searching.oldMissing")}</th>
              <th className="py-1 font-normal">{t("searching.upgradesBelowTarget")}</th>
            </tr>
          </thead>
          <tbody>
            {libraries.map((library) => (
              <LibraryRow
                key={`${library.category_id}/${library.enabled}/${library.share}/${JSON.stringify(library.split)}/${library.use_default}/${library.hunt_old_missing}/${library.upgrades_below_target}`}
                library={library}
                shareTotal={shareTotal}
                general={general}
                generalOldMissing={generalOldMissing}
              />
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  );
}

const FOLLOW = "follow";

function LibraryRow({
  library,
  shareTotal,
  general,
  generalOldMissing,
}: {
  library: SearchingLibrary;
  shareTotal: number;
  general: SearchSplit;
  generalOldMissing: boolean;
}) {
  const queryClient = useQueryClient();
  const [share, setShare] = useState(library.share);
  const [split, setSplit] = useState(library.split);
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (change: Partial<components["schemas"]["SearchingLibraryChoices"]>) =>
      ok(
        api.PUT("/settings/searching/libraries/{category_id}", {
          params: { path: { category_id: library.category_id } },
          body: {
            enabled: library.enabled,
            share: library.share,
            split: library.split,
            use_default: library.use_default,
            hunt_old_missing: library.hunt_old_missing,
            upgrades_below_target: library.upgrades_below_target,
            ...change,
          },
        }),
      ),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["searching"] }),
  });
  const name = library.name;
  // The default shown greyed is the general split; the library's own is kept for when it is switched off again.
  const shown = library.use_default ? general : split;
  const shownTotal = shown.new + shown.gap + shown.upgrade;
  const ofBudget = (kind: SearchKind) =>
    library.enabled && shareTotal > 0 && shownTotal > 0 ? percentOf(library.share * shown[kind], shareTotal * shownTotal) : "-";
  return (
    <tr className="border-t border-border-subtle align-top">
      <th scope="row" className="py-2 pr-3 text-left font-medium">
        {name}
        {save.isError && <Failed error={save.error} inline className="block text-xs font-normal text-danger">{t("importLists.refused")}</Failed>}
      </th>
      <td className="py-2 pr-3">
        <input
          type="checkbox"
          aria-label={t("searching.onFor", { name })}
          checked={library.enabled}
          disabled={save.isPending}
          onChange={(event) => save.mutate({ enabled: event.target.checked })}
        />
      </td>
      <td className="py-2 pr-3">
        <span className="flex items-center gap-1.5">
          <input
            type="number"
            min={0}
            max={100}
            aria-label={t("searching.shareOf", { name })}
            value={share}
            onChange={(event) => setShare(Number(event.target.value))}
            onBlur={() => share !== library.share && save.mutate({ share })}
            className={`${inputStyle} w-20`}
          />
          <span className="w-10 tabular-nums text-xs text-ink-muted">{library.enabled ? percentOf(library.share, shareTotal) : "-"}</span>
        </span>
      </td>
      <td className="py-2 pr-3">
        <input
          type="checkbox"
          aria-label={t("searching.useDefaultOf", { name })}
          checked={library.use_default}
          disabled={save.isPending}
          onChange={(event) => save.mutate({ use_default: event.target.checked })}
        />
      </td>
      {SEARCH_KINDS.map((kind) => (
        <td key={kind} className="py-2 pr-3">
          <span className="flex items-center gap-1.5">
            <input
              type="number"
              min={0}
              max={100}
              aria-label={t(`searching.shareOf.${kind}`, { name })}
              value={shown[kind]}
              disabled={library.use_default}
              onChange={(event) => setSplit({ ...split, [kind]: Number(event.target.value) })}
              onBlur={() => split[kind] !== library.split[kind] && save.mutate({ split })}
              className={`${inputStyle} w-16 disabled:opacity-50`}
            />
            <span className="w-10 tabular-nums text-xs text-ink-muted" title={t("searching.ofBudget")}>
              {ofBudget(kind)}
            </span>
          </span>
        </td>
      ))}
      <td className="py-2 pr-3">
        <select
          aria-label={t("searching.oldMissingOf", { name })}
          className={`${inputStyle} text-xs disabled:opacity-50`}
          value={library.use_default || library.hunt_old_missing === null || library.hunt_old_missing === undefined ? FOLLOW : library.hunt_old_missing ? "yes" : "no"}
          disabled={save.isPending || library.use_default}
          onChange={(event) => save.mutate({ hunt_old_missing: event.target.value === FOLLOW ? null : event.target.value === "yes" })}
        >
          <option value={FOLLOW}>{library.use_default ? (generalOldMissing ? t("searching.yes") : t("searching.no")) : t("searching.followGeneral")}</option>
          <option value="yes">{t("searching.yes")}</option>
          <option value="no">{t("searching.no")}</option>
        </select>
      </td>
      <td className="py-2">
        <label className="flex items-center gap-1.5 text-xs" title={library.has_target ? undefined : t("searching.noTarget")}>
          <input
            type="checkbox"
            aria-label={t("searching.upgradesOf", { name })}
            checked={library.upgrades_below_target}
            disabled={save.isPending || !library.has_target}
            onChange={(event) => save.mutate({ upgrades_below_target: event.target.checked })}
          />
          {!library.has_target && <span className="text-ink-muted">{t("searching.cutoffDecides")}</span>}
        </label>
      </td>
    </tr>
  );
}
