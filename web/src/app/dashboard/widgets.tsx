import { useQueries, useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import {
  AlertTriangle, CalendarDays, CheckCircle2, Clock, Compass, Copy, Download, HardDrive, Inbox, Library as LibraryIcon,
  ListChecks, MessageSquare, Network, RefreshCw, ScanLine as ScanIcon, Server, Timer, TrendingUp, TriangleAlert, XCircle, type LucideIcon,
} from "lucide-react";
import type { ComponentType } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { formatBytes } from "@/lib/format";
import { healthMessage } from "@/lib/healthMessage";
import { t, type MessageKey } from "@/lib/i18n";
import { tr } from "@/lib/i18nRich";
import { useAttentionDismissed, useShowCalendar } from "@/lib/interfacePreferences";
import { levelNoun } from "@/lib/libraryLabel";
import { mediaTypeIcon, mediaTypeName } from "@/lib/mediaTypeIcon";
import { useLibraries, useLibraryTree, useRootFolders } from "@/lib/resources";
import { useRunningConversions } from "@/lib/runningConversions";
import { useGridColumns } from "@/lib/useGridColumns";
import { useMediaTypes } from "@/lib/useMediaTypes";
import { isTierVisible, type Tier } from "@/lib/useTier";
import { EmptyState } from "@/ui/EmptyState";

import { isoDate, parseIso } from "../CalendarViews";
import { DashboardDownloads } from "../DashboardDownloads";
import { DiscoverRow } from "../DiscoverRow";
import { nodeStatus } from "../Nodes";
import { peerStateKey } from "../Instances";
import { useReviewCounts } from "../navBadges";
import { ArtistCoverMark, Poster } from "../Poster";
import { pageTier, type Viewer } from "../sections";
import { defaultLevelKey } from "../Sidebar";
import { MetricChart } from "../SystemChart";
import { useViewer } from "../useViewer";
import { Bar, Card, Figure, Status } from "./Card";
import type { WidgetId } from "./layout";

// A scan moves in batches; a slower poll than the status bar is enough for a figure this coarse.
const SCAN_REFRESH_MS = 10_000;
const REFRESH_MS = 30_000;
const LIST = 5;
const COMING_DAYS = 90;

interface BodyProps {
  readonly rows: number;
}

export interface Widget {
  readonly id: WidgetId;
  readonly title: MessageKey;
  readonly tier?: Tier;
  readonly administrator?: boolean;
  readonly Body: ComponentType<BodyProps>;
}

const useSummary = () => useQuery({ queryKey: ["dashboard"], queryFn: () => ok(api.GET("/dashboard")) });

/** A library and the members it groups. */
function useAllLibraries() {
  const tree = useLibraryTree();
  return { query: tree, entries: (tree.data ?? []).flatMap((library) => [library, ...(library.members ?? [])]) };
}

function LibrariesCount() {
  const libraries = useLibraryTree();
  return <Figure icon={LibraryIcon} label={t("dashboard.w.libraries_count")} value={libraries.data?.length.toLocaleString() ?? "–"} to="/settings/libraries" />;
}

function Available() {
  const summary = useSummary();
  return <Figure icon={CheckCircle2} tone="text-ok" label={t("dashboard.w.available")} value={summary.data?.library.files.toLocaleString() ?? "–"} to="/statistics" />;
}

function Wanted() {
  const { query, entries } = useAllLibraries();
  const wanted = entries.reduce((sum, library) => sum + (library.wanted ?? 0), 0);
  return <Figure icon={ListChecks} tone="text-warn" label={t("dashboard.w.wanted")} value={query.data ? wanted.toLocaleString() : "–"} to="/wanted" />;
}

type RootFolder = components["schemas"]["RootFolder"];

export interface Disk {
  readonly folders: readonly RootFolder[];
  readonly free: number;
  readonly total: number;
}

/** Root folders by the filesystem they are on, whose space is counted once; one without an id stands alone. */
export function disks(folders: readonly RootFolder[]): Disk[] {
  const byId = new Map<string, RootFolder[]>();
  for (const folder of folders) {
    const id = folder.filesystem_id ?? `folder ${folder.id}`;
    byId.set(id, [...(byId.get(id) ?? []), folder]);
  }
  return [...byId.values()].map((held) => {
    // An offline folder measures nothing, so the figures come from one that answers.
    const measured = held.find((folder) => folder.online && folder.total_bytes) ?? held[0]!;
    return { folders: held, free: measured.free_bytes ?? 0, total: measured.total_bytes ?? 0 };
  });
}

function FreeSpace() {
  const folders = useRootFolders();
  const { free, total } = disks(folders.data ?? []).reduce((sum, disk) => ({ free: sum.free + disk.free, total: sum.total + disk.total }), { free: 0, total: 0 });
  const label = total > 0 ? t("dashboard.freeOf", { total: formatBytes(total) }) : t("dashboard.w.free_space");
  return <Figure icon={HardDrive} label={label} value={total > 0 ? formatBytes(free) : "–"} to="/storage" />;
}

function Downloads() {
  return (
    <Card icon={Download} title={t("dashboard.w.downloads")} to="/downloads">
      <DashboardDownloads />
    </Card>
  );
}

function Transcoding() {
  const running = useRunningConversions();
  const summary = useQuery({ queryKey: ["transcode", "summary"], queryFn: () => ok(api.GET("/transcode/summary")), refetchInterval: REFRESH_MS });
  return (
    <Card icon={RefreshCw} title={t("dashboard.w.transcoding")} to="/transcoding">
      <Status query={summary} empty={running.length === 0 ? t("dashboard.nothingConverting") : undefined} />
      <ul className="flex flex-col gap-2">
        {running.map((job) => (
          <li key={job.media_object_id} className="flex flex-col gap-1">
            <span className="flex gap-2">
              <span className="min-w-0 flex-1 truncate" title={job.path}>{job.path.split("/").at(-1)}</span>
              <span className="shrink-0 text-xs tabular-nums text-ink-muted">{Math.round(job.percent)} %</span>
            </span>
            <Bar share={job.percent / 100} />
          </li>
        ))}
      </ul>
      {summary.data && (
        <p className="mt-2 text-xs text-ink-muted">
          {t("dashboard.transcodeTotals", { waiting: summary.data.counts.needed.toLocaleString(), saved: formatBytes(Math.max(0, summary.data.totals.saved_bytes)) })}
        </p>
      )}
    </Card>
  );
}

const REVIEW_LABELS: Record<string, MessageKey> = {
  "/review/unidentified": "dashboard.review.unidentified",
  "/review/duplicates": "dashboard.review.duplicates",
  "/review/wrong-library": "dashboard.review.wrongLibrary",
  "/review/defective": "dashboard.review.defective",
  "/review/problems": "dashboard.review.problems",
  "/review/requests": "dashboard.review.requests",
};

const linkStyle = "shrink-0 text-xs text-accent hover:underline";

/** Health warnings and what waits for a decision; hidden until something new arrives after "Hide". */
function Attention() {
  const viewer = useViewer();
  const health = useQuery({ queryKey: ["system-health"], queryFn: () => ok(api.GET("/system/health")) });
  const review = useReviewCounts(viewer);
  const [dismissed, setDismissed] = useAttentionDismissed();
  // A warning whose fix lives on a page this level hides is not shown (2026-09-29).
  const checks = (health.data ?? []).filter((check) => check.link == null || isTierVisible(viewer.tier, pageTier(check.link)));
  const waiting = Object.entries(review.byPath).flatMap(([path, count]) => (count && isTierVisible(viewer.tier, pageTier(path)) ? [{ path, count }] : []));
  const keys = [...checks.map((check) => `${check.id}:${check.message}`), ...waiting.map((entry) => `review:${entry.path}`)];
  if (keys.length > 0 && keys.every((key) => dismissed.includes(key))) return null;
  return (
    <Card
      icon={AlertTriangle}
      title={t("dashboard.needsAttention")}
      to="/status"
      action={keys.length > 0 && <button type="button" onClick={() => setDismissed(keys)} aria-label={t("dashboard.hideNeedsAttention")} className="shrink-0 text-xs text-ink-muted hover:text-ink">{t("dashboard.hide")}</button>}
    >
      <Status query={health} empty={keys.length === 0 ? t("dashboard.nothingNeedsAttention") : undefined} />
      <ul className="flex flex-col gap-2">
        {checks.map((check) => (
          <li key={`${check.id}:${check.message}`} className="flex items-start gap-2">
            {check.severity === "error" ? <XCircle aria-hidden className="mt-0.5 size-4 shrink-0 text-danger" /> : <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-warn" />}
            <span className="min-w-0 flex-1">{healthMessage(check)}</span>
            {check.link != null && <Link to={check.link} className={linkStyle}>{t("dashboard.fix")}</Link>}
          </li>
        ))}
        {waiting.map(({ path, count }) => (
          <li key={path} className="flex items-start gap-2">
            <Inbox aria-hidden className="mt-0.5 size-4 shrink-0 text-warn" />
            <span className="min-w-0 flex-1">{t(REVIEW_LABELS[path]!, { count: count.toLocaleString() })}</span>
            <Link to={path} className={linkStyle}>{t("dashboard.review.open")}</Link>
          </li>
        ))}
      </ul>
    </Card>
  );
}

const POSTER_MIN = 108;
const RECENT_FETCH = 48;
/** The default height holds one row of posters; each further six rows holds one more. */
const ROWS_PER_POSTER_ROW = 6;

function Recent({ rows }: BodyProps) {
  const recent = useQuery({
    queryKey: ["works", "recent"],
    queryFn: () => ok(api.GET("/works", { params: { query: { sort: "imported", dir: "desc", limit: RECENT_FETCH } } })),
  });
  const { ref, columns } = useGridColumns(POSTER_MIN, 14);
  const shown = recent.data?.items.slice(0, columns * Math.max(1, Math.floor(rows / ROWS_PER_POSTER_ROW))) ?? [];
  return (
    <Card icon={Clock} title={t("dashboard.recentlyAdded")} to="/history/added">
      <Status query={recent} />
      {recent.data && recent.data.items.length === 0 && (
        <EmptyState icon={<Inbox aria-hidden className="size-6" />} title={t("dashboard.nothingYetImportedReleases")} action={<Link to="/add" className="rounded-md bg-accent-fill px-3 py-1.5 text-sm text-accent-ink">{t("addAnywhere.addToLibrary")}</Link>} />
      )}
      <ul ref={ref} className="grid gap-3.5" style={{ gridTemplateColumns: `repeat(${columns}, minmax(0, 1fr))` }}>
        {shown.map((work) => (
          <li key={work.id} className="min-w-0">
            <Poster
              subject="works"
              imageId={work.no_artwork && !work.poster_url ? null : work.id}
              title={work.title}
              subtitle={[work.artist ?? mediaTypeName(work.media_type), work.year].filter(Boolean).join(" · ")}
              link={{ to: "/works/$id", params: { id: String(work.id) } }}
              badge={work.artist_cover ? <ArtistCoverMark /> : undefined}
            />
          </li>
        ))}
      </ul>
    </Card>
  );
}

/** The count over every library, and the first group of the first library that has one. */
function Duplicates() {
  const libraries = useLibraries();
  const total = useQuery({ queryKey: ["files-counts", "all"], queryFn: () => ok(api.GET("/library/files-counts", { params: { query: {} } })), staleTime: REFRESH_MS });
  const each = useQueries({
    queries: (total.data?.duplicates ? (libraries.data ?? []) : []).map((library) => ({
      queryKey: ["files-counts", library.id],
      queryFn: () => ok(api.GET("/library/files-counts", { params: { query: { category_id: library.id } } })),
      staleTime: REFRESH_MS,
    })),
  });
  const first = (libraries.data ?? [])[each.findIndex((query) => (query.data?.duplicates ?? 0) > 0)];
  const report = useQuery({
    queryKey: ["duplicates", "first", first?.id],
    queryFn: () => ok(api.GET("/categories/{id}/duplicates", { params: { path: { id: first!.id }, query: { limit: 1 } } })),
    enabled: first !== undefined,
  });
  const group = report.data?.groups[0];
  return (
    <Card icon={Copy} title={t("dashboard.w.duplicates")} to="/review/duplicates">
      <Status query={total} empty={total.data && !total.data.duplicates ? t(total.data.duplicates === undefined ? "dashboard.notCounted" : "dashboard.noDuplicates") : undefined} />
      {group && first && (
        <div className="flex flex-col gap-1">
          <span className="truncate font-medium">{group.title}</span>
          <span className="truncate text-xs text-ink-muted">{[group.artist, first.name].filter(Boolean).join(" · ")}</span>
          <span className="text-xs text-ink-muted">{t("dashboard.copies", { count: group.copies.length, sizes: group.copies.map((copy) => formatBytes(copy.size_bytes)).join(" / ") })}</span>
        </div>
      )}
      {!!total.data?.duplicates && <p className="mt-2 text-xs text-ink-muted">{t("dashboard.duplicateGroups", { count: total.data.duplicates.toLocaleString() })}</p>}
    </Card>
  );
}

function Nodes() {
  const nodes = useQuery({ queryKey: ["nodes"], queryFn: () => ok(api.GET("/nodes")), refetchInterval: REFRESH_MS });
  return (
    <Card icon={Server} title={t("dashboard.w.nodes")} to="/nodes">
      <Status query={nodes} />
      <ul className="flex flex-col gap-2">
        {(nodes.data ?? []).map((node) => (
          <li key={node.id} className="flex items-baseline gap-2">
            <span className="min-w-0 truncate font-medium">{node.name}</span>
            <span className="min-w-0 flex-1 truncate text-xs text-ink-muted">{t(nodeStatus(node))}</span>
            <span className="shrink-0 text-xs tabular-nums text-ink-muted">{t("dashboard.jobsOf", { running: node.running.length, max: node.max_parallel })}</span>
          </li>
        ))}
      </ul>
    </Card>
  );
}

function Federation() {
  const peers = useQuery({ queryKey: ["peers"], queryFn: () => ok(api.GET("/peers")), refetchInterval: REFRESH_MS });
  return (
    <Card icon={Network} title={t("dashboard.w.federation")} to="/connections/instances">
      <Status query={peers} empty={peers.data && peers.data.length === 0 ? t("dashboard.noInstances") : undefined} />
      <ul className="flex flex-col gap-2">
        {(peers.data ?? []).map((peer) => (
          <li key={peer.id} className="flex items-baseline gap-2">
            <span className="min-w-0 flex-1 truncate font-medium">{peer.name}</span>
            <span className={`shrink-0 text-xs ${peer.state === "active" && peer.online ? "text-ok" : "text-ink-muted"}`}>{t(peerStateKey(peer))}</span>
          </li>
        ))}
      </ul>
    </Card>
  );
}

function Storage() {
  const folders = useRootFolders();
  return (
    <Card icon={HardDrive} title={t("dashboard.w.storage")} to="/storage">
      <Status query={folders} />
      <ul className="flex flex-col gap-3">
        {disks(folders.data ?? []).map((disk) => {
          const share = disk.total > 0 ? 1 - disk.free / disk.total : 0;
          const offline = disk.folders.every((folder) => !folder.online);
          const names = disk.folders.map((folder) => folder.label || folder.path);
          return (
            <li key={disk.folders[0]!.id} className="flex flex-col gap-1">
              <span className="flex items-baseline gap-2">
                <span className="min-w-0 flex-1 truncate" title={names.join("\n")}>
                  {names.length === 1 ? names[0] : t("dashboard.diskFolders", { count: names.length })}
                </span>
                <span className="shrink-0 text-xs tabular-nums text-ink-muted">
                  {offline ? t("instances.state.offline") : disk.total > 0 ? t("dashboard.freeOfTotal", { free: formatBytes(disk.free), total: formatBytes(disk.total) }) : ""}
                </span>
              </span>
              <Bar share={share} warn={share >= 0.85 || offline} />
              {names.length > 1 && <span className="text-xs break-words text-ink-muted">{names.join(" · ")}</span>}
            </li>
          );
        })}
      </ul>
    </Card>
  );
}

function ComingSoon() {
  const from = new Date();
  const to = new Date(from);
  to.setDate(to.getDate() + COMING_DAYS);
  const range = { from: isoDate(from), to: isoDate(to) };
  const calendar = useQuery({ queryKey: ["calendar", range.from, range.to, "soon"], queryFn: () => ok(api.GET("/calendar", { params: { query: { ...range, limit: 50 } } })) });
  return (
    <Card icon={CalendarDays} title={t("dashboard.w.coming_soon")} to="/calendar">
      <Status query={calendar} empty={calendar.data && calendar.data.length === 0 ? t("dashboard.nothingComing") : undefined} />
      <ul className="flex flex-col gap-1.5">
        {(calendar.data ?? []).map((entry) => (
          <li key={`${entry.work_id}-${entry.part_id ?? 0}-${entry.release_date}`} className="flex items-baseline gap-2">
            <Link to="/works/$id" params={{ id: String(entry.work_id) }} className="min-w-0 flex-1 truncate hover:text-accent">
              {[entry.artist, entry.title].filter(Boolean).join(" - ")}
            </Link>
            <span className="shrink-0 text-xs tabular-nums text-ink-muted">{entry.release_date.length === 10 ? parseIso(entry.release_date).toLocaleDateString() : entry.release_date}</span>
          </li>
        ))}
      </ul>
    </Card>
  );
}

function Suggested() {
  return (
    <Card icon={Compass} title={t("dashboard.w.suggested")} to="/discover">
      <DiscoverRow />
    </Card>
  );
}

function Growth() {
  const libraries = useLibraryTree();
  return (
    <Card icon={TrendingUp} title={t("dashboard.w.growth")} to="/statistics">
      <MetricChart bare title={t("dashboard.w.growth")} format="bytes" range="month" lines={(libraries.data ?? []).map((library) => ({ label: library.name, series: "library.bytes", scope: String(library.id), also: (library.members ?? []).map((member) => String(member.id)) }))} />
    </Card>
  );
}

/** One row per library: what it holds and what it still wants; a click opens it. */
function Libraries() {
  const libraries = useLibraryTree();
  const mediaTypes = useMediaTypes();
  return (
    <Card icon={LibraryIcon} title={t("dashboard.widget.libraries")} to="/settings/libraries">
      <Status query={libraries} />
      {libraries.data && libraries.data.length === 0 && (
        <p className="text-xs text-ink-muted">
          {tr("dashboard.noLibrary", { link: <Link to="/settings/libraries" className="text-accent underline underline-offset-2">{t("dashboardDownloads.addOne")}</Link> })}
        </p>
      )}
      <ul className="flex flex-col divide-y divide-border-subtle">
        {(libraries.data ?? []).map((library) => {
          const target = defaultLevelKey(library);
          const primary = library.levels[0];
          const Icon: LucideIcon = mediaTypeIcon(library.media_type);
          const row = (
            <>
              <Icon aria-hidden className="size-4 shrink-0 text-accent" />
              <span className="min-w-0 flex-1 truncate font-medium">{library.name}</span>
              {primary?.count != null && (
                <span className="shrink-0 text-xs tabular-nums text-ink-muted">
                  {t("dashboard.libraryItems", { count: primary.count.toLocaleString(), label: levelNoun(primary.count, primary, mediaTypes.find((info) => info.key === library.media_type)) })}
                </span>
              )}
              {(library.wanted ?? 0) > 0 && <span className="shrink-0 text-xs tabular-nums text-warn">{t("dashboard.libraryWanted", { count: (library.wanted ?? 0).toLocaleString() })}</span>}
            </>
          );
          const className = "flex items-center gap-3 py-1.5 hover:text-accent";
          return (
            <li key={library.id}>
              {target ? <Link to="/library/$categoryId/$level" params={{ categoryId: String(library.id), level: target }} className={className}>{row}</Link> : <div className={className}>{row}</div>}
            </li>
          );
        })}
      </ul>
    </Card>
  );
}

/** One scan: its running count against what the last scan found. The last count is an estimate, so the
 *  bar stops short of full and a first scan shows the count alone. */
function Scans() {
  const scans = useQuery({ queryKey: ["scans"], queryFn: () => ok(api.GET("/scans")), refetchInterval: SCAN_REFRESH_MS });
  const running = scans.data?.scans ?? [];
  return (
    <Card icon={ScanIcon} title={t("dashboard.section.scanning")}>
      <Status query={scans} empty={scans.data && running.length === 0 ? t("dashboard.noScan") : undefined} />
      <ul className="flex flex-col gap-2">
        {running.map((scan) => {
          const expected = scan.files_expected;
          const share = expected > 0 ? Math.min(scan.files_seen / expected, 0.99) : null;
          const seen = scan.files_seen.toLocaleString();
          return (
            <li key={scan.root_folder_id} className="flex flex-col gap-1">
              <span className="flex items-baseline justify-between gap-3">
                <span className="min-w-0 truncate" title={scan.path}>{scan.library || scan.path}</span>
                <span className="shrink-0 text-xs tabular-nums text-ink-muted">
                  {share !== null ? t("dashboard.ofAboutFiles", { seen, expected: expected.toLocaleString() }) : t("dashboard.filesSoFar", { seen, value: scan.full ? "" : "changed " })}
                </span>
              </span>
              {share !== null && (
                <div role="progressbar" aria-label={t("dashboard.scanOf", { library: scan.library || scan.path })} aria-valuenow={Math.round(share * 100)} aria-valuemin={0} aria-valuemax={100}>
                  <Bar share={share} />
                </div>
              )}
            </li>
          );
        })}
      </ul>
    </Card>
  );
}

function Problems() {
  const findings = useQuery({ queryKey: ["findings", "summary", "all"], queryFn: () => ok(api.GET("/library/findings/summary", { params: { query: {} } })), refetchInterval: REFRESH_MS });
  const open = findings.data?.checks.filter((check) => check.open > 0) ?? [];
  return (
    <Card icon={TriangleAlert} title={t("dashboard.w.problems")} to="/review/problems">
      <Status query={findings} empty={findings.data && open.length === 0 ? t("dashboard.noProblems") : undefined} />
      <ul className="flex flex-col gap-1.5">
        {open.map((check) => (
          <li key={check.key} className="flex items-baseline gap-2">
            <span className="min-w-0 flex-1 truncate">{t(`finding.${check.key}.label` as MessageKey)}</span>
            <span className="shrink-0 text-xs tabular-nums text-ink-muted">{check.open.toLocaleString()}</span>
          </li>
        ))}
      </ul>
    </Card>
  );
}

function Requests() {
  const requests = useQuery({ queryKey: ["requests", "dashboard"], queryFn: () => ok(api.GET("/requests", { params: { query: { state: "PENDING", limit: LIST } } })), refetchInterval: REFRESH_MS });
  return (
    <Card icon={MessageSquare} title={t("dashboard.w.requests")} to="/review/requests">
      <Status query={requests} empty={requests.data && requests.data.items.length === 0 ? t("dashboard.noRequests") : undefined} />
      <ul className="flex flex-col gap-1.5">
        {(requests.data?.items ?? []).map((request) => (
          <li key={request.id} className="flex items-baseline gap-2">
            <span className="min-w-0 flex-1 truncate">{request.title}</span>
            <span className="shrink-0 text-xs text-ink-muted">{request.username}</span>
          </li>
        ))}
      </ul>
    </Card>
  );
}

const JOB_STATES = ["pending", "running", "failed", "succeeded", "cancelled"] as const;

/** The job figures and what runs next. */
function Schedule() {
  const summary = useSummary();
  const schedules = useQuery({ queryKey: ["schedules"], queryFn: () => ok(api.GET("/schedules")), refetchInterval: REFRESH_MS });
  const next = (schedules.data ?? [])
    .filter((schedule) => schedule.enabled && schedule.next_run_at)
    .sort((a, b) => a.next_run_at!.localeCompare(b.next_run_at!))
    .slice(0, LIST);
  return (
    <Card icon={Timer} title={t("dashboard.w.schedule")} to="/status/schedule">
      {summary.data && (
        <ul className="flex flex-wrap gap-x-4 gap-y-1 text-xs">
          {JOB_STATES.map((state) => (
            <li key={state}>
              <Link to="/history/jobs" className="hover:text-accent">
                <span className="text-ink-muted">{t(`dashboard.tile.${state === "pending" ? "queued" : state === "succeeded" ? "done" : state}`)}</span>{" "}
                <span className="tabular-nums">{summary.data.jobs[state].toLocaleString()}</span>
              </Link>
            </li>
          ))}
        </ul>
      )}
      <Status query={schedules} />
      <ul className="mt-2 flex flex-col gap-1.5">
        {next.map((schedule) => (
          <li key={schedule.key} className="flex items-baseline gap-2">
            <span className="min-w-0 flex-1 truncate">{schedule.name}</span>
            <span className="shrink-0 text-xs tabular-nums text-ink-muted">{new Date(schedule.next_run_at!).toLocaleString()}</span>
          </li>
        ))}
      </ul>
    </Card>
  );
}

export const WIDGETS: readonly Widget[] = [
  { id: "libraries_count", title: "dashboard.w.libraries_count", Body: LibrariesCount },
  { id: "available", title: "dashboard.w.available", Body: Available },
  { id: "wanted", title: "dashboard.w.wanted", Body: Wanted },
  { id: "free_space", title: "dashboard.w.free_space", administrator: true, Body: FreeSpace },
  { id: "downloads", title: "dashboard.w.downloads", Body: Downloads },
  { id: "transcoding", title: "dashboard.w.transcoding", administrator: true, tier: "advanced", Body: Transcoding },
  { id: "attention", title: "dashboard.needsAttention", administrator: true, Body: Attention },
  { id: "recent", title: "dashboard.recentlyAdded", Body: Recent },
  { id: "duplicates", title: "dashboard.w.duplicates", administrator: true, tier: "advanced", Body: Duplicates },
  { id: "nodes", title: "dashboard.w.nodes", administrator: true, Body: Nodes },
  { id: "federation", title: "dashboard.w.federation", administrator: true, tier: "advanced", Body: Federation },
  { id: "storage", title: "dashboard.w.storage", administrator: true, tier: "advanced", Body: Storage },
  { id: "coming_soon", title: "dashboard.w.coming_soon", Body: ComingSoon },
  { id: "suggested", title: "dashboard.w.suggested", Body: Suggested },
  { id: "growth", title: "dashboard.w.growth", administrator: true, Body: Growth },
  { id: "libraries", title: "dashboard.widget.libraries", Body: Libraries },
  { id: "scans", title: "dashboard.section.scanning", Body: Scans },
  { id: "problems", title: "dashboard.w.problems", administrator: true, Body: Problems },
  { id: "requests", title: "dashboard.w.requests", administrator: true, Body: Requests },
  { id: "schedule", title: "dashboard.w.schedule", administrator: true, Body: Schedule },
];

/** The widgets this person may see at their level, without those whose feature is off. */
export function visibleWidgets(viewer: Viewer, off: ReadonlySet<WidgetId>): Map<WidgetId, Widget> {
  const allowed = WIDGETS.filter((widget) => isTierVisible(viewer.tier, widget.tier ?? "normal") && (viewer.administrator || !widget.administrator) && !off.has(widget.id));
  return new Map(allowed.map((widget) => [widget.id, widget]));
}

/** Widgets whose feature is switched off. */
export function useSwitchedOff(): ReadonlySet<WidgetId> {
  const [calendar] = useShowCalendar();
  return new Set<WidgetId>(calendar ? [] : ["coming_soon"]);
}
