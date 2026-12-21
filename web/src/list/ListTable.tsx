import { t } from "@/lib/i18n";
import { Fragment, useRef, useState } from "react";
import { useLocation } from "@tanstack/react-router";

import { usePreference } from "@/lib/usePreference";

import type { LibraryList } from "./useLibraryList";
import type { Id } from "./selection";
import { useNarrow } from "./useNarrow";

export interface Column<T> {
  readonly key: string;
  readonly header: string;
  readonly render: (item: T) => React.ReactNode;
  /** Absent means the column cannot be sorted. */
  readonly sortable?: boolean;
  readonly width?: string;
}

/** The narrowest a dragged column may get. */
const MIN_COLUMN_PX = 48;

/** A short stable key of the column set, so each table of a page keeps its own widths. */
function columnsKey(columns: readonly { key: string }[]): string {
  let hash = 0;
  for (const char of columns.map((column) => column.key).join(",")) hash = (hash * 31 + char.charCodeAt(0)) >>> 0;
  return hash.toString(36);
}

/** The dense view. Presentational only (section 21.2). Columns can be dragged wider or narrower; the widths are kept per person. */
export function ListTable<T>({
  list,
  columns,
  idOf,
}: {
  list: LibraryList<T>;
  columns: readonly Column<T>[];
  idOf: (item: T) => Id;
}) {
  const pathname = useLocation({ select: (location) => location.pathname });
  const [stored, storeWidths] = usePreference<Record<string, number>>(`table.widths${pathname.replaceAll("/", ".")}.${columnsKey(columns)}`, {});
  // While a column is dragged its width follows the pointer without a save per movement.
  const [dragging, setDragging] = useState<Record<string, number> | null>(null);
  const widths = dragging ?? stored;
  const headerCells = useRef<Record<string, HTMLDivElement | null>>({});
  const template = columns.map((column) => (widths[column.key] ? `${widths[column.key]}px` : (column.width ?? "1fr"))).join(" ");
  const narrow = useNarrow();

  const startResize = (key: string, event: React.PointerEvent) => {
    event.preventDefault();
    event.stopPropagation();
    const startX = event.clientX;
    const startWidth = headerCells.current[key]?.getBoundingClientRect().width ?? MIN_COLUMN_PX;
    let latest = { ...stored };
    const move = (moved: PointerEvent) => {
      latest = { ...stored, [key]: Math.max(MIN_COLUMN_PX, Math.round(startWidth + moved.clientX - startX)) };
      setDragging(latest);
    };
    const finish = () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", finish);
      setDragging(null);
      storeWidths(latest);
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", finish);
  };

  // Density is the point of this view and cannot survive the width, so below the
  // breakpoint the same rows are rendered as cards (section 21.8).
  if (narrow) {
    return <CardList list={list} columns={columns} idOf={idOf} />;
  }

  // Taken off the list first: the compiler reads `ref={list.scrollRef}` as reading a ref during render.
  const { scrollRef } = list;
  return (
    <div className="flex h-full flex-col">
      <div
        role="row"
        className="grid shrink-0 gap-3 border-b border-border-subtle bg-surface px-3 py-2
                   text-xs font-medium text-ink-muted"
        style={{ gridTemplateColumns: `2rem ${template}` }}
      >
        <span />
        {columns.map((column) => (
          <div
            key={column.key}
            ref={(element) => {
              headerCells.current[column.key] = element;
            }}
            role="columnheader"
            aria-sort={list.query.sort === column.key ? (list.query.direction === "asc" ? "ascending" : "descending") : undefined}
            className="relative flex min-w-0 items-center"
          >
            <button
              type="button"
              disabled={!column.sortable}
              onClick={() => list.sortBy(column.key)}
              className="flex min-w-0 items-center gap-1 truncate text-left enabled:hover:text-ink
                         disabled:cursor-default"
            >
              {column.header}
              {list.query.sort === column.key && (
                <span aria-hidden>{list.query.direction === "asc" ? "▲" : "▼"}</span>
              )}
            </button>
            {column.header !== "" && (
              <span
                role="separator"
                aria-orientation="vertical"
                aria-label={t("listTable.resize", { header: column.header })}
                onPointerDown={(event) => startResize(column.key, event)}
                className="absolute -right-2 inset-y-0 w-3 cursor-col-resize touch-none hover:bg-accent/30"
              />
            )}
          </div>
        ))}
      </div>

      <div ref={scrollRef} className="min-h-0 flex-1 overflow-auto">
        {/* Full collection height, so the scrollbar tells the truth. */}
        <div style={{ height: list.totalSize, position: "relative" }}>
          {list.virtualItems.map((virtual) => {
            const item = list.items[virtual.index];
            if (!item) return <LoadingRow key="more" virtual={virtual} />;

            const id = idOf(item);
            const selected = list.isSelected(id);
            return (
              <div
                key={id}
                role="row"
                tabIndex={-1}
                aria-selected={selected}
                onClick={(event) => list.toggle(id, event.shiftKey)}
                className={`absolute inset-x-0 grid cursor-default items-center gap-3 border-b focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-accent
                            border-border-subtle/60 px-3 text-sm
                            ${selected ? "bg-accent/10" : "hover:bg-surface"}`}
                style={{
                  height: virtual.size,
                  transform: `translateY(${virtual.start}px)`,
                  gridTemplateColumns: `2rem ${template}`,
                }}
              >
                <input
                  type="checkbox"
                  checked={selected}
                  aria-label={t("listTable.selectRow", { id })}
                  onChange={() => list.toggle(id)}
                  onClick={(event) => event.stopPropagation()}
                />
                {columns.map((column) => (
                  <span key={column.key} className="truncate">
                    {column.render(item)}
                  </span>
                ))}
              </div>
            );
          })}
        </div>
      </div>
    </div>
  );
}

function LoadingRow({ virtual }: { virtual: { size: number; start: number } }) {
  return (
    <div
      className="absolute inset-x-0 px-3 text-sm text-ink-muted"
      style={{ height: virtual.size, transform: `translateY(${virtual.start}px)` }}
    >
      {t("listTable.loadingMore")}
    </div>
  );
}

/** The same rows, stacked, for a viewport too narrow for a table. */
function CardList<T>({
  list,
  columns,
  idOf,
}: {
  list: LibraryList<T>;
  columns: readonly Column<T>[];
  idOf: (item: T) => Id;
}) {
  // Taken off the list first: the compiler reads `ref={list.scrollRef}` as reading a ref during render.
  const { scrollRef } = list;
  return (
    <div ref={scrollRef} className="h-full overflow-auto p-2">
      <div style={{ height: list.totalSize, position: "relative" }}>
        {list.virtualItems.map((virtual) => {
          const item = list.items[virtual.index];
          if (!item) return null;

          const id = idOf(item);
          const selected = list.isSelected(id);
          return (
            <button
              key={id}
              type="button"
              aria-pressed={selected}
              onClick={() => list.toggle(id)}
              className={`absolute inset-x-0 block rounded-md border p-3 text-left text-sm ${
                selected ? "border-accent bg-accent/10" : "border-border-subtle bg-surface"
              }`}
              style={{
                height: virtual.size - 6,
                transform: `translateY(${virtual.start}px)`,
              }}
            >
              <dl className="grid grid-cols-[6rem_1fr] gap-x-3 gap-y-0.5">
                {columns.map((column) => (
                  <Fragment key={column.key}>
                    <dt className="truncate text-xs text-ink-muted">{column.header}</dt>
                    <dd className="truncate">{column.render(item)}</dd>
                  </Fragment>
                ))}
              </dl>
            </button>
          );
        })}
      </div>
    </div>
  );
}
