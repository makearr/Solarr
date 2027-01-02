import { SearchBox } from "./SearchBox";
import { useInfiniteQuery, useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { ExternalTitle } from "./ExternalItem";
import { CopyPlus, EyeOff, Pencil, Plus, Trash2, Undo2 } from "lucide-react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { useEffect, useState } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, tOr, type MessageKey } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { Chip } from "@/ui/Chip";
import { EmptyState } from "@/ui/EmptyState";
import { useDiscoverLibraries } from "@/lib/resources";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { usePreference } from "@/lib/usePreference";
import { AddSelect, movedOnto, type ArrangeStep } from "@/ui/Arrange";
import { CustomizeControls, useCustomize, type Customizing } from "@/ui/Customize";
import { Toolbar, ToolbarSearch, ToolbarSelect } from "@/ui/Toolbar";

import { ArrangedRow } from "./discover/ArrangedRow";
import { AutoRowDialog, useAutoRows, useStopAutoRow } from "./discover/AutoRowDialog";
import { AutoRowsDialog } from "./discover/AutoRowsDialog";
import { LibraryWeights } from "./discover/LibraryWeights";
import { OwnRowDialog } from "./discover/OwnRowDialog";
import { arrangedRows, DEFAULT_ARRANGEMENT, normaliseArrangement, reordered, weightParams, withoutOwnRow, withoutRow, withOwnRow, withRow, type OwnRow, type PageArrangement } from "./discover/pageRows";
import { useRecommendationDismissal } from "./recommendationActions";

import { AddToLibrary } from "./work/AddToSolarr";
import { Failed, ReadFailed } from "@/ui/Failed";
import { RemoteImg } from "@/ui/RemoteImg";

type Recommendation = components["schemas"]["Recommendation"];
type DiscoverLibrary = components["schemas"]["DiscoverLibrary"];

const LISTS: Record<string, MessageKey> = {
  highest_rated: "discover.list.highest_rated",
  trending: "discover.list.trending",
  upcoming: "discover.list.upcoming",
  classics: "discover.list.classics",
  collections: "discover.list.collections",
};

const rowName = (row: string, own: readonly OwnRow[]) => own.find((one) => one.id === row)?.name ?? t(LISTS[row] ?? "discover.list.trending");

/** The rows a page can have: one per list any of its libraries reads, and the person's own over a library still there. */
const rowIds = (libraries: DiscoverLibrary[], library: DiscoverLibrary | undefined, own: readonly OwnRow[]) => [
  ...new Set((library ? [library] : libraries).flatMap((entry) => entry.types)),
  ...own.filter((row) => (library ? [library] : libraries).some((entry) => entry.category_id === row.category_id)).map((row) => row.id),
];

const readRow = (row: OwnRow, limit: number, cursor?: string) =>
  ok(api.POST("/discover/rows", { body: { category_id: row.category_id, filter: row.filter, limit, cursor } }));

/** The router parses a search value as JSON, so `?library=2` arrives as a number and `?library=%222%22` as text; both mean the same. */
export type DiscoverSearch = { library?: string | number; list?: string; kind?: string; genre?: string; q?: string; hidden?: string | number | boolean };

/** The library a link names, as text, or undefined. */
export function searchLibrary(search: DiscoverSearch): string | undefined {
  return search.library === undefined ? undefined : String(search.library);
}

/** Whether a link asks for the Hidden view, whether it wrote hidden=1, hidden="1" or hidden=true. */
export function searchHidden(search: DiscoverSearch): boolean {
  return search.hidden === true || String(search.hidden) === "1";
}

/** A card is 10rem wide at least; the grid gap is 1rem. */
const CARD_MIN = 160;
const GAP = 16;
/** How many cards a list's row holds before "See all". */
const ROW_CARDS = 20;
/** Title, one line of facts and the list chips under a 2:3 poster. */
const CARD_TEXT = 150;
/** The next page is asked for when the last row on screen is this close to the end. */
const PREFETCH_ROWS = 3;

/** What the libraries do not hold yet, from their sources' charts, one library at a time. */
export function Discover() {
  const search = useSearch({ strict: false }) as DiscoverSearch;
  const navigate = useNavigate();
  const libraries = useDiscoverLibraries();
  const all = libraries.data ?? [];
  // No library in the address is the one feed of all of them.
  const current = all.find((library) => String(library.category_id) === searchLibrary(search));
  const hidden = searchHidden(search);
  // Each page is arranged by itself.
  const [stored, save, loaded] = usePreference<unknown>(`discover.page.${current?.category_id ?? "all"}`, null);
  const customize = useCustomize<PageArrangement>(normaliseArrangement(stored), save);
  const change = (patch: DiscoverSearch) => {
    customize.cancel();
    void navigate({ to: "/discover", search: ((previous: DiscoverSearch) => ({ ...previous, ...patch })) as never });
  };
  // Unfiltered, each list is its own row; a filter turns the page into one wall.
  const inRows = !hidden && !search.list && !search.q && !search.genre && !search.kind;
  const { own } = customize.value;
  const available = rowIds(all, current, own);
  const gallery = arrangedRows(available, customize.value).hidden;
  // The own row being built or changed: null for a new one.
  const [building, setBuilding] = useState<OwnRow | null>();
  const administrator = useIsAdministrator();
  const autoRows = useAutoRows(administrator && customize.editing);
  const stopAuto = useStopAutoRow();
  const autoOf = (row: OwnRow) => autoRows.data?.rows.find((one) => one.row_key === row.id && one.category_id === row.category_id);
  // The own row being set to add by itself, and the record of what rows added.
  const [automating, setAutomating] = useState<OwnRow>();
  const [record, setRecord] = useState(false);
  if (libraries.isLoading) return <p className="p-6 text-sm text-ink-muted">{t("discover.loading")}</p>;
  if (all.length === 0) {
    return (
      <div className="flex h-full flex-col">
        <h1 className="sr-only">{t("discover.page")}</h1>
        <div className="flex shrink-0 justify-center px-6 pt-5"><SearchBox variant="large" /></div>
        <EmptyState title={t("discover.nothing")} hint={t("discover.nothingHint")} />
      </div>
    );
  }
  const chip = (selected: boolean) => `rounded-md px-2 py-1 ${selected ? "bg-active text-active-ink" : "text-ink-muted hover:text-ink"}`;
  return (
    <div className="flex h-full flex-col">
      <h1 className="sr-only">{t("discover.page")}</h1>
      <div className="flex shrink-0 justify-center px-6 pt-5">
        <SearchBox variant="large" />
      </div>
      <Toolbar
        title={t("discover.page")}
        chips={(
          <div role="tablist" className="flex flex-wrap gap-1">
            <button role="tab" aria-selected={!current && !hidden} onClick={() => change({ library: undefined, hidden: undefined, genre: undefined, kind: undefined })} className={chip(!current && !hidden)}>
              {t("discover.allLists")}
            </button>
            {all.map((library) => (
              <button
                key={library.category_id}
                role="tab"
                aria-selected={library.category_id === current?.category_id && !hidden}
                onClick={() => change({ library: library.category_id, hidden: undefined, genre: undefined, kind: undefined })}
                className={chip(library.category_id === current?.category_id && !hidden)}
              >
                {tabName(library, all)}
              </button>
            ))}
          </div>
        )}
      >
        {!hidden && <Filters libraries={all} library={current} search={search} change={change} row={own.find((one) => one.id === search.list)} />}
        {inRows && (
          <CustomizeControls customize={customize} disabled={!loaded} onReset={() => customize.change(DEFAULT_ARRANGEMENT)}>
            <AddSelect
              label={t("discover.addRow", { count: gallery.length })}
              options={gallery.map((row) => ({ id: row, name: rowName(row, own) }))}
              onAdd={(row) => customize.change(withRow(customize.value, row, arrangedRows(available, customize.value).shown))}
            />
            <Button icon={<Plus aria-hidden className="size-3.5" />} onClick={() => setBuilding(null)}>{t("discover.newRow")}</Button>
            {administrator && <Button onClick={() => setRecord(true)}>{t("discover.auto.record")}</Button>}
          </CustomizeControls>
        )}
      </Toolbar>
      {hidden ? <HiddenList />
        : inRows ? <Rows libraries={all} library={current} customize={customize} onAll={(list) => change({ list })} onEdit={setBuilding}
          steps={administrator ? {
            // What is held already is not added again.
            own: (row) => (row.filter.new_season ? [] : [{ label: t("discover.auto.step"), Icon: CopyPlus, run: () => setAutomating(row), closes: true }]),
            list: [{ label: t("discover.auto.librarySettings"), Icon: CopyPlus, run: () => void navigate({ to: "/settings/discover" }), closes: true }],
          } : undefined}
          onDelete={(row) => {
            // A deleted row must not go on adding unseen.
            const auto = autoOf(row);
            if (auto?.id !== undefined) stopAuto.mutate(auto.id);
          }} />
        : <Wall key={`${current?.category_id}:${search.list}`} libraries={all} library={current} search={search} weight={current ? undefined : weightParams(customize.value.weights)} row={own.find((one) => one.id === search.list)} />}
      {automating && (
        <AutoRowDialog row={automating} library={all.find((one) => one.category_id === automating.category_id)?.name ?? ""} stored={autoOf(automating)} onClose={() => setAutomating(undefined)} />
      )}
      {record && <AutoRowsDialog libraries={all} onClose={() => setRecord(false)} />}
      {customize.editing && building !== undefined && (
        <OwnRowDialog
          libraries={current ? [current] : all}
          row={building ?? undefined}
          onClose={() => setBuilding(undefined)}
          onSave={(row) => {
            customize.change(withOwnRow(customize.value, row, arrangedRows(rowIds(all, current, [...own, row]), customize.value).shown.filter((id) => id !== row.id || own.some((one) => one.id === id))));
            setBuilding(undefined);
            if (autoOf(row)) setAutomating(row);
          }}
        />
      )}
    </div>
  );
}

/** Two libraries of different types may share a name; the type tells them apart. */
function tabName(library: DiscoverLibrary, all: DiscoverLibrary[]) {
  const same = all.filter((other) => other.name === library.name).length > 1;
  return same ? `${library.name} (${library.media_type})` : library.name;
}

/** What this person said they are not interested in, each with a way back. */
/** What was marked "not interested", its own tab of Discover. */
export function DiscoverHidden() {
  return (
    <div className="flex h-full flex-col">
      <h1 className="sr-only">{t("discover.hiddenView")}</h1>
      <HiddenList />
    </div>
  );
}

function HiddenList() {
  const hidden = useQuery({ queryKey: ["discover-dismissals"], queryFn: () => ok(api.GET("/discover/dismissals")) });
  const { restore, restoring, restoringItem } = useRecommendationDismissal();
  // With recommendations switched off the server answers 404: nothing is hidden then.
  const off = (hidden.error as { status?: number } | null)?.status === 404;
  if (hidden.isError && !off) return <ReadFailed error={hidden.error} />;
  if (off || hidden.data?.length === 0) return <EmptyState title={t("discover.noHidden")} hint={t("discover.noHiddenHint")} />;
  return (
    <ul className="flex-1 overflow-y-auto p-4 text-sm">
      {(hidden.data ?? []).map((item) => (
        <li key={`${item.kind}:${item.provider}:${item.external_id}`} className="flex items-center gap-3 border-b border-border-subtle py-2">
          <span className="min-w-0 flex-1 truncate">{item.title}</span>
          <span className="text-xs text-ink-muted">{item.media_type}</span>
          <Button variant="ghost" icon={<Undo2 aria-hidden className="size-3.5" />} busy={restoring && restoringItem === item} onClick={() => restore(item)}>
            {t("discover.restore")}
          </Button>
        </li>
      ))}
    </ul>
  );
}

function Filters({ libraries, library, search, change, row }: { libraries: DiscoverLibrary[]; library: DiscoverLibrary | undefined; search: DiscoverSearch; change: (patch: DiscoverSearch) => void; row: OwnRow | undefined }) {
  const genres = useQuery({
    queryKey: ["discover-genres", library?.category_id, search.kind],
    queryFn: () => ok(api.GET("/discover/genres", { params: { query: { category_id: library!.category_id, kind: search.kind } } })),
    enabled: library !== undefined,
  });
  const kinds = [...new Set((library?.feeds ?? []).map((feed) => feed.kind).filter((kind) => kind !== ""))];
  const types = [...new Set((library ? [library] : libraries).flatMap((entry) => entry.types))];
  return (
    <>
      <ToolbarSelect label={t("discover.list")} value={search.list ?? ""} onChange={(value) => change({ list: value || undefined })}>
        <option value="">{t("discover.allLists")}</option>
        {types.map((type) => <option key={type} value={type}>{t(LISTS[type] ?? "discover.list.trending")}</option>)}
        {row && <option value={row.id}>{row.name}</option>}
      </ToolbarSelect>
      {!row && kinds.length > 1 && (
        <ToolbarSelect label={t("discover.kind")} value={search.kind ?? ""} onChange={(value) => change({ kind: value || undefined })}>
          <option value="">{t("discover.allKinds")}</option>
          {kinds.map((kind) => <option key={kind} value={kind}>{tOr(`discover.kind.${kind}`, kind)}</option>)}
        </ToolbarSelect>
      )}
      {!row && library && (
        <ToolbarSelect label={t("discover.genre")} value={search.genre ?? ""} onChange={(value) => change({ genre: value || undefined })}>
          <option value="">{t("discover.allGenres")}</option>
          {(genres.data ?? []).map((genre) => <option key={genre.genre} value={genre.genre}>{genre.genre} ({genre.items})</option>)}
        </ToolbarSelect>
      )}
      {!row && <ToolbarSearch value={search.q ?? ""} onChange={(value) => change({ q: value || undefined })} placeholder={t("discover.search")} label={t("discover.search")} />}
    </>
  );
}

/** What a card does, shared by the rows and the wall: add, monitor, dismiss. */
function useCardActions(libraries: DiscoverLibrary[]) {
  const queryClient = useQueryClient();
  const [adding, setAdding] = useState<Recommendation>();
  const { dismiss } = useRecommendationDismissal();
  const refresh = () => void queryClient.invalidateQueries({ queryKey: ["discover-recommendations"] });
  const monitor = useMutation({
    mutationFn: (workId: number) => ok(api.POST("/works/{id}/monitor", { params: { path: { id: workId } }, body: { monitored: true } })),
    onSuccess: () => {
      refresh();
      void queryClient.invalidateQueries({ queryKey: ["discover-dashboard"] });
    },
  });
  const card = (item: Recommendation) => {
    const own = libraries.find((entry) => entry.category_id === item.category_id);
    return (
      <RecommendationCard
        key={item.id}
        item={item}
        libraryName={own?.name ?? ""}
        canAdd={own?.can_add ?? false}
        requestOnly={own?.request_only}
        onAdd={() => setAdding(item)}
        onMonitor={() => item.library_id && monitor.mutate(item.library_id)}
        onDismiss={() => dismiss(item)}
      />
    );
  };
  const dialog = adding && (
    <AddToLibrary
      candidate={{ provider: adding.provider, external_id: adding.external_id, title: adding.title, poster_url: adding.poster_url, year: adding.year, kind: adding.kind }}
      categoryId={String(adding.category_id)}
      onDone={() => {
        setAdding(undefined);
        refresh();
      }}
    />
  );
  return { card, dialog };
}

function Rows({ libraries, library, customize, onAll, onEdit, steps, onDelete }: {
  libraries: DiscoverLibrary[];
  library: DiscoverLibrary | undefined;
  customize: Customizing<PageArrangement>;
  onAll: (list: string) => void;
  onEdit: (row: OwnRow) => void;
  /** Further steps of a row's menu for who may let rows add by themselves. */
  steps: { own: (row: OwnRow) => ArrangeStep[]; list: ArrangeStep[] } | undefined;
  onDelete: (row: OwnRow) => void;
}) {
  const actions = useCardActions(libraries);
  const { value: arrangement, editing } = customize;
  const { shown } = arrangedRows(rowIds(libraries, library, arrangement.own), arrangement);
  const weight = library ? undefined : weightParams(arrangement.weights);
  const rows = useQueries({
    queries: shown.map((type) => {
      const own = arrangement.own.find((row) => row.id === type);
      if (own) return { queryKey: ["discover-recommendations", "own", own.category_id, own.filter], queryFn: () => readRow(own, ROW_CARDS), meta: { handlesErrors: true } };
      return {
        queryKey: ["discover-recommendations", "row", library?.category_id, type, weight],
        queryFn: () => ok(api.GET("/discover/recommendations", { params: { query: { category_id: library?.category_id, type: type as never, limit: ROW_CARDS, weight } } })),
      };
    }),
  });
  if (!editing && rows.every((row) => !row.isPending && !row.data?.items.length)) {
    return <EmptyState title={t("discover.empty")} hint={t(shown.length === 0 ? "discover.allHidden" : "discover.emptyHint")} />;
  }
  return (
    <div className="page-body flex flex-1 flex-col gap-5 overflow-y-auto">
      {editing && <p className="text-xs text-ink-muted">{t("discover.editHint")}</p>}
      {editing && !library && libraries.length > 1 && (
        <LibraryWeights libraries={libraries} weights={arrangement.weights} onChange={(weights) => customize.change({ ...arrangement, weights })} />
      )}
      {shown.map((type, index) => {
        const items = rows[index]?.data?.items ?? [];
        const own = arrangement.own.find((row) => row.id === type);
        const failed = rows[index]?.isError;
        if (items.length === 0 && !editing && !(own && failed)) return null;
        const name = rowName(type, arrangement.own);
        const section = (
          <section key={type} aria-label={name} className="flex min-w-0 flex-col gap-2">
            <div className="flex items-baseline justify-between gap-3">
              <h2 className="text-sm font-semibold">{name}</h2>
              {!editing && <button type="button" onClick={() => onAll(type)} className="text-xs text-accent hover:underline">{t("discover.seeAll")}</button>}
            </div>
            {failed ? <Failed error={rows[index]?.error}>{t("discover.rowFailed")}</Failed> : items.length === 0 ? <p className="text-xs text-ink-muted">{t(rows[index]?.isPending ? "discover.loading" : "discover.rowEmpty")}</p> : (
              <ul className="flex gap-4 overflow-x-auto pb-2">
                {items.map((item) => <li key={item.id} className="flex w-40 shrink-0 flex-col">{actions.card(item)}</li>)}
              </ul>
            )}
          </section>
        );
        if (!editing) return section;
        return (
          <ArrangedRow
            key={type}
            id={type}
            name={name}
            onOnto={(target) => customize.change(reordered(arrangement, movedOnto(shown, index, shown.indexOf(target))))}
            onStep={(by) => customize.change(reordered(arrangement, movedOnto(shown, index, index + by >= shown.length ? -1 : index + by)))}
            onHide={() => customize.change(withoutRow(arrangement, type))}
            more={own ? [
              { label: t("discover.editRow"), Icon: Pencil, run: () => onEdit(own), closes: true },
              ...(steps?.own(own) ?? []),
              { label: t("discover.deleteRow"), Icon: Trash2, run: () => { onDelete(own); customize.change(withoutOwnRow(arrangement, type)); }, closes: true },
            ] : steps?.list ?? []}
          >
            {section}
          </ArrangedRow>
        );
      })}
      {actions.dialog}
    </div>
  );
}

function Wall({ libraries, library, search, weight, row }: { libraries: DiscoverLibrary[]; library: DiscoverLibrary | undefined; search: DiscoverSearch; weight: string[] | undefined; row: OwnRow | undefined }) {
  const queryClient = useQueryClient();
  const actions = useCardActions(libraries);
  const [scroller, setScroller] = useState<HTMLDivElement | null>(null);
  const [width, setWidth] = useState(0);
  const pages = useInfiniteQuery({
    queryKey: ["discover-recommendations", library?.category_id, search.list, search.kind, search.genre, search.q, weight, row],
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam }) =>
      row ? readRow(row, 40, pageParam) : ok(api.GET("/discover/recommendations", {
        params: { query: { category_id: library?.category_id, type: search.list as never, kind: search.kind, genre: search.genre, q: search.q, cursor: pageParam, limit: 40, weight } },
      })),
    getNextPageParam: (last) => last.next_cursor,
  });
  const refresh = () => void queryClient.invalidateQueries({ queryKey: ["discover-recommendations"] });
  // The next page past what a refresh kept comes from the provider; only one library's feeds can be read further.
  const more = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/discover/more", { body: { category_id: library!.category_id, type: search.list as never } })),
    onSuccess: () => {
      refresh();
      void queryClient.invalidateQueries({ queryKey: ["discover-libraries"] });
    },
  });
  useEffect(() => {
    if (!scroller) return;
    const observer = new ResizeObserver(([entry]) => setWidth(entry?.contentRect.width ?? 0));
    observer.observe(scroller);
    return () => observer.disconnect();
  }, [scroller]);
  const items = (pages.data?.pages ?? []).flatMap((page) => page.items);
  const columns = Math.max(1, Math.floor((width + GAP) / (CARD_MIN + GAP)));
  const cardWidth = width > 0 ? (width - GAP * (columns - 1)) / columns : CARD_MIN;
  const rowCount = Math.ceil(items.length / columns);
  const virtualizer = useVirtualizer({
    count: rowCount,
    getScrollElement: () => scroller,
    estimateSize: () => cardWidth * 1.5 + CARD_TEXT + GAP,
    overscan: 3,
  });
  const listed = (library?.types ?? []).filter((type) => !search.list || type === search.list);
  const canReadFurther = !row && (library?.feeds ?? []).some((feed) => listed.includes(feed.type) && !feed.exhausted && feed.last_error === "");
  // Reading further is automatic: one page ahead of the last row on screen, from the pool first, then from the provider.
  const lastVisible = virtualizer.getVirtualItems().at(-1)?.index ?? -1;
  const nearEnd = rowCount > 0 && lastVisible >= rowCount - PREFETCH_ROWS;
  const providerDry = more.isSuccess && more.data.added === 0;
  useEffect(() => {
    if (!nearEnd) return;
    if (pages.isFetchNextPageError) return;
    if (pages.hasNextPage && !pages.isFetchingNextPage) void pages.fetchNextPage();
    else if (!pages.hasNextPage && canReadFurther && !more.isPending && !more.isError && !providerDry) more.mutate();
  }, [nearEnd, pages, canReadFurther, more, providerDry, items.length]);
  if (!pages.isLoading && items.length === 0 && !canReadFurther) {
    return <EmptyState title={t("discover.empty")} hint={t("discover.emptyHint")} />;
  }
  return (
    <div ref={setScroller} className="relative flex-1 overflow-y-auto p-4">
      <ul className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
        {virtualizer.getVirtualItems().map((row) => (
          <li
            key={row.key}
            ref={virtualizer.measureElement}
            data-index={row.index}
            className="absolute top-0 left-0 grid w-full gap-4 pb-4"
            style={{ transform: `translateY(${row.start}px)`, gridTemplateColumns: `repeat(${columns}, minmax(0, 1fr))` }}
          >
            {items.slice(row.index * columns, (row.index + 1) * columns).map(actions.card)}
          </li>
        ))}
      </ul>
      {(pages.hasNextPage || canReadFurther) && (
        <div className="mt-2 flex flex-col items-center gap-1">
          <Button
            busy={pages.isFetchingNextPage || more.isPending}
            onClick={() => (pages.hasNextPage ? void pages.fetchNextPage() : more.mutate())}
          >
            {t("discover.more")}
          </Button>
          {more.isSuccess && more.data.added === 0 && <p className="text-xs text-ink-muted">{t("discover.nothingMore")}</p>}
          {more.isError && <Failed error={more.error}>{t("discover.moreFailed")}</Failed>}
        </div>
      )}
      {actions.dialog}
    </div>
  );
}

/** One recommendation: poster, title, what the source says of it, the library it would go to, and the two things to do
 *  with it, always in view so they work by touch as well as by mouse. */
export function RecommendationCard({
  item,
  libraryName,
  canAdd,
  requestOnly = false,
  onAdd,
  onMonitor = () => {},
  onDismiss,
}: {
  item: Recommendation;
  libraryName: string;
  canAdd: boolean;
  requestOnly?: boolean;
  onAdd: () => void;
  onMonitor?: () => void;
  onDismiss: () => void;
}) {
  // A new season of something held: nothing to add or to hide, only the way to it.
  const held = item.season !== undefined && item.library_id !== undefined;
  return (
    <article className="flex min-w-0 flex-col gap-1 text-sm">
      {item.poster_url ? (
        <RemoteImg address={item.poster_url} size="small" className="aspect-[2/3] w-full rounded-lg border border-border-subtle bg-surface object-cover" />
      ) : (
        <div aria-label={item.title} className="flex aspect-[2/3] w-full items-center justify-center rounded-lg border border-border-subtle bg-surface text-2xl text-ink-muted">
          {item.title.trim().charAt(0).toUpperCase() || "?"}
        </div>
      )}
      <h3 className="truncate font-medium" title={item.title}>
        {held ? <Link to="/works/$id" params={{ id: String(item.library_id) }}>{item.title}</Link> : item.library_id ? item.title : <ExternalTitle categoryId={item.category_id} provider={item.provider} externalId={item.external_id} title={item.title} kind={item.kind} />}
      </h3>
      <p className="truncate text-xs text-ink-muted">
        {[item.year > 0 ? item.year : "", item.rating > 0 ? `${item.rating.toFixed(1)} (${item.votes})` : "", item.subtitle].filter(Boolean).join(" · ")}
      </p>
      {held && (
        <p className="truncate text-xs text-ink-muted">
          {item.season_date ? t("discover.seasonFrom", { number: item.season!, date: new Date(`${item.season_date}T00:00:00`).toLocaleDateString() }) : t("discover.seasonAnnounced", { number: item.season! })}
        </p>
      )}
      {libraryName && !held && <p className="truncate text-xs text-ink-muted" title={libraryName}>{t("discover.addsTo", { library: libraryName })}</p>}
      {!held && <div className="flex items-center gap-1">
        {item.library_id && requestOnly && (
          <Link to="/works/$id" params={{ id: String(item.library_id) }} className="flex-1 px-1 text-xs text-accent">{t("discover.inLibrary")}</Link>
        )}
        {item.library_id && !requestOnly && (
          <Button variant="primary" className="flex-1" icon={<Plus aria-hidden className="size-3.5" />} disabled={!canAdd} onClick={onMonitor}>{t("discover.monitor")}</Button>
        )}
        {!item.library_id && (
          <Button variant="primary" className="flex-1" icon={<Plus aria-hidden className="size-3.5" />} disabled={!canAdd} onClick={onAdd}>
            {requestOnly ? t("discover.request") : t("discover.add")}
          </Button>
        )}
        <Button variant="secondary" className="px-2" aria-label={t("discover.dismiss")} title={t("discover.dismiss")} onClick={onDismiss}>
          <EyeOff aria-hidden className="size-4" />
        </Button>
      </div>}
      <div className="flex flex-wrap gap-1">
        {!held && item.types.map((type) => <Chip key={type}>{t(LISTS[type] ?? "discover.list.trending")}</Chip>)}
      </div>
    </article>
  );
}
