import { t } from "@/lib/i18n";
import { PageHeader } from "@/ui/PageHeader";
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Trash2 } from "lucide-react";

import { api, ok } from "@/api/client";
import { isTierVisible, useTier } from "@/lib/useTier";
import type { components } from "@/api/schema";

import { Button } from "@/ui/Button";

import { Card, Field, SaveBar } from "./SettingsCard";
import { formatBytes } from "@/lib/format";
import { Failed, ReadFailed } from "@/ui/Failed";

type CacheReport = components["schemas"]["CacheReport"];

// A gigabyte as formatBytes counts one, so the 50 GiB default reads as 50.
const GIB = 1024 ** 3;
type Budget = components["schemas"]["CacheReport"] & { min_free_percent: number };

/** The Cache settings page: CacheSettings' own section, given its own page
 *  2026-09-11 (split out of one long Settings scroll). Expert tier (the
 *  registry's own cache.* keys, todo 4.14) -- unlike Network/Priority,
 *  which sit inside a mixed-tier General page and simply disappear from
 *  it, this page's entire content is expert-only, so a caller below that
 *  tier who lands here directly (Sidebar already hides the nav entry) sees
 *  an explanation rather than a blank page under a lone heading. */
export function CacheSettingsPage() {
  const tier = useTier();
  return (
    <div className="h-full overflow-y-auto">
      <div className="page-body flex flex-col gap-4">
        <header className="flex flex-col gap-1">
          <PageHeader title={t("systemStatistics.tab.cache")} />
        </header>
        {isTierVisible(tier, "expert") ? (
          <CacheSettings />
        ) : (
          <p className="max-w-[70ch] text-sm text-ink-muted">
            {t("cacheSettings.expertOnly")}
          </p>
        )}
      </div>
    </div>
  );
}

/** todo 4.19, ADR-60: the cache is bounded by size and age, and reports its
 *  own size -- current size per namespace with when it was measured, both
 *  budgets, and a manual clear that is always safe (Invariant 5). */
export function CacheSettings() {
  const queryClient = useQueryClient();
  const report = useQuery({
    queryKey: ["cache"],
    queryFn: () => ok(api.GET("/cache")),
  });

  const invalidate = () => queryClient.invalidateQueries({ queryKey: ["cache"] });

  const update = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (budget: Budget) => {
      await ok(api.PATCH("/cache", { body: budget }));
    },
    onSuccess: invalidate,
  });

  const clear = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      await ok(api.POST("/cache/clear", {}));
    },
    onSuccess: invalidate,
  });

  const shrink = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      await ok(api.POST("/cache/shrink", {}));
    },
    onSuccess: invalidate,
  });

  if (report.isError) return <ReadFailed error={report.error} />;
  if (!report.data) return null;

  return (
    <div className="settings-grid">
      <p className="max-w-2xl text-sm text-ink-muted">
        {t("cacheSettings.providerResponsesAndResizedArtwork")}
      </p>

      <Card title={t("cacheSettings.usage")} help={t("cacheSettings.howMuchOfItsBudget")}>
        <NamespaceBar
          label={t("cacheSettings.images")}
          bytes={report.data.images_bytes}
          budgetBytes={(report.data.max_bytes * report.data.images_share_percent) / 100}
        />
        <NamespaceBar
          label={t("mediaServers.useMetadata")}
          bytes={report.data.metadata_bytes}
          budgetBytes={(report.data.max_bytes * report.data.metadata_share_percent) / 100}
        />
        <p className="max-w-[70ch] text-xs text-ink-muted">
          {t("cacheSettings.hitRatioSinceTheStart", { images_misses: hitRatio(report.data.images_hits, report.data.images_misses), metadata_misses: hitRatio(report.data.metadata_hits, report.data.metadata_misses) })}
        </p>
        <p className="max-w-[70ch] text-xs text-ink-muted">
          {report.data.measured_at
            ? t("cacheSettings.measured", { value: new Date(report.data.measured_at).toLocaleString() })
            : t("cacheSettings.notMeasuredYetTheCache")}
        </p>
        <p className="max-w-[70ch] text-xs text-ink-muted">
          {report.data.pictures_wanted == null
            ? t("cacheSettings.picturesNotCounted")
            : t("cacheSettings.pictures", {
                kept: (report.data.pictures_wanted - (report.data.pictures_missing ?? 0)).toLocaleString(),
                missing: (report.data.pictures_missing ?? 0).toLocaleString(),
              })}
        </p>
        {report.data.disk_total_bytes != null && report.data.disk_free_bytes != null && (
          <p className="max-w-[70ch] text-xs text-ink-muted">
            {t("cacheSettings.diskUnderCache", { free: formatBytes(report.data.disk_free_bytes), total: formatBytes(report.data.disk_total_bytes) })}
            {report.data.max_bytes > report.data.disk_total_bytes && (
              <span className="text-warn">{t("cacheSettings.theSizeLimitIsLargerThan")}</span>
            )}
            .
          </p>
        )}
        {report.data.shrunk_to_bytes != null && (
          <p className="text-xs text-warn">
            {t("cacheSettings.sweepHeld", { size: formatBytes(report.data.shrunk_to_bytes), percent: report.data.min_free_percent })}
          </p>
        )}
      </Card>

      <DatabaseMemoryCard />

      <BudgetForm report={report.data} onSave={(budget) => update.mutate(budget)} busy={update.isPending} />
      {update.isError && <Failed error={update.error} className="text-sm text-danger">{t("cacheSettings.thatBudgetWasRefused")}</Failed>}

      <MemoryCopiesCard />

      <Card
        title={t("cacheSettings.shrinkOrClearThe")}
        help={t("cacheSettings.shrinkDropsWhatHas")}
      >
        <div className="flex flex-wrap items-center gap-3">
          <Button variant="secondary" onClick={() => shrink.mutate()} disabled={shrink.isPending}>
            {shrink.isPending ? t("cacheSettings.shrinking") : t("cacheSettings.shrinkCache")}
          </Button>
        </div>
        {shrink.isError && <Failed error={shrink.error}>{t("cacheSettings.theCacheCouldNot")}</Failed>}
        <ClearButton onClear={() => clear.mutate()} busy={clear.isPending} />
        {clear.isError && <Failed error={clear.error}>{t("cacheSettings.theCacheCouldNot2")}</Failed>}
      </Card>
    </div>
  );
}

type MemoryCopySettings = components["schemas"]["MemoryCopySettings"];

/** The cache and the databases kept in RAM and copied back to disk: both off by default, each turned on only after
 *  the person ticks that they understand the risk and the container has the memory. */
function MemoryCopiesCard() {
  const queryClient = useQueryClient();
  const status = useQuery({
    queryKey: ["cache-memory-copies"],
    queryFn: () => ok(api.GET("/cache/memory-copies")),
    refetchInterval: 15_000,
  });
  const [draft, setDraft] = useState<MemoryCopySettings | null>(null);
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (body: MemoryCopySettings) => {
      await ok(api.PUT("/cache/memory-copies", { body }));
    },
    onSuccess: () => {
      setDraft(null);
      return queryClient.invalidateQueries({ queryKey: ["cache-memory-copies"] });
    },
  });
  if (status.isError) return <ReadFailed error={status.error} />;
  if (!status.data) return null;
  const data = status.data;
  const current: MemoryCopySettings = draft ?? {
    cache_enabled: data.cache_enabled,
    database_enabled: data.database_enabled,
    cache_sync_minutes: data.cache_sync_minutes,
    database_sync_minutes: data.database_sync_minutes,
    acknowledged: false,
  };
  const turnsOn =
    (current.cache_enabled && !data.cache_enabled) || (current.database_enabled && !data.database_enabled);
  const dirty =
    current.cache_enabled !== data.cache_enabled ||
    current.database_enabled !== data.database_enabled ||
    current.cache_sync_minutes !== data.cache_sync_minutes ||
    current.database_sync_minutes !== data.database_sync_minutes;
  const need = (current.cache_enabled ? data.cache_bytes_needed : 0) + (current.database_enabled ? data.database_bytes_needed : 0);
  const onDisk = (current.cache_enabled ? data.cache_disk_bytes : 0) + (current.database_enabled ? data.database_disk_bytes : 0);
  const shmTooSmall = data.tmpfs_total_bytes < onDisk * 1.2;
  const short = shmTooSmall || need > data.available_bytes || need > data.tmpfs_free_bytes;
  const change = (patch: Partial<MemoryCopySettings>) => setDraft({ ...current, ...patch });

  return (
    <Card
      title={t("cacheSettings.keepTheCacheAnd")}
      tone="warn"
      help={t("cacheSettings.runsThemFromMemoryAnd")}
    >
      <dl className="grid max-w-xl grid-cols-[1fr_auto] gap-x-6 gap-y-0.5 text-xs">
        {(
          [
            [t("cacheSettings.sharedMemorySize", { tmpfs_dir: data.tmpfs_dir }), formatBytes(data.tmpfs_total_bytes)],
            ["  free", formatBytes(data.tmpfs_free_bytes)],
            [t("cacheSettings.cacheOnDiskNow"), formatBytes(data.cache_disk_bytes)],
            [t("cacheSettings.databasesOnDiskNow"), formatBytes(data.database_disk_bytes)],
            [t("cacheSettings.sharedMemoryNeededToTurnThe"), formatBytes(data.cache_disk_bytes * 1.2)],
            [t("cacheSettings.sharedMemoryNeededToTurnThe2"), formatBytes(data.database_disk_bytes * 1.2)],
            [t("cacheSettings.sharedMemoryNeededToTurnBoth"), formatBytes((data.cache_disk_bytes + data.database_disk_bytes) * 1.2)],
          ] as const
        ).map(([label, value]) => (
          <div key={label} className="contents">
            <dt className="whitespace-pre text-ink-muted">{label}</dt>
            <dd className="text-right tabular-nums">{value}</dd>
          </div>
        ))}
      </dl>
      {data.tmpfs_total_bytes < (data.cache_disk_bytes + data.database_disk_bytes) * 1.2 && (
        <p className="text-xs text-warn">
          {t("cacheSettings.theSharedMemoryIsSmaller")}
        </p>
      )}
      <p className="max-w-[70ch] text-xs text-ink-muted">
        {t("cacheSettings.hasRoomForRaiseShmSize", { value: data.limit_bytes > 0
          ? t("cacheSettings.thisContainerMayUseAndHas", { limit_bytes: formatBytes(data.limit_bytes), available_bytes: formatBytes(data.available_bytes) })
          : t("cacheSettings.theContainerHasNoMemoryLimit", { available_bytes: formatBytes(data.available_bytes) }), tmpfs_dir: data.tmpfs_dir, tmpfs_free_bytes: formatBytes(data.tmpfs_free_bytes) })}
      </p>
      <MemoryCopyRow
        label={t("cacheSettings.cachePicturesAndProviderResponses")}
        needed={data.cache_bytes_needed}
        enabled={current.cache_enabled}
        running={data.cache_running}
        minutes={current.cache_sync_minutes}
        lastSync={data.last_cache_sync}
        disabled={save.isPending}
        onEnabled={(cache_enabled) => change({ cache_enabled })}
        onMinutes={(cache_sync_minutes) => change({ cache_sync_minutes })}
      />
      <MemoryCopyRow
        label={t("cacheSettings.databases")}
        needed={data.database_bytes_needed}
        enabled={current.database_enabled}
        running={data.database_running}
        minutes={current.database_sync_minutes}
        lastSync={data.last_database_sync}
        disabled={save.isPending}
        onEnabled={(database_enabled) => change({ database_enabled })}
        onMinutes={(database_sync_minutes) => change({ database_sync_minutes })}
      />
      {current.database_enabled && (
        <p className="rounded-md border border-danger p-3 text-sm font-semibold text-danger">
          {t("cacheSettings.dataLossRiskTheDatabasesHold")}
        </p>
      )}
      {(current.cache_enabled || current.database_enabled) && (
        <p className={`text-xs ${short ? "text-danger" : "text-ink-muted"}`}>
          {t("cacheSettings.needsNeedOfRamTheir", { need: formatBytes(need), on: shmTooSmall ? t("cacheSettings.theSharedMemoryIsNot20") : short ? t("cacheSettings.thatIsMoreThanIsFree") : "" })}
        </p>
      )}
      {turnsOn && (
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={current.acknowledged} onChange={(event) => change({ acknowledged: event.target.checked })} />{t("cacheSettings.iUnderstandTheRisk")}</label>
      )}
      <div className="flex items-center gap-3">
        <SaveBar dirty={dirty} busy={save.isPending} canSave={!turnsOn || (current.acknowledged && !short)} onSave={() => save.mutate(current)} sticky={false} />
        {data.restart_required && <span className="text-xs text-warn">{t("cacheSettings.savedRestartSolarrTo")}</span>}
      </div>
      {save.isError && <Failed error={save.error}>{t("cacheSettings.refusedTheContainerDoes")}</Failed>}
      {data.notice && <p className="text-xs text-warn">{data.notice}</p>}
    </Card>
  );
}

function MemoryCopyRow({
  label,
  needed,
  enabled,
  running,
  minutes,
  lastSync,
  disabled,
  onEnabled,
  onMinutes,
}: {
  label: string;
  needed: number;
  enabled: boolean;
  running: boolean;
  minutes: number;
  lastSync?: string;
  disabled: boolean;
  onEnabled: (next: boolean) => void;
  onMinutes: (next: number) => void;
}) {
  return (
    <div className="flex flex-wrap items-center gap-4 text-sm">
      <label className="flex min-w-72 items-center gap-2">
        <input type="checkbox" checked={enabled} disabled={disabled} onChange={(event) => onEnabled(event.target.checked)} />
        {label}
      </label>
      <span className="text-xs text-ink-muted">{t("cacheSettings.wouldTake", { needed: formatBytes(needed) })}</span>
      <label className="flex items-center gap-1 text-xs text-ink-muted">
        {t("cacheSettings.copyToDiskEvery")}
        <input
          type="number"
          min={1}
          value={minutes}
          disabled={disabled}
          onChange={(event) => onMinutes(Math.max(1, Number(event.target.value) || 1))}
          className={`${inputStyle} w-16`}
        />
        {t("cacheSettings.min")}
      </label>
      <span className="text-xs text-ink-muted">
        {running ? t("cacheSettings.runningFromRam", { value: lastSync ? `, last copy ${new Date(lastSync).toLocaleTimeString()}` : "" }) : t("cacheSettings.fromDisk")}
      </span>
    </div>
  );
}

/** The SQLite page cache: the size setting (config.yml, applied at the next start), each database's file size and how
 *  full and how effective its cache is. SQLite counts the hits itself, so showing them costs the databases nothing. */
function DatabaseMemoryCard() {
  const queryClient = useQueryClient();
  const memory = useQuery({
    queryKey: ["cache-memory"],
    queryFn: () => ok(api.GET("/cache/memory")),
    refetchInterval: 15_000,
  });
  const [mib, setMib] = useState<number | null>(null);
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (kilobytes: number) => {
      await ok(api.PUT("/cache/memory", { body: { cache_size_kb: kilobytes } }));
    },
    onSuccess: () => {
      setMib(null);
      return queryClient.invalidateQueries({ queryKey: ["cache-memory"] });
    },
  });
  if (memory.isError) return <ReadFailed error={memory.error} />;
  if (!memory.data) return null;
  const data = memory.data;
  const shown = mib ?? Math.round(data.configured_kb / 1024);
  const dirty = shown * 1024 !== data.configured_kb;
  const submit = () => save.mutate(shown * 1024);

  return (
    <form
      className="settings-grid"
      onSubmit={(event) => {
        event.preventDefault();
        submit();
      }}
    >
      <Card
        title={t("cacheSettings.databaseMemory")}
        help={t("cacheSettings.oneCeilingForThe")}
      >
        <div className="flex flex-wrap items-end gap-4">
          <Field label={t("cacheSettings.totalDatabaseCacheCeilingMb")} help={t("cacheSettings.defaultMb", { default_kb: Math.round(data.default_kb / 1024) })} className="w-56">
            <input
              type="number"
              min={128}
              max={16384}
              value={shown}
              onChange={(event) => setMib(Number(event.target.value))}
              className={inputStyle}
            />
          </Field>
          <button
            type="button"
            onClick={() => setMib(Math.round(data.default_kb / 1024))}
            disabled={shown * 1024 === data.default_kb}
            className="mb-5 rounded-md border border-border-subtle px-2 py-1.5 text-xs text-ink-muted hover:text-ink disabled:opacity-50
                       focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
          >{t("cacheSettings.setDefaults")}</button>
          <div className="mb-5">
            <SaveBar dirty={dirty} busy={save.isPending} onSave={submit} sticky={false} error={save.isError ? t("cacheSettings.memoryNotSaved") : null} />
          </div>
        </div>
        {data.restart_required && (
          <p className="text-xs text-warn">
            {t("cacheSettings.savedAsConfiguredKbMb", { configured_kb: Math.round(data.configured_kb / 1024), running_kb: Math.round(data.running_kb / 1024) })}
          </p>
        )}
        {save.isError && <Failed error={save.error}>{t("cacheSettings.thatSizeWasRefused")}</Failed>}
        <ul className="flex flex-col gap-2">
          {data.databases.map((row) => (
            <li key={row.name} className="flex flex-col gap-1">
              <div className="flex items-center justify-between text-xs">
                <span className="font-medium capitalize">{row.name}</span>
                <span className="text-ink-muted">
                  {t("cacheSettings.file", { file_bytes: formatBytes(row.file_bytes), value: row.wal_bytes > 0 ? t("cacheSettings.log", { wal_bytes: formatBytes(row.wal_bytes) }) : "" })}
                </span>
              </div>
              <div className="h-2 overflow-hidden rounded-full bg-canvas">
                <div
                  className="h-full rounded-full bg-accent"
                  style={{ width: `${row.limit_bytes > 0 ? Math.min(100, Math.round((row.used_bytes / row.limit_bytes) * 100)) : 0}%` }}
                />
              </div>
              <span className="text-xs text-ink-muted">
                {row.connections === 0
                  ? t("cacheSettings.cacheFiguresNotAvailable")
                  : t("cacheSettings.cacheOfConnectionsHitRatio", { used_bytes: formatBytes(row.used_bytes), limit_bytes: formatBytes(row.limit_bytes), connections: row.connections, hits: hitRatio(row.hits, row.misses) })}
              </span>
            </li>
          ))}
        </ul>
        <p className="text-xs text-ink-muted">{t("cacheSettings.hitRatiosCountSince")}</p>
      </Card>
    </form>
  );
}

function hitRatio(hits: number | undefined, misses: number | undefined): string {
  const total = (hits ?? 0) + (misses ?? 0);
  if (total === 0) return "no lookups yet";
  return `${(((hits ?? 0) / total) * 100).toFixed(1)}%`;
}

function NamespaceBar({ label, bytes, budgetBytes }: { label: string; bytes?: number; budgetBytes: number }) {
  const used = bytes ?? 0;
  const pct = budgetBytes > 0 ? Math.min(100, Math.round((used / budgetBytes) * 100)) : 0;
  return (
    <div className="flex flex-col gap-1">
      <div className="flex items-center justify-between text-xs">
        <span className="font-medium">{label}</span>
        <span className="text-ink-muted">
          {bytes === undefined ? t("cacheSettings.notMeasured") : budgetBytes > 0 ? `${formatBytes(used)} / ${formatBytes(budgetBytes)}` : t("cacheSettings.noFixedSize", { used: formatBytes(used) })}
        </span>
      </div>
      <div className="h-2.5 overflow-hidden rounded-full bg-canvas">
        <div className="h-full rounded-full bg-accent" style={{ width: `${pct}%` }} />
      </div>
    </div>
  );
}

function BudgetForm({
  report,
  onSave,
  busy,
}: {
  report: CacheReport;
  onSave: (budget: Budget) => void;
  busy: boolean;
}) {
  const [maxGB, setMaxGB] = useState(Math.round(report.max_bytes / GIB));
  const [maxAgeDays, setMaxAgeDays] = useState(report.max_age_days);
  const [imagesShare, setImagesShare] = useState(report.images_share_percent);
  const [minFree, setMinFree] = useState(report.min_free_percent);

  const dirty =
    maxGB !== Math.round(report.max_bytes / GIB) ||
    maxAgeDays !== report.max_age_days ||
    imagesShare !== report.images_share_percent ||
    minFree !== report.min_free_percent;

  const submit = () =>
    onSave({
      max_bytes: maxGB * GIB,
      max_age_days: maxAgeDays,
      images_share_percent: imagesShare,
      metadata_share_percent: 100 - imagesShare,
      min_free_percent: minFree,
    });
  const number = (value: number, set: (next: number) => void, min: number, max?: number) => (
    <input
      type="number"
      min={min}
      max={max}
      value={value}
      onChange={(event) => set(Number(event.target.value))}
      className={inputStyle}
    />
  );

  return (
    <form
      className="settings-grid"
      onSubmit={(event) => {
        event.preventDefault();
        submit();
      }}
    >
      <Card
        title={t("cacheSettings.limits")}
        help={t("cacheSettings.theCacheIsTrimmedWhen")}
      >
        <div className="flex flex-wrap items-start gap-4">
          <Field label={t("cacheSettings.maxSizeGb")} help={t("cacheSettings.0IsAutomatic")} className="w-36">
            {number(maxGB, setMaxGB, 0)}
          </Field>
          <Field label={t("cacheSettings.maxAgeDays")} className="w-36">
            {number(maxAgeDays, setMaxAgeDays, 1)}
          </Field>
          <Field label={t("cacheSettings.imagesShare")} help={t("cacheSettings.metadataGets", { value: 100 - imagesShare })} className="w-36">
            {number(imagesShare, setImagesShare, 0, 100)}
          </Field>
          <Field label={t("cacheSettings.keepDiskFree")} help={t("cacheSettings.0TurnsItOff")} className="w-36">
            {number(minFree, setMinFree, 0, 90)}
          </Field>
        </div>
      </Card>
      <SaveBar dirty={dirty} busy={busy} onSave={submit} />
    </form>
  );
}

function ClearButton({ onClear, busy }: { onClear: () => void; busy: boolean }) {
  const [confirming, setConfirming] = useState(false);

  if (!confirming) {
    return (
      <button
        type="button"
        onClick={() => setConfirming(true)}
        className="flex w-fit items-center gap-1.5 rounded-md border border-border-subtle px-2 py-1
                   text-xs text-ink-muted hover:text-danger focus-visible:outline-2
                   focus-visible:outline-offset-2 focus-visible:outline-accent"
      >
        <Trash2 aria-hidden className="size-3.5" />{t("cacheSettings.clearCache")}</button>
    );
  }
  return (
    <span className="flex items-center gap-2 text-xs">
      <span className="text-ink-muted">{t("cacheSettings.clearEverythingAMissJust")}</span>
      <button
        type="button"
        onClick={() => {
          setConfirming(false);
          onClear();
        }}
        disabled={busy}
       
        className="rounded-md border border-danger px-2 py-1 text-danger disabled:opacity-50
                   focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
      >
        {t("cacheSettings.yesClearIt")}
      </button>
      <button
        type="button"
        onClick={() => setConfirming(false)}
        className="rounded-md border border-border-subtle px-2 py-1 text-ink-muted hover:text-ink"
      >{t("mediaServers.cancel")}</button>
    </span>
  );
}

const inputStyle =
  "w-full rounded-md border border-border-subtle bg-canvas px-2 py-1.5 text-sm text-ink " +
  "focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent";
