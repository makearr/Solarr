import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useInfiniteQuery, useQueryClient } from "@tanstack/react-query";
import { useVirtualizer } from "@tanstack/react-virtual";

import { subscribe, type StreamEvent } from "@/lib/eventStream";
import { throttle } from "@/lib/throttle";

import * as query from "./query";
import * as selection from "./selection";
import type { ViewState } from "./useRouteView";
import { useDensityScale } from "@/lib/density";

/** A page as every collection endpoint returns it: items plus an opaque cursor. */
export interface Page<T> {
  items: T[];
  next_cursor?: string;
}

const INVALIDATE_WINDOW_MS = 2000;

export interface ListSource<T> {
  /** Distinguishes one list's cache from another's. */
  readonly name: string;
  readonly idOf: (item: T) => selection.Id;
  readonly fetchPage: (request: {
    cursor?: string;
    query: query.ListQuery;
    signal: AbortSignal;
  }) => Promise<Page<T>>;
  /** Event topics whose arrival should invalidate this list (ADR-9). */
  readonly topics?: readonly string[];
  /** Which events of those topics change this list; progress frames for a list without a progress column should say no. */
  readonly accepts?: (event: StreamEvent) => boolean;
  readonly rowHeight?: number;
  /** How many items share one virtualised row -- 1 for a table, the measured
   *  column count for the poster grid, so both views keep one core (section 21.2). */
  readonly itemsPerRow?: number;
  /** Groups consecutive items under a header row, by this label. The items must
   *  already arrive ordered by it; the Albums wall groups by artist. */
  readonly groupOf?: (item: T) => string;
  readonly groupHeaderHeight?: number;
}

/** One virtualised row of a grouped list: a group's header, or a run of items
 *  from start (inclusive) to end (exclusive). */
export type LayoutRow =
  | { readonly kind: "group"; readonly label: string }
  | { readonly kind: "items"; readonly start: number; readonly end: number };

/** Lays items out as header rows and item rows of at most perRow, a new header
 *  wherever the group label changes. */
export function groupLayout<T>(items: readonly T[], perRow: number, groupOf: (item: T) => string): LayoutRow[] {
  const rows: LayoutRow[] = [];
  let index = 0;
  while (index < items.length) {
    const label = groupOf(items[index] as T);
    rows.push({ kind: "group", label });
    let groupEnd = index;
    while (groupEnd < items.length && groupOf(items[groupEnd] as T) === label) groupEnd++;
    for (let start = index; start < groupEnd; start += perRow) {
      rows.push({ kind: "items", start, end: Math.min(start + perRow, groupEnd) });
    }
    index = groupEnd;
  }
  return rows;
}

const DEFAULT_ROW_HEIGHT = 36;

/** The headless core both library views render (section 21.2).
 *  See documentation/contributing/web-interface.md. */
export function useLibraryList<T>(source: ListSource<T>, view: ViewState) {
  const client = useQueryClient();
  const scrollRef = useRef<HTMLDivElement | null>(null);

  const listQuery = view.query;
  const [selected, setSelected] = useState<selection.Selection>(selection.NOTHING);
  const [lastToggled, setLastToggled] = useState<selection.Id | null>(null);
  // Back, forward or a link changes the view without setQuery: the selection goes with it, or it acts on rows not shown.
  const viewKey = query.key(listQuery);
  const [selectedIn, setSelectedIn] = useState(viewKey);
  if (selectedIn !== viewKey) {
    setSelectedIn(viewKey);
    setSelected(selection.NOTHING);
    setLastToggled(null);
  }

  // The view state is the URL, so a navigation into a filtered view arrives here
  // as a re-render. Holding a copy in state would ignore it (section 21.12).
  const setQuery = useCallback(
    (next: query.ListQuery) => {
      view.setQuery(next);
      // Or it acts on rows the user can no longer see.
      setSelected(selection.NOTHING);
      setLastToggled(null);
    },
    [view],
  );

  const queryKey = useMemo(
    () => [source.name, query.key(listQuery)] as const,
    [source.name, listQuery],
  );

  const pages = useInfiniteQuery({
    queryKey,
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) =>
      source.fetchPage({ cursor: pageParam, query: listQuery, signal }),
    // undefined stops TanStack asking again; an empty string would loop.
    getNextPageParam: (last: Page<T>) => last.next_cursor || undefined,
  });

  const items = useMemo(
    () => pages.data?.pages.flatMap((page) => page.items) ?? [],
    [pages.data],
  );
  const loadedIds = useMemo(() => items.map(source.idOf), [items, source]);

  // A table row holds one item, a poster row holds however many fit across.
  const perRow = Math.max(1, Math.floor(source.itemsPerRow ?? 1));
  const densityScale = useDensityScale();
  // A source that sets its own height has already applied the density to it.
  const rowHeight = source.rowHeight ?? Math.round(DEFAULT_ROW_HEIGHT * densityScale);
  const groupHeaderHeight = source.groupHeaderHeight ?? Math.round(DEFAULT_ROW_HEIGHT * densityScale);
  const { groupOf } = source;
  const layout = useMemo(
    () => (groupOf ? groupLayout(items, perRow, groupOf) : null),
    [items, perRow, groupOf],
  );
  const rowCount = layout ? layout.length : Math.ceil(items.length / perRow);

  const virtualizer = useVirtualizer({
    // One extra row: the sentinel that triggers the next fetch.
    count: rowCount + (pages.hasNextPage ? 1 : 0),
    getScrollElement: () => scrollRef.current,
    estimateSize: (index) => (layout?.[index]?.kind === "group" ? groupHeaderHeight : rowHeight),
    overscan: 8,
  });

  // Row positions are cached until the row count changes, so a new height with
  // the same count (a resized poster wall, posters to list, a regrouped page)
  // must reset them.
  useEffect(() => {
    virtualizer.measure();
  }, [virtualizer, rowHeight, perRow, groupHeaderHeight, layout]);

  // From the window, not a scroll handler, which at 500k rows fires far more
  // often than it needs to.
  const virtualItems = virtualizer.getVirtualItems();
  const lastVisible = virtualItems[virtualItems.length - 1]?.index ?? 0;
  useEffect(() => {
    // Not after a failed page: each failure re-renders, and asking again from here would never stop.
    if (pages.hasNextPage && !pages.isFetchingNextPage && !pages.isFetchNextPageError && lastVisible >= rowCount - 1) {
      void pages.fetchNextPage();
    }
  }, [lastVisible, rowCount, pages]);

  // A string, not the array: a caller writing its source inline hands over a new
  // array every render, and depending on that identity reopens the stream every
  // render. The list is meant to survive being called the obvious way.
  const topics = source.topics?.join(",") ?? "";
  const listName = source.name;
  const accepts = source.accepts;

  // Events are lossy and for notification only (ADR-9), so they invalidate.
  useEffect(() => {
    if (topics === "") return;

    // Invalidating an infinite query refetches every loaded page, so a burst of frames costs one refetch per window.
    const invalidate = throttle(() => void client.invalidateQueries({ queryKey: [listName] }), INVALIDATE_WINDOW_MS);
    // A resync means the client fell too far behind to replay.
    const unsubscribe = subscribe({
      topics: topics.split(","),
      onEvents: (events) => {
        if (!accepts || events.some(accepts)) invalidate.call();
      },
      onResync: invalidate.call,
    });
    return () => {
      unsubscribe();
      invalidate.cancel();
    };
  }, [client, listName, topics, accepts]);

  const toggle = useCallback(
    (id: selection.Id, extendRange = false) => {
      setSelected((current) =>
        extendRange && lastToggled !== null
          ? selection.selectRange(current, loadedIds, lastToggled, id)
          : selection.toggle(current, id),
      );
      setLastToggled(id);
    },
    [lastToggled, loadedIds],
  );

  return {
    query: listQuery,
    setQuery,
    sortBy: useCallback(
      (column: string) => setQuery(query.cycleSort(listQuery, column)),
      [listQuery, setQuery],
    ),
    filterBy: useCallback(
      (key: string, value: string) => setQuery(query.withFilter(listQuery, key, value)),
      [listQuery, setQuery],
    ),

    items,
    isLoading: pages.isPending,
    isFetchingMore: pages.isFetchingNextPage,
    error: pages.error,

    selection: selected,
    isSelected: useCallback((id: selection.Id) => selection.isSelected(selected, id), [selected]),
    toggle,
    selectAllMatching: useCallback(() => setSelected(selection.ALL), []),
    clearSelection: useCallback(() => setSelected(selection.NOTHING), []),
    selectionIsEmpty: selection.isEmpty(selected),
    // Null until the server reports a total; loaded rows are not the count.
    selectionCount: selection.count(selected, null),
    selectionRequest: useMemo(
      () => selection.toRequest(selected, listQuery.filters),
      [selected, listQuery.filters],
    ),

    scrollRef,
    perRow,
    layout,
    virtualizer,
    virtualItems,
    totalSize: virtualizer.getTotalSize(),
    hasMore: pages.hasNextPage,
  };
}

export type LibraryList<T> = ReturnType<typeof useLibraryList<T>>;
