import { useDensityScale } from "@/lib/density";
import { useRef, useState } from "react";
import { Link, useParams } from "@tanstack/react-router";
import type { LinkProps } from "@tanstack/react-router";
import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { ArrowDown, ArrowUp, Columns3, Inbox } from "lucide-react";
import { t } from "@/lib/i18n";

import { api, ok } from "@/api/client";
import { albumStatusFill, albumStatusLabel } from "@/lib/albumStatus";
import { usePreference } from "@/lib/usePreference";
import { useWhenChanged } from "@/lib/useWhenChanged";
import { useLibraryList } from "@/list/useLibraryList";
import { useGridMetrics } from "@/list/useGridMetrics";
import { PosterGrid } from "@/list/PosterGrid";
import { useRouteView } from "@/list/useRouteView";
import { Toolbar, ToolbarAdd, ToolbarFavorites, ToolbarSearch, ToolbarSelect, ToolbarSort } from "@/ui/Toolbar";
import { useRecordLastLevel } from "@/list/useRecordLastLevel";
import type { components } from "@/api/schema";
import { MenuCheck } from "@/ui/MenuCheck";
import { LEVEL_FILTER_FIELDS } from "./filterFields";
import { CoverArt } from "./CoverArt";
import { CustomFilterMenu } from "./CustomFilterMenu";
import {
  DEFAULT_POSTER_OPTIONS, IndexPoster, IndexViewToggle, OVERVIEW_ROW_HEIGHT, OverviewList, POSTER_GAP, POSTER_PADDING,
  POSTER_WIDTHS, PosterOptionsMenu, RowActions, posterRowHeight, type IndexEntry, type IndexView, type PosterOptions,
} from "./IndexViews";
import { formatBytes } from "./Queue";
import { EmptyState } from "@/ui/EmptyState";

type LevelItem = components["schemas"]["LibraryLevelItem"];

const ROW_HEIGHT = 44;
const FILTER_KEYS: readonly string[] = ["monitored", "favorite", "where", "q"];


// The poster wall's own geometry: a tile is at least this wide, gaps and page
// padding are the grid's, and a row is one square cover plus its two lines of
// label.


/** Which levels open as a poster wall rather than a list -- the browse views
 *  a person actually looks at (Lidarr's own Artists and Albums), not Tracks,
 *  where a cover per row says nothing a tracklist does not. */
// The levels that list works (music: Albums, Videos).
const WORK_LEVELS: readonly string[] = ["albums", "videos"];
const POSTER_LEVELS = new Set(["artists", ...WORK_LEVELS]);

// What each level can be ordered by, and which way round the API wants it.
// Title is every level's default; the rest are what the works list already
// indexes (migration 0016), so no order here costs a sort (2026-09-19).
type SortKey = "title" | "artist" | "year" | "added";

interface SortEntry {
  label: string;
  dir?: "asc" | "desc";
  // levels absent means every level offers this order.
  levels?: readonly string[];
}

const SORTS: Record<SortKey, SortEntry> = {
  title: { label: t("mediaServers.name") },
  artist: { label: t("identificationCandidates.artist"), levels: WORK_LEVELS },
  year: { label: t("libraryLevelList.year"), dir: "desc", levels: WORK_LEVELS },
  added: { label: t("dashboard.recentlyAdded"), dir: "desc", levels: WORK_LEVELS },
};

/** The orders one level offers, as the toolbar's choices. */
function sortChoices(level: string | undefined): [SortKey, string][] {
  return (Object.entries(SORTS) as [SortKey, SortEntry][])
    .filter(([, entry]) => entry.levels == null || (level != null && entry.levels.includes(level)))
    .map(([key, entry]) => [key, entry.label]);
}

type ViewMode = IndexView;
const VIEW_STORAGE_KEY = "solarr.level.view";

/** The remembered poster/list choice per level, so switching to the list on
 *  Tracks does not also flatten the Artists wall. */
function useViewMode(level: string | undefined): [ViewMode, (mode: ViewMode) => void] {
  const fallback: ViewMode = level && POSTER_LEVELS.has(level) ? "poster" : "list";
  const [mode, setMode] = useState<ViewMode>(fallback);
  // Read while rendering, not in an effect: the first frame already shows the remembered view.
  useWhenChanged([level, fallback], () => {
    try {
      const raw = localStorage.getItem(`${VIEW_STORAGE_KEY}.${level ?? ""}`);
      setMode(raw === "poster" || raw === "overview" || raw === "list" ? raw : fallback);
    } catch {
      setMode(fallback);
    }
  });

  const choose = (next: ViewMode) => {
    setMode(next);
    try {
      localStorage.setItem(`${VIEW_STORAGE_KEY}.${level ?? ""}`, next);
    } catch {
      // A browser refusing storage costs the memory of the choice, nothing more.
    }
  };

  return [mode, choose];
}

/** Which /{subject}/{id}/artwork this row's own image comes from, or null
 *  for a level with no image source at all -- Artists reads the person's
 *  own id directly; Tracks reads its own album's work_id, so a song falls
 *  back to its album's cover (which itself falls back server-side to the
 *  artist's, GetWorkArtwork's own chain). */
function imageSourceFor(level: string | undefined, item: LevelItem): { subject: "works" | "people"; id: number } | null {
  if (level === "artists") return { subject: "people", id: item.id };
  if (item.work_id != null) return { subject: "works", id: item.work_id };
  return null;
}

/** Where a row navigates: Artists to the person page, Tracks to their own
 *  album (there is no track-detail page -- a track is a work_part shown
 *  inside its work, WorkDetail's own Parts section). */
/** A level row as the index views show it. */
function entryOf(level: string | undefined, item: LevelItem): IndexEntry {
  return {
    id: item.id, kind: level === "artists" ? "artists" : level != null && WORK_LEVELS.includes(level) ? "works" : "tracks",
    title: item.title, subtitle: item.subtitle, year: item.year, status: item.status,
    presentCount: item.present_count, requiredCount: item.required_count, monitored: item.monitored,
    overview: item.overview, sizeBytes: item.size_bytes, artistCover: item.artist_cover,
    image: imageSourceFor(level, item), link: linkFor(level, item),
  };
}

function linkFor(level: string | undefined, item: LevelItem): LinkProps | null {
  if (level === "artists") return { to: "/people/$id", params: { id: String(item.id) } };
  if (item.work_id != null) return { to: "/works/$id", params: { id: String(item.work_id) } };
  return null;
}

/** The browse view for any navigation level (ADR-54). Artists and Albums
 *  open as a poster wall; every level can be switched to a compact list. */
export function LibraryLevelList() {
  const { categoryId, level } = useParams({ strict: false }) as {
    categoryId?: string;
    level?: string;
  };
  useRecordLastLevel(categoryId, level ?? "");

  const [view, setView] = useViewMode(level);
  const [sort, setSort] = usePreference<SortKey>(`level.sort.${level ?? ""}`, "title");
  const [storedDir, setDir] = usePreference<"asc" | "desc" | "">(`level.dir.${level ?? ""}`, "");
  const dir = storedDir || SORTS[sort].dir || "asc";
  const [hidden, setHidden] = usePreference<string[]>(`level.hiddenColumns.${level ?? ""}`, []);
  // A header clicked again turns its order round, as in Lidarr.
  const sortBy = (key: SortKey) => {
    if (key === sort) setDir(dir === "asc" ? "desc" : "asc");
    else {
      setSort(key);
      setDir("");
    }
  };
  const [storedOptions, setOptions] = usePreference<PosterOptions>("posters.options", DEFAULT_POSTER_OPTIONS);
  const options = { ...DEFAULT_POSTER_OPTIONS, ...storedOptions };
  const frameRef = useRef<HTMLDivElement>(null);
  const densityScale = useDensityScale();
  const metrics = useGridMetrics(frameRef, POSTER_WIDTHS[options.size], POSTER_GAP, POSTER_PADDING);
  const isPoster = view === "poster";


  const list = useLibraryList<LevelItem>(
    {
      name: `library-level:${categoryId ?? ""}:${level ?? ""}:${sort}:${dir}`,
      rowHeight: isPoster ? posterRowHeight(options, metrics.cellWidth) : view === "overview" ? OVERVIEW_ROW_HEIGHT : Math.round(ROW_HEIGHT * densityScale),
      itemsPerRow: isPoster ? metrics.columns : 1,
      idOf: (item) => item.id,
      fetchPage: async ({ cursor, query, signal }) => {
        const monitored = query.filters.monitored;
        return ok(api.GET("/libraries/{id}/{level}", {
          params: {
            path: { id: Number(categoryId), level: level ?? "" },
            query: {
              cursor, limit: 100, sort, dir, monitored: monitored ? monitored === "true" : undefined,
              favorite: query.filters.favorite === "only" ? true : undefined,
              where: query.filters.where || undefined, q: query.filters.q || undefined,
            },
          },
          signal,
        }));
      },
    },
    useRouteView(FILTER_KEYS),
  );

  return (
    <div ref={frameRef} className="flex h-full flex-col">
      <Toolbar title={<span className="capitalize">{level ?? t("addDialog.library")}</span>}>
        {(level === "artists" || level === "tracks" || (level != null && WORK_LEVELS.includes(level))) && (
          <ToolbarFavorites active={list.query.filters.favorite === "only"} onChange={(active) => list.filterBy("favorite", active ? "only" : "")} />
        )}
        {level === "artists" && (
          <ToolbarSelect label={t("discover.kind")} value={list.query.filters.monitored ?? ""} onChange={(value) => list.filterBy("monitored", value)}>
            <option value="">{t("libraryLevelList.allArtists")}</option>
            <option value="true">{t("franchise.monitored")}</option>
            <option value="false">{t("workIndex.status.unmonitored")}</option>
          </ToolbarSelect>
        )}
        {level === "tracks" && (
          <ToolbarSearch
            value={list.query.filters.q ?? ""}
            onChange={(value) => list.filterBy("q", value)}
            placeholder={t("libraryLevelList.trackAlbumOrArtist")}
            label={t("libraryLevelList.searchTracks")}
          />
        )}
        {level && LEVEL_FILTER_FIELDS[level] && (
          <CustomFilterMenu
            fields={LEVEL_FILTER_FIELDS[level]}
            storageKey={`${categoryId ?? ""}.${level}`}
            where={list.query.filters.where ?? ""}
            onChange={(where) => list.filterBy("where", where)}
          />
        )}
        <ToolbarSort
          sort={sort}
          descending={dir === "desc"}
          choices={sortChoices(level)}
          onSort={(next) => sortBy(next as SortKey)}
          onTurn={() => sortBy(sort)}
        />
        {view === "list" && <ColumnChooser level={level} hidden={hidden} onChange={setHidden} />}
        {isPoster && <PosterOptionsMenu options={options} onChange={setOptions} />}
        <IndexViewToggle view={view} onChange={setView} />
        {categoryId && <ToolbarAdd categoryId={categoryId} />}
      </Toolbar>

      {list.isLoading && <Message>{t("mediaServers.loading")}</Message>}
      {list.error !== null && (
        <Message>{(list.error as { detail?: string }).detail ?? t("libraryLevelList.thisViewCouldNotBe")}</Message>
      )}
      {!list.isLoading && list.error === null && list.items.length === 0 && <EmptyState icon={<Inbox aria-hidden className="size-6" />} title={t("levelList.empty")} />}

      {list.items.length > 0 && (
        <div className="min-h-0 flex-1">
          {isPoster ? (
            <PosterGrid
              list={list}
              idOf={(item) => item.id}
              renderPoster={(item) => <IndexPoster entry={entryOf(level, item)} options={options} />}
            />
          ) : view === "overview" ? (
            <OverviewList list={list} entryOf={(item) => entryOf(level, item)} />
          ) : (
            <LevelTable list={list} level={level} sort={sort} dir={dir} onSort={sortBy} hidden={hidden} />
          )}
        </div>
      )}
    </div>
  );
}

type OptionalColumn = "subtitle" | "year" | "progress" | "status" | "size" | "monitored" | "favorite" | "actions";

interface LevelColumns {
  title: { header: string; sort?: SortKey };
  optional: readonly { key: OptionalColumn; header: string; sort?: SortKey; width: string }[];
}

// What each level's table shows, and which headers sort (the orders the API has for that level).
const LEVEL_COLUMNS: Record<string, LevelColumns> = {
  artists: {
    title: { header: t("identificationCandidates.artist"), sort: "title" },
    optional: [
      { key: "progress", header: t("releaseTypes.Album"), width: "7rem" },
      { key: "status", header: t("libraryLevelList.status"), width: "6rem" },
      { key: "favorite", header: t("libraryLevelList.favorite"), width: "5rem" },
      { key: "actions", header: t("palette.actions"), width: "5rem" },
    ],
  },
  albums: {
    title: { header: t("identificationCandidates.album"), sort: "title" },
    optional: [
      { key: "subtitle", header: t("identificationCandidates.artist"), sort: "artist", width: "1fr" },
      { key: "year", header: t("external.fact.released"), sort: "year", width: "6rem" },
      { key: "progress", header: t("libraryLevelList.tracks"), width: "6rem" },
      { key: "status", header: t("libraryLevelList.status"), width: "6rem" },
      { key: "size", header: t("transcode.files.size"), width: "6rem" },
      { key: "monitored", header: t("franchise.monitored"), width: "6rem" },
      { key: "favorite", header: t("libraryLevelList.favorite"), width: "5rem" },
      { key: "actions", header: t("palette.actions"), width: "5rem" },
    ],
  },
  tracks: {
    title: { header: t("libraryLevelList.track") },
    optional: [
      { key: "subtitle", header: t("libraryLevelList.artistAlbum"), sort: "artist", width: "1.5fr" },
      { key: "year", header: t("external.fact.released"), width: "6rem" },
      { key: "favorite", header: t("libraryLevelList.favorite"), width: "5rem" },
    ],
  },
};

const FALLBACK_COLUMNS: LevelColumns = {
  title: { header: t("watched.columnTitle"), sort: "title" },
  optional: [
    { key: "subtitle", header: "", width: "1fr" },
    { key: "year", header: t("libraryLevelList.year"), width: "6rem" },
  ],
};

function columnsFor(level: string | undefined): LevelColumns {
  return (level && LEVEL_COLUMNS[level]) || FALLBACK_COLUMNS;
}

/** The small config button beside a table: which of its columns to show. */
function ColumnChooser({
  level,
  hidden,
  onChange,
}: {
  level: string | undefined;
  hidden: readonly string[];
  onChange: (hidden: string[]) => void;
}) {
  const { optional } = columnsFor(level);
  return (
    <DropdownMenu.Root>
      <DropdownMenu.Trigger
        aria-label={t("levelList.chooseColumns")}
        title={t("levelList.chooseColumns")}
        className="rounded-md border border-border-subtle p-1.5 text-ink-muted hover:text-ink"
      >
        <Columns3 aria-hidden className="size-4" />
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content
          align="end"
          sideOffset={4}
          className="z-50 min-w-40 rounded-md border border-border-subtle bg-surface p-1 text-sm shadow-lg"
        >
          {optional.map((column) => (
            <DropdownMenu.CheckboxItem
              key={column.key}
              checked={!hidden.includes(column.key)}
              onSelect={(event) => event.preventDefault()}
              onCheckedChange={(shown) =>
                onChange(shown ? hidden.filter((key) => key !== column.key) : [...hidden, column.key])
              }
              className="flex cursor-default items-center gap-2 rounded px-2 py-1 outline-none data-[highlighted]:bg-canvas"
            >
              <MenuCheck />
              {column.header || t("transcode.filter.details")}
            </DropdownMenu.CheckboxItem>
          ))}
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
}

function LevelTable({
  list,
  level,
  sort,
  dir,
  onSort,
  hidden,
}: {
  list: ReturnType<typeof useLibraryList<LevelItem>>;
  level: string | undefined;
  sort: SortKey;
  dir: "asc" | "desc";
  onSort: (key: SortKey) => void;
  hidden: readonly string[];
}) {
  const { title, optional } = columnsFor(level);
  const shown = optional.filter((column) => !hidden.includes(column.key));
  const template = ["2rem", "1.5fr", ...shown.map((column) => column.width)].join(" ");
  const header = (label: string, key: SortKey | undefined) =>
    key ? (
      <button type="button" onClick={() => onSort(key)} className="flex items-center gap-1 text-left hover:text-ink">
        {label}
        {sort === key && (dir === "asc" ? <ArrowUp aria-hidden className="size-3" /> : <ArrowDown aria-hidden className="size-3" />)}
      </button>
    ) : (
      <span>{label}</span>
    );

  // Taken off the list first: the compiler reads `ref={list.scrollRef}` as reading a ref during render.
  const { scrollRef } = list;
  return (
    <div className="flex h-full flex-col">
      <div
        role="row"
        className="grid shrink-0 items-center gap-3 border-b border-border-subtle bg-surface px-4 py-2 text-xs font-medium text-ink-muted"
        style={{ gridTemplateColumns: template }}
      >
        <span />
        {header(title.header, title.sort)}
        {shown.map((column) => (
          <span key={column.key}>{header(column.header, column.sort)}</span>
        ))}
      </div>
      <div ref={scrollRef} className="min-h-0 flex-1 overflow-auto">
        <div style={{ height: list.totalSize, position: "relative" }}>
          {list.virtualItems.map((virtual) => {
            const item = list.items[virtual.index];
            if (!item) return null;
            const image = imageSourceFor(level, item);
            const link = linkFor(level, item);
            const rowClass = "absolute inset-x-0 grid items-center gap-3 border-b border-border-subtle px-4 text-sm";
            const style = {
              height: virtual.size,
              transform: `translateY(${virtual.start}px)`,
              gridTemplateColumns: template,
            };
            const cells = (
              <>
                {image ? (
                  <CoverArt
                    subject={image.subject}
                    workId={image.id}
                    title={item.title}
                    size="thumb"
                    className={`h-8 w-8 object-cover ${image.subject === "people" ? "rounded-full" : "rounded"}`}
                  />
                ) : (
                  <span />
                )}
                <span className="truncate font-medium">{item.title}</span>
                {shown.map((column) => (
                  <span key={column.key} className="truncate text-ink-muted">
                    {cellFor(column.key, item, level)}
                  </span>
                ))}
              </>
            );
            return link ? (
              <Link key={item.id} {...link} className={`${rowClass} hover:bg-surface`} style={style}>
                {cells}
              </Link>
            ) : (
              <div key={item.id} className={rowClass} style={style}>
                {cells}
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}

function cellFor(column: OptionalColumn, item: LevelItem, level?: string): React.ReactNode {
  switch (column) {
    case "size":
      return item.size_bytes ? formatBytes(item.size_bytes) : "";
    case "monitored":
    case "favorite":
    case "actions":
      return <RowActions column={column} entry={entryOf(level, item)} />;
    case "subtitle":
      return item.subtitle ?? "";
    case "year":
      return item.year ?? "";
    case "progress":
      return item.required_count != null ? `${item.present_count ?? 0} / ${item.required_count}` : "";
    case "status":
      return item.status ? (
        <span className="flex items-center gap-1.5">
          <span className={`size-2 shrink-0 rounded-full ${albumStatusFill(item.status)}`} />
          {albumStatusLabel(item.status)}
        </span>
      ) : (
        ""
      );
  }
}

function Message({ children }: { children: React.ReactNode }) {
  return <p className="p-6 text-sm text-ink-muted">{children}</p>;
}
