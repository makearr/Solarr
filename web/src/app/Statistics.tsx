import { Link, useParams } from "@tanstack/react-router";
import { PageHeader } from "@/ui/PageHeader";
import { useQuery } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { vocabularyOf, t } from "@/lib/i18n";
import { sizeText, sizeTone } from "@/lib/targetCloseness";
import { useLibrary } from "@/lib/useLibrary";
import { Chip } from "@/ui/Chip";
import { useMediaTypes } from "@/lib/useMediaTypes";
import { formatBytes } from "@/lib/format";


const OUTCOME_LABELS: Record<string, string> = {
  ACCEPT: t("statistics.acceptable"),
  REJECT: t("statistics.rejected"),
  DEFER: t("statistics.waitingForFacts"),
};

const STATE_LABELS: Record<string, string> = {
  COMPLETE: t("peopleIndex.complete"),
  PARTIAL: t("workWanted.partial"),
  MISSING: t("workIndex.status.missing"),
  UPGRADABLE: t("statistics.belowCutoff"),
  IMPORTED: t("notifications.imported"),
  CLEANED: t("statistics.importedAndCleanedUp"),
  IMPORTING: t("libraryFileManagement.importing"),
  FAILED: t("dashboard.tile.failed"),
  SENT: t("watch.inProgress"),
  PREPARED: t("statistics.prepared"),
};

type FileFigures = components["schemas"]["StatisticsFiles"][];

/** A bar per value of one measured attribute (video codec, resolution, HDR, audio): files and bytes, biggest first. */
function Breakdown({ title, note, rows }: { title: string; note: string; rows: FileFigures | undefined }) {
  if (!rows || rows.length === 0) return null;
  const total = rows.reduce((sum, row) => sum + row.bytes, 0);
  const files = rows.reduce((sum, row) => sum + row.files, 0);
  return (
    <section className="flex flex-col gap-2">
      <h2 className="text-sm font-medium">{title}</h2>
      <p className="text-xs text-ink-muted">
        {t("statistics.files", { files, total: formatBytes(total), note })}
      </p>
      <ul className="flex flex-col gap-1.5">
        {[...rows]
          .sort((a, b) => b.bytes - a.bytes)
          .map((row) => (
            <li key={row.key} className="flex items-center gap-3 text-sm">
              <span className="w-20 shrink-0 truncate uppercase sm:w-28" title={row.key}>
                {row.key}
              </span>
              <span className="relative h-3 min-w-8 flex-1 overflow-hidden rounded-full bg-canvas">
                <span className="absolute inset-y-0 left-0 rounded-full bg-accent" style={{ width: `${total > 0 ? Math.max(1, Math.round((row.bytes / total) * 100)) : 0}%` }} />
              </span>
              <span className="shrink-0 text-right text-xs tabular-nums text-ink-muted sm:w-44">
                {t("statistics.files2", { files: row.files, bytes: formatBytes(row.bytes) })}
              </span>
            </li>
          ))}
      </ul>
    </section>
  );
}

type WorkFigures = components["schemas"]["StatisticsSeries"][];

/** The works that take most space, or have most parts missing, each a link to its page. */
function WorkList({ title, note, rows, categoryId, gaps }: { title: string; note: string; rows: WorkFigures | undefined; categoryId: string; gaps?: boolean }) {
  if (!rows || rows.length === 0) return null;
  const largest = Math.max(1, ...rows.map((row) => (gaps ? (row.missing ?? 0) : (row.bytes ?? 0))));
  return (
    <section className="flex flex-col gap-2">
      <h2 className="text-sm font-medium">{title}</h2>
      <p className="text-xs text-ink-muted">{note}</p>
      <ul className="flex flex-col gap-1.5">
        {rows.map((row) => {
          const value = gaps ? (row.missing ?? 0) : (row.bytes ?? 0);
          return (
            <li key={row.series_id} className="flex flex-wrap items-center gap-x-3 gap-y-1 text-sm sm:flex-nowrap">
              <Link to="/library/$categoryId/works/$workId" params={{ categoryId, workId: String(row.series_id) }} className="w-full shrink-0 truncate hover:underline sm:w-56" title={row.title}>
                {row.title}
              </Link>
              <span className="relative h-3 min-w-8 flex-1 overflow-hidden rounded-full bg-canvas">
                <span className="absolute inset-y-0 left-0 rounded-full bg-accent" style={{ width: `${Math.max(1, Math.round((value / largest) * 100))}%` }} />
              </span>
              <span className="shrink-0 text-right text-xs tabular-nums text-ink-muted sm:w-52">
                {gaps
                  ? t("statistics.missing", { missing: row.missing ?? 0, value: (row.unaired ?? 0) > 0 ? ` · ${row.unaired} to come` : "" })
                  : t("statistics.files2", { files: row.files ?? 0, bytes: formatBytes(row.bytes ?? 0) })}
              </span>
            </li>
          );
        })}
      </ul>
    </section>
  );
}

/** Where a figure leads: the filtered view that shows exactly those items. */
function StatTile({ value, label, note, to, search }: { value: string; label: string; note?: string; to?: string; search?: Record<string, string> }) {
  const body = (
    <>
      <span className="text-2xl font-semibold tabular-nums">{value}</span>
      <span className="text-xs text-ink-muted">{label}</span>
      {note !== undefined && <span className="text-xs tabular-nums text-ink-muted">{note}</span>}
    </>
  );
  const className = "flex flex-col rounded-lg border border-border-subtle bg-surface p-3";
  return (
    <li>
      {to === undefined ? (
        <div className={className}>{body}</div>
      ) : (
        <Link to={to} search={search} className={`${className} hover:border-accent`}>
          {body}
        </Link>
      )}
    </li>
  );
}

const share = (part: number, whole: number) => (whole > 0 ? `${Math.round((part / whole) * 100)}%` : "0%");

/** How many files the library holds and how many are identified, and how many wanted items are still missing. */
function FilesSection({ totalFiles, unidentified, states, items, categoryId, worksLevel }: {
  totalFiles: number;
  unidentified: number;
  states: components["schemas"]["StatisticsCount"][];
  items: string;
  categoryId: string;
  worksLevel: string;
}) {
  const identified = Math.max(0, totalFiles - unidentified);
  const wanted = states.reduce((sum, row) => sum + row.count, 0);
  const missing = states.find((row) => row.key === "MISSING")?.count ?? 0;
  return (
    <section className="flex flex-col gap-2">
      <h2 className="text-sm font-medium">{t("tab.files")}</h2>
      <p className="text-xs text-ink-muted">{t("statistics.filesIntro", { items })}</p>
      <ul className="grid gap-2 sm:grid-cols-2 lg:grid-cols-4">
        <StatTile value={String(totalFiles)} label={t("statistics.filesInTheLibrary")} to={`/library/${categoryId}/${worksLevel}`} />
        <StatTile value={String(identified)} label={t("workIndex.identified")} note={share(identified, totalFiles)} />
        <StatTile value={String(unidentified)} label={t("statistics.notIdentified")} note={share(unidentified, totalFiles)} to="/unidentified" />
        <StatTile value={String(missing)} label={t("statistics.wantedButMissing", { items })} note={`${share(missing, wanted)} of ${wanted} wanted`} to={`/library/${categoryId}/wanted`} />
      </ul>
      <ul className="grid gap-2 sm:grid-cols-2 lg:grid-cols-4">
        {states.filter((row) => row.key !== "MISSING").map((row) => {
          const target = stateLink(categoryId, worksLevel, row.key);
          return <StatTile key={row.key} value={String(row.count)} label={STATE_LABELS[row.key] ?? row.key} to={target.to} search={target.search} />;
        })}
      </ul>
    </section>
  );
}

/** Space the library's files use and how much is free on the disks under its root folders. */
function StorageSection({ usedBytes, categoryId }: { usedBytes: number; categoryId: string }) {
  const roots = useQuery({ queryKey: ["rootfolders"], queryFn: () => ok(api.GET("/rootfolders")) });
  const mine = (roots.data ?? []).filter((root) => (root.categories ?? []).some((attached) => String(attached.id) === categoryId));
  // Roots on one filesystem share their free space, so each filesystem counts once.
  const disks = new Map<string, { total: number; free: number }>();
  for (const root of mine) disks.set(root.filesystem_id || `root-${root.id}`, { total: root.total_bytes ?? 0, free: root.free_bytes ?? 0 });
  const free = [...disks.values()].reduce((sum, disk) => sum + disk.free, 0);
  const total = [...disks.values()].reduce((sum, disk) => sum + disk.total, 0);
  return (
    <section className="flex flex-col gap-2">
      <h2 className="text-sm font-medium">{t("statistics.storage")}</h2>
      <ul className="grid gap-2 sm:grid-cols-3">
        <StatTile value={formatBytes(usedBytes)} label={t("statistics.usedByTheLibrary")} />
        <StatTile value={total > 0 ? formatBytes(free) : "unknown"} label={t("workIndex.status.present")} note={total > 0 ? `${share(free, total)} of ${formatBytes(total)}` : undefined} />
      </ul>
    </section>
  );
}

function stateLink(categoryId: string, worksLevel: string, state: string): { to: string; search?: Record<string, string> } {
  if (state === "COMPLETE") return { to: `/library/${categoryId}/${worksLevel}` };
  if (state === "UPGRADABLE") return { to: `/library/${categoryId}/wanted`, search: { view: "cutoff" } };
  return { to: `/library/${categoryId}/wanted` };
}

/** One library's statistics (section 21.12), read from the rollup the background job computed: composition,
 *  completeness and the last month's downloads, in the words of the library's type. */
export function Statistics() {
  const { categoryId } = useParams({ strict: false }) as { categoryId?: string };
  const stats = useQuery({
    queryKey: ["statistics", categoryId],
    enabled: categoryId !== undefined,
    queryFn: () => ok(api.GET("/categories/{id}/statistics", { params: { path: { id: Number(categoryId) } } })),
  });
  const data = stats.data;
  const library = useLibrary(categoryId ?? "");
  const info = useMediaTypes().find((type) => type.key === library?.media_type);
  const words = vocabularyOf(info);
  const worksLevel = library?.levels.find((level) => level.entity === "work")?.key ?? "works";
  // A type wanted part by part keeps one wanted item per group (Sonarr's seasons); others one per work.
  const items = info?.wanted_grain === "part" ? words.groups : words.works;
  // The picture figures are measured only for video, so their presence says the library holds some.
  const video = (data?.files_by_video_codec ?? []).length > 0;
  const totalFiles = (data?.files_by_codec ?? []).reduce((sum, row) => sum + row.files, 0);
  const totalBytes = (data?.files_by_codec ?? []).reduce((sum, row) => sum + row.bytes, 0);
  const growth = data?.growth_by_month ?? [];
  const largestMonth = Math.max(1, ...growth.map((row) => row.bytes));
  const decisions = (data?.decisions_by_outcome ?? []).reduce((sum, row) => sum + row.count, 0);

  return (
    <div className="mx-auto flex h-full max-w-4xl flex-col gap-6 overflow-y-auto p-6">
      <header className="flex flex-col gap-1">
        <PageHeader title={t("nav.statistics")} />
        <p className="text-sm text-ink-muted">
          {data?.computed_at
            ? t("statistics.asOfComputedOnceADay", { value: new Date(data.computed_at).toLocaleString() })
            : t("statistics.notComputedYetItRunsOnce")}
        </p>
      </header>
      {stats.isLoading && <p className="text-sm text-ink-muted">{t("mediaServers.loading")}</p>}
      {stats.error !== null && <p className="text-sm text-danger">{t("statistics.theStatisticsCouldNot")}</p>}

      {data && (
        <>
          <Searching
            windowDays={data.window_days}
            searches={data.searches}
            mostSearched={data.most_searched}
            categoryId={categoryId ?? ""}
            group={words.Group ?? t("diskSettings.group")}
          />

          {data.indexers !== undefined && data.indexers.length > 0 && (
            <section className="flex flex-col gap-2">
              <h2 className="text-sm font-medium">{t("statistics.indexersLastWindowDaysDays", { window_days: data.window_days })}</h2>
              <ul className="flex flex-col divide-y divide-border-subtle rounded-lg border border-border-subtle bg-surface">
                {data.indexers.map((row) => (
                  <li key={row.name} className="flex items-center gap-3 px-3 py-2 text-sm">
                    <span className="min-w-0 flex-1 truncate">{row.name}</span>
                    <span className="shrink-0 text-xs text-ink-muted tabular-nums">
                      {t("statistics.grabbedImportedFailed", { grabbed: row.grabbed, imported: row.imported, failed: row.failed })}
                    </span>
                  </li>
                ))}
              </ul>
            </section>
          )}

          <section className="flex flex-col gap-2">
            <h2 className="text-sm font-medium">{t("statistics.acquisitionLastWindowDaysDays", { window_days: data.window_days })}</h2>
            <ul className="grid gap-2 sm:grid-cols-2 lg:grid-cols-4">
              {data.downloads_by_state.map((row) => (
                <li key={row.key}>
                  <Link
                    to="/activity/history"
                    className="flex flex-col rounded-lg border border-border-subtle bg-surface p-3 hover:border-accent"
                  >
                    <span className="text-2xl font-semibold tabular-nums">{row.count}</span>
                    <span className="text-xs text-ink-muted">{STATE_LABELS[row.key] ?? row.key}</span>
                  </Link>
                </li>
              ))}
              {data.downloads_by_state.length === 0 && <li className="text-sm text-ink-muted">{t("statistics.noDownloadsInThis")}</li>}
            </ul>
          </section>
          <FilesSection
            totalFiles={totalFiles}
            unidentified={data.files_unidentified ?? 0}
            states={data.works_by_state}
            items={items ?? "items"}
            categoryId={categoryId ?? ""}
            worksLevel={worksLevel}
          />
          <StorageSection usedBytes={totalBytes} categoryId={categoryId ?? ""} />
          {(data.quality_vs_target ?? []).length > 0 && (
            <section className="flex flex-col gap-2">
              <h2 className="text-sm font-medium">{t("statistics.qualityAgainstTheTarget")}</h2>
              <p className="text-xs text-ink-muted">{t("statistics.monitoredFilesTheQualityProfile")}</p>
              <ul className="flex flex-col gap-1.5">
                {(data.quality_vs_target ?? []).map((row) => (
                  <li key={row.key} className="flex items-center gap-3 text-sm">
                    <span className="w-28 shrink-0 capitalize">{row.key}</span>
                    <span className="flex-1 text-xs tabular-nums text-ink-muted">
                      {t("statistics.ofMeetTheTargetBelowIt", { judged: row.judged - row.below_target, judged2: row.judged, below_target: row.below_target, below_cutoff: row.below_cutoff })}
                    </span>
                  </li>
                ))}
              </ul>
              {(data.worst_files ?? []).length > 0 && (
                <>
                  <h3 className="mt-1 text-xs font-medium text-ink-muted">{t("statistics.furthestFromTheTarget")}</h3>
                  <ul className="flex flex-col divide-y divide-border-subtle rounded-lg border border-border-subtle bg-surface">
                    {(data.worst_files ?? []).map((file) => (
                      <li key={`${file.work_id}|${file.media_ref ?? ""}`} className="flex items-center gap-3 px-3 py-1.5 text-sm">
                        <Link to="/works/$id" params={{ id: String(file.work_id) }} className="min-w-0 flex-1 truncate hover:underline">
                          {file.title}
                          {file.media_ref ? <span className="text-ink-muted"> · {file.media_ref}</span> : null}
                        </Link>
                        <Chip tone={file.percent < 50 ? "danger" : "warn"}>{t("statistics.ofTheTarget", { percent: file.percent })}</Chip>
                      </li>
                    ))}
                  </ul>
                </>
              )}
            </section>
          )}
          <TargetSize categoryId={categoryId ?? ""} />
          {video && (
            <>
              <Breakdown title={t("release.claim.resolution")} note={t("statistics.asTheProbeMeasuredEachFile")} rows={data.files_by_resolution} />
              <Breakdown title={t("release.claim.video_codec")} note={t("statistics.asTheProbeMeasuredEachFile")} rows={data.files_by_video_codec} />
              <Breakdown title={t("release.claim.hdr")} note={t("statistics.filesWithoutAnHdrFormatCount")} rows={data.files_by_hdr} />
              <Breakdown title={t("transcode.lane.audio")} note={t("statistics.codecAndChannelLayoutOfThe")} rows={data.files_by_audio} />
            </>
          )}
          <WorkList title={t("statistics.biggest", { works: words.works ?? "" })} note={`The 6 ${words.works} taking most space, each file counted once.`} rows={data.series_by_size} categoryId={categoryId ?? ""} />
          <WorkList
            title={t("searching.split.gap")}
            note={t("statistics.monitoredWithoutAFileTheOnes", { parts: words.parts ?? "" })}
            rows={data.series_gaps}
            categoryId={categoryId ?? ""}
            gaps
          />
          <section className="flex flex-col gap-2">
            <h2 className="text-sm font-medium">{video ? t("statistics.audioCodecsByFile") : t("statistics.composition")}</h2>
            <p className="text-xs text-ink-muted">
              {t("statistics.filesByAudioCodecFilesThe", { totalFiles, totalBytes: formatBytes(totalBytes) })}
            </p>
            <ul className="flex flex-col gap-1.5">
              {[...data.files_by_codec].sort((a, b) => b.bytes - a.bytes).map((row) => (
                <li key={row.key} className="flex items-center gap-3 text-sm">
                  <span className="w-20 shrink-0 uppercase">{row.key}</span>
                  <span className="relative h-3 min-w-8 flex-1 overflow-hidden rounded-full bg-canvas">
                    <span
                      className="absolute inset-y-0 left-0 rounded-full bg-accent"
                      style={{ width: `${totalBytes > 0 ? Math.max(1, Math.round((row.bytes / totalBytes) * 100)) : 0}%` }}
                    />
                  </span>
                  <span className="shrink-0 text-right text-xs tabular-nums text-ink-muted sm:w-44">
                    {t("statistics.files2", { files: row.files, bytes: formatBytes(row.bytes) })}
                  </span>
                </li>
              ))}
              {data.files_by_codec.length === 0 && <li className="text-sm text-ink-muted">{t("statistics.noFilesYet")}</li>}
            </ul>
          </section>

          <section className="flex flex-col gap-2">
            <h2 className="text-sm font-medium">{t("statistics.growth")}</h2>
            <p className="text-xs text-ink-muted">
              {t("statistics.filesByTheMonth")}
            </p>
            <ul className="flex flex-col gap-1.5">
              {growth.map((row) => (
                <li key={row.key} className="flex items-center gap-3 text-sm">
                  <span className="w-20 shrink-0 tabular-nums">{row.key}</span>
                  <span className="relative h-3 min-w-8 flex-1 overflow-hidden rounded-full bg-canvas">
                    <span
                      className="absolute inset-y-0 left-0 rounded-full bg-accent"
                      style={{ width: `${Math.max(1, Math.round((row.bytes / largestMonth) * 100))}%` }}
                    />
                  </span>
                  <span className="shrink-0 text-right text-xs tabular-nums text-ink-muted sm:w-44">
                    {t("statistics.files2", { files: row.files, bytes: formatBytes(row.bytes) })}
                  </span>
                </li>
              ))}
              {growth.length === 0 && <li className="text-sm text-ink-muted">{t("statistics.noFilesYet")}</li>}
            </ul>
          </section>

          <section className="flex flex-col gap-2">
            <h2 className="text-sm font-medium">{t("statistics.decisionsWindow", { days: data.window_days })}</h2>
            <p className="text-xs text-ink-muted">
              {t("statistics.releasesJudgedAgainstYourProfilesWhichever", { decisions })}
            </p>
            <ul className="grid gap-2 sm:grid-cols-3">
              {data.decisions_by_outcome.map((row) => (
                <li key={row.key} className="flex flex-col rounded-lg border border-border-subtle bg-surface p-3">
                  <span className="text-2xl font-semibold tabular-nums">{row.count}</span>
                  <span className="text-xs text-ink-muted">{OUTCOME_LABELS[row.key] ?? row.key}</span>
                </li>
              ))}
              {data.decisions_by_outcome.length === 0 && <li className="text-sm text-ink-muted">{t("statistics.noReleasesJudgedIn")}</li>}
            </ul>
          </section>

        </>
      )}
    </div>
  );
}

/** How well searching works: how often a search finds a release the library accepts, and what keeps not being found. */
function Searching({
  windowDays,
  searches,
  mostSearched,
  categoryId,
  group,
}: {
  windowDays: number;
  searches: components["schemas"]["StatisticsSearches"] | undefined;
  mostSearched: components["schemas"]["StatisticsSearchedItem"][] | undefined;
  categoryId: string;
  group: string;
}) {
  const searched = searches?.searched ?? 0;
  const found = searches?.found ?? 0;
  const tiles: [string, string][] = [
    [String(searched), "Searches"],
    [String(found), t("statistics.foundSomething")],
    [searched > 0 ? `${Math.round((found / searched) * 100)}%` : "–", t("statistics.foundRate")],
    [found > 0 ? (searched / found).toFixed(1) : "–", t("statistics.searchesPerFind")],
  ];
  return (
    <section className="flex flex-col gap-2">
      <h2 className="text-sm font-medium">{t("statistics.searchingLastWindowdaysDays", { windowDays })}</h2>
      <p className="text-xs text-ink-muted">
        {t("statistics.automaticAndManualSearchesOne")}
      </p>
      <ul className="grid gap-2 sm:grid-cols-2 lg:grid-cols-4">
        {tiles.map(([value, label]) => (
          <li key={label} className="flex flex-col rounded-lg border border-border-subtle bg-surface p-3">
            <span className="text-2xl font-semibold tabular-nums">{value}</span>
            <span className="text-xs text-ink-muted">{label}</span>
          </li>
        ))}
      </ul>
      <h3 className="mt-2 text-sm font-medium">{t("statistics.searchedMostStillMissing")}</h3>
      {mostSearched === undefined || mostSearched.length === 0 ? (
        <p className="text-sm text-ink-muted">{t("statistics.nothingHasBeenSearched")}</p>
      ) : (
        <ul className="flex flex-col divide-y divide-border-subtle rounded-lg border border-border-subtle bg-surface">
          {mostSearched.map((item) => (
            <li key={`${item.work_id}:${item.media_ref ?? ""}`} className="flex items-center gap-3 px-3 py-2 text-sm">
              <Link
                to="/library/$categoryId/works/$workId"
                params={{ categoryId, workId: String(item.work_id) }}
                className="min-w-0 flex-1 truncate hover:underline"
              >
                {item.lead ? `${item.lead} – ` : ""}
                {item.title}
                {item.media_ref ? <span className="text-ink-muted"> · {groupLabel(item.media_ref, group)}</span> : null}
              </Link>
              <span className="shrink-0 text-xs text-ink-muted tabular-nums">
                {t("statistics.searchesLast", { searches: item.searches, value: new Date(item.last_searched_at).toLocaleDateString() })}
              </span>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

/** groupLabel reads a group reference such as "s02" as "Season 2", in the library's own word for a group. */
function groupLabel(ref: string, group: string): string {
  const number = /^[a-z](\d+)$/.exec(ref)?.[1];
  return number === undefined ? ref : `${group} ${Number(number)}`;
}

/** How far the library's video files are from the size its target expects, and the files furthest off it. */
function TargetSize({ categoryId }: { categoryId: string }) {
  const size = useQuery({
    queryKey: ["target-size", categoryId],
    enabled: categoryId !== "",
    queryFn: () => ok(api.GET("/categories/{id}/target-size", { params: { path: { id: Number(categoryId) } } })),
  });
  const data = size.data;
  if (!data || data.judged === 0) return null;
  const buckets = [
    { label: t("statistics.onTheTarget"), note: "within 10%", count: data.on_target, bar: "bg-ok" },
    { label: t("statistics.aBitOff"), note: "10% to 25%", count: data.a_bit_off, bar: "bg-caution" },
    { label: t("statistics.furtherOff"), note: "25% to 50%", count: data.further_off, bar: "bg-orange" },
    { label: t("statistics.farOff"), note: "half or double and beyond", count: data.far_off, bar: "bg-danger" },
  ];
  return (
    <section className="flex flex-col gap-2">
      <h2 className="text-sm font-medium">{t("statistics.sizeAgainstTheTarget")}</h2>
      <p className="text-xs text-ink-muted">
        {t("statistics.bitrateIntro", { kbps: data.expected_kbps, count: data.judged })}
      </p>
      <ul className="grid gap-2 sm:grid-cols-2 lg:grid-cols-4">
        {buckets.map((bucket) => (
          <li key={bucket.label} className="flex flex-col gap-1 rounded-lg border border-border-subtle bg-surface p-3">
            <span className="text-2xl font-semibold tabular-nums">{bucket.count}</span>
            <span className="relative h-1.5 overflow-hidden rounded-full bg-canvas">
              <span className={`absolute inset-y-0 left-0 rounded-full ${bucket.bar}`} style={{ width: `${Math.round((bucket.count / data.judged) * 100)}%` }} />
            </span>
            <span className="text-xs text-ink-muted">
              {bucket.label} · {bucket.note}
            </span>
          </li>
        ))}
      </ul>
      <FileList title={t("statistics.furthestBelowTheTarget")} files={data.furthest_below} />
      <FileList title={t("statistics.furthestAboveTheTarget")} files={data.furthest_above} />
    </section>
  );
}

function FileList({ title, files }: { title: string; files: components["schemas"]["TargetSizeFile"][] }) {
  if (files.length === 0) return null;
  return (
    <>
      <h3 className="mt-1 text-xs font-medium text-ink-muted">{title}</h3>
      <ul className="flex flex-col divide-y divide-border-subtle rounded-lg border border-border-subtle bg-surface">
        {files.map((file) => (
          <li key={file.media_object_id} className="flex items-center gap-3 px-3 py-1.5 text-sm">
            <Link to="/works/$id" params={{ id: String(file.work_id) }} className="min-w-0 flex-1 truncate hover:underline">
              {file.title}
              {file.media_ref ? <span className="text-ink-muted"> · {file.media_ref}</span> : null}
            </Link>
            {file.size_bytes != null && <span className="shrink-0 text-xs tabular-nums text-ink-muted">{formatBytes(file.size_bytes)}</span>}
            <Chip tone={sizeTone(file.size_pct)}>{sizeText(file.size_pct)}</Chip>
          </li>
        ))}
      </ul>
    </>
  );
}
