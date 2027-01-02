import { useDensityScale } from "@/lib/density";
import { useMemo, useRef, useState } from "react";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { Check, Ellipsis, PanelRight } from "lucide-react";
import { useMutation, useQueryClient, useInfiniteQuery } from "@tanstack/react-query";

import { showToast } from "@/lib/toast";
import { api, ok } from "@/api/client";
import { invalidateWorkLists, useQualityProfiles } from "@/lib/resources";
import type { components } from "@/api/schema";
import { StatusLabel } from "@/lib/albumStatus";
import { t, vocabularyOf } from "@/lib/i18n";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { useLibrary } from "@/lib/useLibrary";
import { useMediaTypes, type MediaTypeInfo } from "@/lib/useMediaTypes";
import { usePreference } from "@/lib/usePreference";
import { LetterRail } from "@/ui/LetterRail";
import { NarrowedViewChip } from "@/ui/NarrowedViewChip";
import type { FilterField } from "@/list/customFilter";
import { ListTable, type Column } from "@/list/ListTable";
import { PosterGrid } from "@/list/PosterGrid";
import { useGridMetrics } from "@/list/useGridMetrics";
import { useLibraryList } from "@/list/useLibraryList";
import { useNarrow } from "@/list/useNarrow";
import { useRecordLastLevel } from "@/list/useRecordLastLevel";
import { useRouteView, type ViewState } from "@/list/useRouteView";
import { Button } from "@/ui/Button";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { useConfirm } from "@/ui/useConfirm";
import { EmptyState } from "@/ui/EmptyState";
import { Image } from "@/ui/Image";
import { chipStyle } from "@/ui/ChipLinks";
import { Toolbar, ToolbarAdd, ToolbarSearch, ToolbarSort } from "@/ui/Toolbar";

import { CustomFilterMenu } from "../CustomFilterMenu";
import { CHECK_CHOICES, STATUS_CHOICES } from "../filterFields";
import {
  DEFAULT_POSTER_OPTIONS, IndexPoster, IndexViewToggle, OVERVIEW_ROW_HEIGHT, OverviewList, POSTER_GAP, POSTER_PADDING,
  POSTER_WIDTHS, PosterOptionsMenu, RowActions, posterRowHeight, workEntry, type IndexView, type PosterOptions,
} from "../IndexViews";
import { STATUS_PRESETS, type StatusPreset } from "@/lib/statusPresets";
import { TagChips } from "../TagChips";
import { WatchBadge } from "../WatchBadge";
import { currentOutline } from "./panelSelection";
import { useDetailPanel } from "@/lib/interfacePreferences";
import { usePanelSelection } from "./usePanelSelection";
import { WorkPanel } from "./WorkPanel";
import { PersonFilter } from "../PersonFilter";
import { MergeDialog, type MergeChoice } from "../MergeWorks";
import { BulkEditWork } from "./EditWork";
import { LibraryMoveDialog } from "./LibraryMoveDialog";
import { formatMinutes } from "./workFormat";
import { bulkSelection, SECTION_PREFIX, worksFilter, type BulkSelection } from "./worksFilter";
import { VirtualWall } from "../VirtualWall";
import { formatBytes } from "@/lib/format";
import { CatalogueBadge } from "./CatalogueBadge";

type Work = components["schemas"]["Work"];

// Filters that ride in the URL; the library is the route's own.
const FILTER_KEYS: readonly string[] = ["fresh", "q", "where", "from", "tags", "person", "above_rating", "own_profile", "favorite", "watched", "status", "show", "type"];
// The toolbar's chips: each a status preset or a narrowing of its own.
const STATUS_CHIPS = [
  { label: "workIndex.chip.all", status: "", show: "" },
  { label: "workIndex.chip.monitored", status: "", show: "monitored" },
  { label: "workIndex.status.missing", status: "missing", show: "" },
  { label: "workIndex.chip.upgrade", status: "", show: "upgrade" },
  { label: "workIndex.status.unmonitored", status: "unmonitored", show: "" },
] as const;

const CARD_HEIGHT = 68;
const TABLE_ROW_HEIGHT = 44;
const GROUP_HEADER_HEIGHT = 44;

// The base fields every work has; a type's facet of the same key replaces one.
const BASE_FIELDS: readonly FilterField[] = [
  { key: "title", label: t("watched.columnTitle"), kind: "text" },
  { key: "year", label: t("libraryLevelList.year"), kind: "number" },
  { key: "tag", label: t("workIndex.tag"), kind: "text" },
  { key: "status", label: t("libraryLevelList.status"), kind: "enum", choices: STATUS_CHOICES },
  { key: "monitored", label: t("franchise.monitored"), kind: "bool" },
  { key: "on_disk", label: t("workIndex.hasFiles"), kind: "bool" },
  { key: "verified", label: t("workIndex.identified"), kind: "bool" },
  { key: "size_mb", label: t("workIndex.sizeOnDiskMb"), kind: "number" },
  { key: "path", label: t("filterFields.path"), kind: "text" },
  { key: "finding", label: t("filterFields.finding"), kind: "enum", choices: CHECK_CHOICES },
];

/** What a custom filter may name for a type: the base fields, the lead where there is one, and its own facets. */
function filterFieldsOf(info: MediaTypeInfo | undefined, profiles: readonly { id: number; name: string }[] = []): FilterField[] {
  const lead = info?.roles.find((role) => role.lead);
  const profile: FilterField[] = profiles.length > 0 ? [{ key: "profile", label: t("workIndex.qualityProfile"), kind: "enum", choices: profiles.map((entry) => [String(entry.id), entry.name] as const) }] : [];
  const catalogue: FilterField[] = info?.follow_options.some((option) => option.key === "catalogue_releases")
    ? [{ key: "catalogue_only", label: t("filterFields.notInMusicbrainz"), kind: "bool" }]
    : [];
  const fields: FilterField[] = [...BASE_FIELDS, ...catalogue, ...profile, ...(lead ? [{ key: "artist", label: lead.label, kind: "text" as const }] : [])];
  for (const facet of info?.facets ?? []) {
    if (!facet.filterable || facet.entity !== "work") continue;
    const field: FilterField =
      facet.kind === "enum"
        ? { key: facet.key, label: facet.label, kind: "enum", choices: (facet.choices ?? []).map((choice) => [choice.key, choice.label] as const) }
        : { key: facet.key, label: facet.label, kind: facet.kind === "number" || facet.kind === "duration" ? "number" : facet.kind === "date" ? "date" : "text" };
    const at = fields.findIndex((existing) => existing.key === facet.key);
    if (at >= 0) fields[at] = field;
    else fields.push(field);
  }
  return fields;
}

/** What the list can be ordered by: the base orders, the lead where there is one, and the type's sortable facets. */
function sortChoicesOf(info: MediaTypeInfo | undefined): [string, string][] {
  const lead = info?.roles.find((role) => role.lead);
  const choices: [string, string][] = [
    ...(lead ? [["artist", lead.label] as [string, string]] : []),
    ["title", "Title"],
    ["year", "Year"],
    ["added", "Added"],
    ["size", t("workIndex.sizeOnDisk")],
    ["profile", t("workIndex.qualityProfile")],
    ["status", "Availability"],
    ["tag", "Tags"],
  ];
  for (const facet of info?.facets ?? []) {
    if (facet.sortable && facet.entity === "work" && facet.key !== "year") choices.push([`facet:${facet.key}`, facet.label]);
  }
  return choices;
}


/** The most changed works the server lists for an Undo (apiserver.MaxUndoIDs); above it no Undo is offered. */
const MAX_UNDO_WORKS = 5000;

/** A type chip's key and name: the type's, or the section's kind where the library holds several sections of the type. */
function typeChoice(entry: { id: number; media_type: string; kind?: string }, types: readonly { media_type: string }[], info: MediaTypeInfo | undefined): { key: string; label: string } {
  if (types.filter((other) => other.media_type === entry.media_type).length < 2) return { key: entry.media_type, label: info?.work.many ?? entry.media_type };
  const kind = info?.kinds?.find((candidate) => candidate.key === entry.kind);
  return { key: `${SECTION_PREFIX}${entry.id}`, label: kind?.label ?? info?.work.many ?? entry.media_type };
}

// One function for every render: a new one regroups the list, which measures it, which renders again.
const byArtist = (work: Work) => work.artist ?? t("workIndex.unknownArtist");

/** One library's works, as Radarr's three views: posters, overview, table (R1.6). Columns, sorts and filters come from
 *  the type's facets; an album wall is grouped by artist as Lidarr's, a poster type is tall as Sonarr's. */
export function WorkIndex({ wholeLibrary = false }: { wholeLibrary?: boolean }) {
  const { categoryId, level } = useParams({ strict: false }) as { categoryId: string; level: string };
  useRecordLastLevel(categoryId, level);
  const library = useLibrary(categoryId);
  const libraryKind = library?.kind;
  const mediaTypes = useMediaTypes();
  // A mixed library's All list (L4): every type's works, its type chip narrowing to one, each work in its own type.
  const types = useMemo(() => (wholeLibrary && library ? [library, ...(library.members ?? [])] : []), [wholeLibrary, library]);
  const baseView = useRouteView(FILTER_KEYS);
  const baseFilters = baseView.query.filters;
  const chosen = wholeLibrary ? (baseFilters.type ?? "") : "";
  // A chip is a media type, or one section when the library holds several of a type (Scenes, Movies, JAV).
  const chosenSection = chosen.startsWith(SECTION_PREFIX) ? Number(chosen.slice(SECTION_PREFIX.length)) : undefined;
  const chosenType = chosenSection === undefined ? chosen : "";
  const chosenMediaType = chosenSection === undefined ? chosenType : types.find((entry) => entry.id === chosenSection)?.media_type;
  const infoKey = wholeLibrary ? chosenMediaType : library?.media_type;
  // Memoised, as types is: the compiler takes a plain find result for something a later call may mutate, and drops the column memos.
  const qualityProfiles = useQualityProfiles();
  const info = useMemo(() => mediaTypes.find((entry) => entry.key === infoKey), [mediaTypes, infoKey]);
  const infoOf = (mediaType: string) => mediaTypes.find((entry) => entry.key === mediaType);
  const kindOfType = (mediaType: string) => (chosenSection === undefined ? types.find((entry) => entry.media_type === mediaType) : types.find((entry) => entry.id === chosenSection))?.kind;
  const memberOf = (mediaType: string) => String(types.find((entry) => entry.media_type === mediaType)?.id ?? categoryId);
  const words = vocabularyOf(info, library?.kind);
  const levelLabel = wholeLibrary ? t("providerDefs.filter.all") : (library?.levels.find((entry) => entry.key === level)?.label ?? words.Works);
  const lead = info?.roles.find((role) => role.lead);
  const portrait = info?.work_image === "poster";

  const routeView = useMemo<ViewState>(
    () => ({
      query: { ...baseView.query, filters: { ...baseView.query.filters, category_id: categoryId, ...(wholeLibrary ? { whole_library: "1" } : { level }) } },
      // The library is the route's, never a URL filter.
      setQuery: (next) => baseView.setQuery({
        ...next, filters: Object.fromEntries(Object.entries(next.filters).filter(([key]) => key !== "category_id" && key !== "whole_library" && key !== "level")),
      }),
    }),
    [baseView, categoryId, wholeLibrary, level],
  );
  const [storedView, setView] = usePreference<IndexView>(`works.view.${categoryId}`, "poster");
  const view: IndexView = storedView === "list" || storedView === "overview" ? storedView : "poster";
  const [storedOptions, setOptions] = usePreference<PosterOptions>("posters.options", DEFAULT_POSTER_OPTIONS);
  const options = { ...DEFAULT_POSTER_OPTIONS, ...storedOptions };
  const [hidden, setHidden] = usePreference<string[]>(`works.hidden-columns.${library?.media_type ?? ""}`, []);
  const frameRef = useRef<HTMLDivElement>(null);
  const narrow = useNarrow();
  const densityScale = useDensityScale();
  const metrics = useGridMetrics(frameRef, POSTER_WIDTHS[options.size], POSTER_GAP, POSTER_PADDING);
  const isPoster = view === "poster";
  const defaultSort = lead && !portrait ? "artist" : "title";
  const sort = routeView.query.sort ?? defaultSort;
  // Albums as posters are grouped by artist (2026-09-17), which needs them in artist order.
  const grouped = isPoster && lead !== undefined && !portrait && sort === "artist";
  // The default sort rides in the query, so the cache key moves when the library's details arrive and change it.
  const listView = useMemo<ViewState>(
    () => (grouped
      ? { ...routeView, query: { ...routeView.query, sort: "artist", direction: "asc" } }
      : { ...routeView, query: { ...routeView.query, sort: routeView.query.sort ?? defaultSort } }),
    [grouped, routeView, defaultSort],
  );
  const entryOf = (work: Work) => (wholeLibrary ? workEntry(work, memberOf(work.media_type), infoOf(work.media_type), kindOfType(work.media_type)) : workEntry(work, categoryId, info, library?.kind));

  const list = useLibraryList<Work>(
    {
      // The library rides in the filters, so the cache key is per library while every page invalidates "works".
      name: "works",
      groupOf: grouped ? byArtist : undefined,
      groupHeaderHeight: GROUP_HEADER_HEIGHT,
      rowHeight: isPoster
        ? posterRowHeight(options, metrics.cellWidth, portrait ? 1.5 : 1)
        : view === "overview" ? OVERVIEW_ROW_HEIGHT : narrow ? CARD_HEIGHT : Math.round(TABLE_ROW_HEIGHT * densityScale),
      itemsPerRow: isPoster ? metrics.columns : 1,
      idOf: (work) => work.id,
      fetchPage: ({ cursor, query, signal }) => ok(api.GET("/works", {
        params: {
          query: {
            cursor, limit: 100, category_id: Number(categoryId),
            sort: query.sort ?? defaultSort,
            dir: query.direction === "desc" ? "desc" : undefined,
            ...worksFilter(query.filters),
          },
        },
        signal,
      })),
    },
    listView,
  );

  const columns = useMemo(() => buildColumns(info, categoryId, new Set(hidden), libraryKind), [info, categoryId, hidden, libraryKind]);
  const choosable = useMemo(() => buildColumns(info, categoryId, new Set(), libraryKind).filter((column) => column.header !== ""), [info, categoryId, libraryKind]);
  // The A-Z jump is for the orderings by name, ascending: it starts the list at the letter.
  const filters = routeView.query.filters;
  const [panelOn, setPanelOn] = useDetailPanel();
  const { selected, select, onAreaClick } = usePanelSelection({ enabled: panelOn && !narrow, list });
  const [more, setMore] = useState(false);
  const jumpable = (sort === "title" || sort === "artist") && routeView.query.direction !== "desc";
  const setQuery = (next: Partial<ViewState["query"]>) => routeView.setQuery({ ...routeView.query, ...next });
  const setFilter = (key: string, value: string) => setQuery({ filters: { ...routeView.query.filters, [key]: value } });

  const search = (
    <>
        <ToolbarSearch value={filters.q ?? ""} onChange={(value) => setFilter("q", value)} placeholder={t("workIndex.titleContains")} label={t("workIndex.filterByTitle", { works: words.works ?? "" })} />
    </>
  );
  const chips = (
    <>
        <div role="group" aria-label={t("workIndex.statusFilter")} className="flex max-w-full gap-1.5 overflow-x-auto">
          {STATUS_CHIPS.map((chip) => {
            const active = (filters.status ?? "") === chip.status && (filters.show ?? "") === chip.show;
            return (
              <button key={chip.label} type="button" aria-pressed={active} onClick={() => setQuery({ filters: { ...filters, status: chip.status, show: chip.show } })} className={`shrink-0 ${chipStyle(active)}`}>
                {t(chip.label)}
              </button>
            );
          })}
        </div>
    </>
  );
  const typeChips = (
    <>
        {types.length > 1 && (
          <span className="flex flex-wrap items-center gap-1.5 border-l border-border-subtle pl-3" role="group" aria-label={t("importLists.form.type")}>
            {[{ key: "", label: t("workIndex.allKinds") }, ...types.map((entry) => typeChoice(entry, types, infoOf(entry.media_type)))].map((choice) => (
              <button key={choice.key || "all"} type="button" aria-pressed={chosen === choice.key} onClick={() => setFilter("type", choice.key)} className={chipStyle(chosen === choice.key)}>
                {choice.label}
              </button>
            ))}
          </span>
        )}
    </>
  );
  const tagAndPerson = (
    <>
        <TagChips categoryId={Number(categoryId)} wholeLibrary={wholeLibrary} value={filters.tags ?? ""} onChange={(tags) => setFilter("tags", tags)} />
        <PersonFilter categoryId={Number(categoryId)} value={filters.person ?? ""} onChange={(person) => setFilter("person", person)} />
    </>
  );
  const sorting = (
    <>
          <ToolbarSort
            sort={sort}
            descending={routeView.query.direction === "desc"}
            choices={sortChoicesOf(info)}
            onSort={(next) => setQuery({ sort: next })}
            onTurn={() => setQuery({ sort, direction: routeView.query.direction === "desc" ? "asc" : "desc" })}
          />
    </>
  );
  const filterMenu = (
    <>
          <CustomFilterMenu
            fields={filterFieldsOf(info, qualityProfiles.data)}
            storageKey={`${categoryId}.${level}`}
            where={filters.where ?? ""}
            watched={{ value: filters.watched ?? "", onChange: (value) => setFilter("watched", value) }}
            quick={{ q: filters.q ?? "", tags: filters.tags ?? "", person: filters.person ?? "" }}
            onChange={(where, quick) => setQuery({ filters: { ...filters, where, q: quick?.q ?? "", tags: quick?.tags ?? "", person: quick?.person ?? "" } })}
            extraActive={filters.fresh === "1" || filters.favorite === "only" || String(filters.above_rating) === "1" || String(filters.own_profile) === "1" || (filters.status ?? "") !== ""}
            extra={<ListFilterItems filters={filters} setFilter={setFilter} rated={library?.rating_limit?.max_age != null} onStatus={(status) => setQuery({ filters: { ...filters, status, show: "" } })} />}
          />
    </>
  );
  const extras = (
    <>
          <Button onClick={list.selectAllMatching}>{t("activity.selectAll")}</Button>
          {view === "list" && (
            <details className="relative">
              <summary className="cursor-pointer list-none rounded-md border border-border-subtle px-3 py-1.5 text-sm">{t("workIndex.columns")}</summary>
              <div className="absolute right-0 top-full z-10 mt-1 flex flex-col gap-1 rounded-md border border-border-subtle bg-surface p-2 shadow-lg">
                {choosable.map((column) => (
                  <label key={column.key} className="flex items-center gap-1.5 whitespace-nowrap px-1 py-0.5">
                    <input
                      type="checkbox"
                      checked={!hidden.includes(column.key)}
                      onChange={() => setHidden(hidden.includes(column.key) ? hidden.filter((key) => key !== column.key) : [...hidden, column.key])}
                    />
                    {column.header}
                  </label>
                ))}
              </div>
            </details>
          )}
          {isPoster && <PosterOptionsMenu options={options} onChange={setOptions} />}
    </>
  );
  const viewToggle = (
    <>
          <IndexViewToggle view={view} onChange={setView} />
          {!narrow && (
            <button
              type="button"
              aria-pressed={panelOn}
              aria-label={t("workPanel.toggle")}
              title={t("workPanel.toggle")}
              onClick={() => {
                setPanelOn(!panelOn);
                if (panelOn) select(undefined);
              }}
              className={`rounded-md border border-border-subtle p-1.5 ${panelOn ? "bg-active text-active-ink" : "text-ink-muted hover:text-ink"}`}
            >
              <PanelRight aria-hidden className="size-4" />
            </button>
          )}
    </>
  );
  return (
    <div className="flex h-full flex-col">
      <Toolbar title={levelLabel} actions={<ToolbarAdd categoryId={categoryId} />} />
      {narrow ? (
        <div className="flex shrink-0 flex-col gap-2 px-6 pt-3 text-xs">
          <div className="flex items-center gap-2 [&>label]:min-w-0 [&>label]:flex-1 [&_input]:w-full">
            {search}
            {filterMenu}
            {viewToggle}
            <button type="button" aria-expanded={more} aria-label={t("addAnywhere.more")} title={t("addAnywhere.more")} onClick={() => setMore(!more)} className="rounded-md border border-border-subtle p-1.5 text-ink-muted">
              <Ellipsis aria-hidden className="size-4" />
            </button>
          </div>
          {chips}
          {more && (
            <div className="flex flex-wrap items-center gap-2">
              {typeChips}
              {tagAndPerson}
              {sorting}
              {extras}
            </div>
          )}
        </div>
      ) : (
        <div className="flex shrink-0 flex-wrap items-center gap-2 px-6 pt-3 text-xs">
          {search}
          {chips}
          {typeChips}
          {tagAndPerson}
          <div className="ml-auto flex flex-wrap items-center gap-2">
            {sorting}
            {filterMenu}
            {extras}
            {viewToggle}
          </div>
        </div>
      )}
      {!list.selectionIsEmpty && list.selectionRequest && library?.permission === "manage" && (
        <BulkBar
          selection={bulkSelection(list.selectionRequest, listView.query)}
          count={list.selectionCount}
          info={info}
          libraryId={Number(categoryId)}
          explicitIds={list.items.filter((work) => list.isSelected(work.id)).map((work) => work.id)}
          chosen={list.items.filter((work) => list.isSelected(work.id)).map(({ id, title, year }) => ({ id, title, year }))}
          onDone={() => list.clearSelection()}
        />
      )}
      <Exclusions mediaType={library?.media_type} words={words} />
      <NarrowedViewChip filters={routeView.query.filters} onClear={() => routeView.setQuery({ ...routeView.query, filters: { ...routeView.query.filters, from: "", status: "" } })} />
      <div className="flex min-h-0 flex-1">
        <div ref={frameRef} className="work-area relative min-w-0 flex-1" onClickCapture={onAreaClick}>
          <div className="relative h-full pr-6">
          {jumpable && <LetterRail value={filters.from ?? ""} onChange={(letter) => setFilter("from", letter)} />}
          {list.isLoading && <p className="p-6 text-sm text-ink-muted">{t("work.loading")}</p>}
          {list.error !== null && <p className="p-6 text-sm text-danger">{t("workIndex.theLibraryCouldNot")}</p>}
          {!list.isLoading && list.error === null && list.items.length === 0 && (
            <div className="p-6">
              <EmptyState
                title={filters.where || filters.fresh || filters.q || filters.tags || filters.person || filters.above_rating || filters.own_profile || filters.favorite || filters.watched || filters.status || filters.show ? t("workIndex.noMatchTheseFilters", { works: words.works ?? "" }) : t("workIndex.noInThisLibraryYet", { works: (wholeLibrary ? words.works : levelLabel?.toLowerCase()) ?? "" })}
                hint={t("workIndex.identifiedFilesAppearHereOnceA", { works: words.works ?? "" })}
              />
            </div>
          )}
          {list.items.length > 0 &&
            (view === "list" ? (
              <ListTable list={list} columns={columns} idOf={(work) => work.id} />
            ) : view === "overview" ? (
              <OverviewList list={list} entryOf={entryOf} />
            ) : (
              <PosterGrid list={list} idOf={(work) => work.id} renderPoster={(work) => <IndexPoster entry={entryOf(work)} options={options} />} />
            ))}
          </div>
          {selected !== undefined && <style>{currentOutline(selected)}</style>}
        </div>
        {selected !== undefined && (
          <WorkPanel workId={selected} categoryId={categoryId} listed={list.items.find((work) => work.id === selected)} onClose={() => select(undefined)} />
        )}
      </div>
    </div>
  );
}

/** The quick filters and availability presets, as items of the Filter menu. */
function ListFilterItems({ filters, setFilter, rated, onStatus }: { filters: Readonly<Record<string, string>>; setFilter: (key: string, value: string) => void; rated: boolean; onStatus: (status: string) => void }) {
  const toggles = [
    { key: "favorite", on: "only", label: t("toolbar.favorites"), title: undefined },
    { key: "fresh", on: "1", label: t("workIndex.freshlyAdded"), title: t("workIndex.outWithinTheLast") },
    ...(rated ? [{ key: "above_rating", on: "1", label: t("workIndex.aboveRating"), title: t("workIndex.aboveThisLibrarySMaximum") }] : []),
    { key: "own_profile", on: "1", label: t("work.filter.ownProfile"), title: t("work.filter.ownProfile.hint") },
  ];
  const item = "flex cursor-default items-center gap-2 rounded px-2 py-1 outline-none data-[highlighted]:bg-canvas";
  return (
    <>
      <DropdownMenu.Separator className="my-1 h-px bg-border-subtle" />
      {toggles.map((toggle) => (
        <DropdownMenu.CheckboxItem key={toggle.key} checked={String(filters[toggle.key] ?? "") === toggle.on} title={toggle.title} onCheckedChange={(checked) => setFilter(toggle.key, checked ? toggle.on : "")} className={item}>
          <span className="size-3.5">
            <DropdownMenu.ItemIndicator>
              <Check aria-hidden className="size-3.5" />
            </DropdownMenu.ItemIndicator>
          </span>
          {toggle.label}
        </DropdownMenu.CheckboxItem>
      ))}
      <DropdownMenu.Separator className="my-1 h-px bg-border-subtle" />
      <DropdownMenu.Label className="px-2 py-1 text-xs text-ink-muted">{t("workIndex.availabilityFilter")}</DropdownMenu.Label>
      <DropdownMenu.RadioGroup value={filters.status ?? ""} onValueChange={onStatus}>
        {["", ...STATUS_PRESETS].map((preset) => (
          <DropdownMenu.RadioItem key={preset} value={preset} className={item}>
            <span className="size-3.5">
              <DropdownMenu.ItemIndicator>
                <Check aria-hidden className="size-3.5" />
              </DropdownMenu.ItemIndicator>
            </span>
            {t(`workIndex.status.${preset === "" ? "any" : (preset as StatusPreset)}`)}
          </DropdownMenu.RadioItem>
        ))}
      </DropdownMenu.RadioGroup>
    </>
  );
}

/** The table's columns: picture and title always, then the base fields and the type's column facets, less the hidden. */
function buildColumns(info: MediaTypeInfo | undefined, categoryId: string, hidden: ReadonlySet<string>, kind?: string): Column<Work>[] {
  const lead = info?.roles.find((role) => role.lead);
  const columns: Column<Work>[] = [
    {
      key: "cover",
      header: "",
      width: "3rem",
      // Sized to fit the 44 px row: a 2:3 poster 28 px wide, a square cover 36 px.
      render: (work) => (
        <div className={info?.work_image === "poster" ? "w-7" : "w-9"}>
          <Image
            shape={info?.work_image === "poster" ? "poster" : "cover"}
            title={work.title}
            src={workEntry(work, categoryId, info, kind).imageSrc}
            artwork={work.poster_url || work.no_artwork ? undefined : { subject: "works", id: work.id, size: "thumb" }}
          />
        </div>
      ),
    },
    {
      key: "title",
      header: t("watched.columnTitle"),
      sortable: true,
      width: "minmax(14rem,3fr)",
      render: (work) => (
        <Link to="/library/$categoryId/works/$workId" params={{ categoryId, workId: String(work.id) }} onClick={(event) => event.stopPropagation()} className="hover:underline">
          {work.title}
          {work.unverified && <span className="ml-2 text-xs text-ink-muted">{t("workIndex.unverified")}</span>}
          {work.catalogue_only && <span className="ml-2"><CatalogueBadge /></span>}
        </Link>
      ),
    },
  ];
  const optional: Column<Work>[] = [];
  if (lead) optional.push({ key: "artist", header: lead.label, sortable: true, render: (work) => work.artist ?? "" });
  optional.push({ key: "year", header: t("libraryLevelList.year"), width: "5rem", sortable: true, render: (work) => work.year ?? "" });
  for (const facet of info?.facets ?? []) {
    if (!facet.column || facet.entity !== "work" || facet.key === "year") continue;
    optional.push({
      key: facet.sortable ? `facet:${facet.key}` : facet.key,
      header: facet.label,
      sortable: facet.sortable,
      width: "minmax(6rem,1fr)",
      render: (work) =>
        (work.facets?.[facet.key] ?? [])
          .map((value) => (facet.kind === "duration" ? formatMinutes(Number(value)) : (facet.choices?.find((choice) => choice.key === value)?.label ?? value)))
          .join(", "),
    });
  }
  optional.push(
    { key: "parts", header: (info ? vocabularyOf(info, kind).Parts : undefined) ?? t("workIndex.parts"), width: "6rem", render: (work) => (work.totals ? `${work.totals.present}/${work.totals.required}` : "") },
    { key: "added", header: t("peopleIndex.added"), width: "8rem", sortable: true, render: (work) => new Date(work.added_at).toLocaleDateString() },
    { key: "size", header: t("transcode.files.size"), width: "6rem", sortable: true, render: (work) => (work.size_bytes ? formatBytes(work.size_bytes) : "") },
    { key: "status", header: t("workIndex.availability"), width: "8rem", sortable: true, render: (work) => (work.status ? <StatusLabel status={work.status} categoryId={categoryId} /> : "") },
    { key: "watch", header: t("watch.column"), width: "5rem", render: (work) => <WatchBadge watch={work.watch} /> },
    { key: "monitored", header: t("franchise.monitored"), width: "6rem", render: (work) => <RowActions column="monitored" entry={workEntry(work, categoryId, info, kind)} /> },
    { key: "favorite", header: t("libraryLevelList.favorite"), width: "5rem", render: (work) => <RowActions column="favorite" entry={workEntry(work, categoryId, info, kind)} /> },
    { key: "actions", header: t("palette.actions"), width: "7rem", render: (work) => <RowActions column="actions" entry={workEntry(work, categoryId, info, kind)} /> },
  );
  return [...columns, ...optional.filter((column) => !hidden.has(column.key))];
}

/** Sonarr's and Radarr's editor for the selection: monitor, edit, and for chosen works a monitor option or removal. */
function BulkBar({
  selection,
  count,
  info,
  libraryId,
  explicitIds,
  chosen,
  onDone,
}: {
  selection: BulkSelection;
  count: number | null;
  info: MediaTypeInfo | undefined;
  libraryId: number;
  explicitIds: number[];
  chosen: MergeChoice[];
  onDone: () => void;
}) {
  const queryClient = useQueryClient();
  const administrator = useIsAdministrator();
  const { ask, dialog: askDialog } = useConfirm();
  const [confirm, setConfirm] = useState<
    { kind: "option"; option: string; count: number } | { kind: "remove" }
  >();
  const [editing, setEditing] = useState(false);
  const [merging, setMerging] = useState(false);
  const navigate = useNavigate();
  const [movingLibrary, setMovingLibrary] = useState(false);
  const [option, setOption] = useState(info?.monitor_options[0]?.key ?? "");
  const [removal, setRemoval] = useState({ deleteFiles: false, exclude: true });
  const [progress, setProgress] = useState<string>();
  // Set by the Stop button: no further work of a removal is started.
  const stopping = useRef(false);
  const changed = () => {
    setConfirm(undefined);
    onDone();
    invalidateWorkLists(queryClient);
  };
  // Monitoring is reversible, so it applies at once and the toast offers the way back; Undo sends back only the
  // works that really changed, never the original selection. Past what the server lists the change asks first.
  const undoMonitored = useMutation({
    mutationFn: (body: { ids: number[]; monitored: boolean }) => ok(api.POST("/works/bulk/monitor", { body })),
    onSuccess: () => invalidateWorkLists(queryClient),
  });
  const applyMonitored = useMutation({
    mutationFn: async (monitored: boolean) => {
      const { data, error } = await api.POST("/works/bulk/monitor", { body: { ...selection, monitored } });
      if (error) throw error;
      return { monitored, stopped: data.stopped === true, matched: data.count, changedIds: data.changed_ids, undoable: !data.changed_ids_omitted && data.changed_ids.length > 0 };
    },
    onSuccess: ({ monitored, stopped, matched, changedIds, undoable }) => {
      showToast({
        message: stopped
          ? t("workIndex.stoppedAfter", { count: matched })
          : t(monitored ? "workIndex.monitoredCount" : "workIndex.unmonitoredCount", { count: matched }),
        action: undoable
          ? {
              label: t("toast.undo"),
              run: () =>
                undoMonitored.mutate({ ids: changedIds, monitored: !monitored }),
            }
          : undefined,
      });
      changed();
    },
  });
  const setMonitored = useMutation({
    mutationFn: async (monitored: boolean) => {
      const { data, error } = await api.POST("/works/bulk/monitor", { body: { ...selection, monitored, preview: true } });
      if (error) throw error;
      if (data.count <= MAX_UNDO_WORKS) {
        applyMonitored.mutate(monitored);
        return;
      }
      ask({
        title: t(monitored ? "action.monitor" : "action.unmonitor"),
        consequence: t("workIndex.noUndo", { count: data.count }),
        confirmLabel: t(monitored ? "action.monitor" : "action.unmonitor"),
        danger: false,
        run: () => applyMonitored.mutate(monitored),
      });
    },
  });
  // A monitor option goes through the bulk edit, so "select all matching" reaches every work, counted first.
  const optionPreview = useMutation({
    mutationFn: async () => {
      const { data, error } = await api.POST("/works/bulk/edit", { body: { ...selection, monitor_option: option, preview: true } });
      if (error) throw error;
      return data.count;
    },
    onSuccess: (matched) => setConfirm({ kind: "option", option, count: matched }),
  });
  const apply = useMutation({
    mutationFn: async () => {
      if (confirm?.kind === "option") {
        const { data, error } = await api.POST("/works/bulk/edit", { body: { ...selection, monitor_option: confirm.option } });
        if (error) throw error;
        if (data.stopped) showToast({ message: t("workIndex.stoppedAfter", { count: data.count }) });
        return;
      }
      let failed = 0;
      stopping.current = false;
      for (const [index, id] of explicitIds.entries()) {
        if (stopping.current) {
          showToast({ message: t("workIndex.stoppedAfter", { count: index - failed }) });
          break;
        }
        setProgress(`${index + 1} of ${explicitIds.length}`);
        const { error } = await api.POST("/works/{id}/remove", { params: { path: { id } }, body: { delete_files: removal.deleteFiles, exclude: removal.exclude, cancel_downloads: true } });
        if (error) failed++;
      }
      setProgress(undefined);
      // As a toast: clearing the selection takes this bar away.
      if (failed > 0) showToast({ tone: "error", message: t("workIndex.notRemoved", { count: failed }) });
    },
    onSuccess: changed,
  });
  const selected = count === null ? t("transcode.files.allMatching") : `${count} selected`;
  const optionLabel = info?.monitor_options.find((entry) => entry.key === option)?.label ?? option;
  const words = vocabularyOf(info);
  return (
    <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border-subtle bg-surface px-4 py-2 text-xs">
      <span className="font-medium">{selected}</span>
      <Button busy={setMonitored.isPending || applyMonitored.isPending} onClick={() => setMonitored.mutate(true)}>
        {t("action.monitor")}
      </Button>
      <Button busy={setMonitored.isPending || applyMonitored.isPending} onClick={() => setMonitored.mutate(false)}>
        {t("action.unmonitor")}
      </Button>
      <Button onClick={() => setEditing(true)}>{t("action.edit")}</Button>
      {(info?.monitor_options.length ?? 0) > 0 && (
        <span className="flex items-center gap-1">
          <select value={option} onChange={(event) => setOption(event.target.value)} className="rounded-md border border-border-subtle bg-canvas px-2 py-1">
            {info?.monitor_options.map((entry) => (
              <option key={entry.key} value={entry.key}>
                {entry.label}
              </option>
            ))}
          </select>
          <Button busy={optionPreview.isPending} onClick={() => optionPreview.mutate()}>
            {t("numbering.apply")}
          </Button>
        </span>
      )}
      {administrator && info && (
        <Button onClick={() => setMovingLibrary(true)}>{t("workIndex.moveToLibrary")}</Button>
      )}
      {administrator && chosen.length >= 2 && chosen.length <= 20 && count === chosen.length && (
        <Button onClick={() => setMerging(true)}>{t("work.merge.confirm")}</Button>
      )}
      {merging && (
        <MergeDialog
          works={chosen}
          words={words}
          onClose={() => setMerging(false)}
          onMerged={(keepId) => {
            onDone();
            // Where the merges are listed, each with its Undo.
            void navigate({ to: "/works/$id/$tab", params: { id: String(keepId), tab: "overview" } });
          }}
        />
      )}
      {explicitIds.length > 0 && administrator && (
        <Button variant="danger" onClick={() => setConfirm({ kind: "remove" })}>
          {t("action.remove")}
        </Button>
      )}
      <Button variant="ghost" onClick={onDone}>
        {t("transcode.files.clear")}
      </Button>
      {progress && <span className="text-ink-muted">{progress}</span>}
      {movingLibrary && info && (
        <LibraryMoveDialog
          subject={{ selection, count: count ?? explicitIds.length }}
          mediaType={info.key}
          fromLibraryId={libraryId}
          onClose={() => setMovingLibrary(false)}
          onDone={() => {
            setMovingLibrary(false);
            changed();
          }}
        />
      )}
      {editing && (
        <BulkEditWork
          selection={selection}
          info={info}
          onClose={() => setEditing(false)}
          onDone={() => {
            setEditing(false);
            changed();
            void queryClient.invalidateQueries({ queryKey: ["tags"] });
            // The tag dropdown counts a library's tags under a key of its own.
            void queryClient.invalidateQueries({ queryKey: ["library-tags"] });
          }}
        />
      )}
      {askDialog}
      {confirm && (
        <ConfirmDialog
          title={confirm.kind === "remove" ? `${t("action.remove")} ${explicitIds.length} ${words.works}` : t("workIndex.changeTheSelection")}
          consequence={
            confirm.kind === "option"
              ? t("workIndex.monitorOfAlreadyChosenByHand", { optionLabel: optionLabel.toLowerCase(), count: confirm.count, value: (confirm.count === 1 ? words.work : words.works) ?? "", Parts: words.Parts ?? "" })
              : t("work.remove.consequence", words)
          }
          confirmLabel={confirm.kind === "remove" ? t("action.remove") : t("numbering.apply")}
          danger={confirm.kind === "remove"}
          busy={apply.isPending}
          onCancel={() => setConfirm(undefined)}
          onConfirm={() => apply.mutate()}
        >
          {confirm.kind === "remove" && (
            <div className="flex flex-col gap-2 text-sm">
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={removal.deleteFiles} onChange={(event) => setRemoval({ ...removal, deleteFiles: event.target.checked })} />
                {t("work.remove.deleteFiles")}
              </label>
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={removal.exclude} onChange={(event) => setRemoval({ ...removal, exclude: event.target.checked })} />
                {t("workIndex.doNotAddThem")}
              </label>
              {apply.isPending && (
                <div className="flex items-center gap-2">
                  <span className="text-ink-muted">{progress}</span>
                  <Button onClick={() => (stopping.current = true)}>{t("statusBar.stop")}</Button>
                </div>
              )}
            </div>
          )}
        </ConfirmDialog>
      )}
    </div>
  );
}

/** The works removed with "do not add it back", and the way to allow one again. Administrators only. */
function Exclusions({ mediaType, words }: { mediaType: string | undefined; words: ReturnType<typeof vocabularyOf> }) {
  const queryClient = useQueryClient();
  const administrator = useIsAdministrator();
  const excluded = useInfiniteQuery({
    queryKey: ["work-exclusions", mediaType],
    enabled: administrator && mediaType !== undefined,
    retry: false,
    initialPageParam: "",
    queryFn: ({ pageParam }) => ok(api.GET("/works/exclusions", { params: { query: { media_type: mediaType ?? "", cursor: pageParam || undefined, limit: 100 } } })),
    getNextPageParam: (page) => page.next_cursor,
  });
  const allow = useMutation({
    mutationFn: async (entry: { provider: string; external_id: string }) => {
      await ok(api.DELETE("/works/exclusions", { params: { query: { media_type: mediaType ?? "", ...entry } } }));
    },
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["work-exclusions", mediaType] }),
  });
  const entries = excluded.data?.pages.flatMap((page) => page.items) ?? [];
  if (entries.length === 0) return null;
  return (
    <details className="border-b border-border-subtle px-4 py-1.5 text-xs text-ink-muted">
      <summary className="cursor-pointer">
        {t("workIndex.removedWorksThatAreNot", { works: words.works ?? "", data: excluded.data?.pages[0]?.total ?? entries.length })}
      </summary>
      <div className="mt-1">
        <VirtualWall
          items={entries}
          itemKey={(entry) => `${entry.provider}:${entry.external_id}`}
          estimate={26}
          gap={4}
          maxHeight="12rem"
          onNearEnd={() => {
            if (excluded.hasNextPage && !excluded.isFetchingNextPage && !excluded.isFetchNextPageError) void excluded.fetchNextPage();
          }}
          render={(entry) => (
            <div className="flex items-center gap-2">
              <span className="text-ink">{entry.title}</span>
              <Button variant="ghost" busy={allow.isPending} onClick={() => allow.mutate(entry)}>
                {t("blocklist.allowAgain")}
              </Button>
            </div>
          )}
        />
      </div>
    </details>
  );
}
