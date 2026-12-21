import { useNavigate, useSearch } from "@tanstack/react-router";
import { useMemo, useRef, useState, type ReactNode } from "react";

import { usePreference } from "@/lib/usePreference";
import { t } from "@/lib/i18n";

export interface DataColumn<T> {
  readonly key: string;
  readonly header: string;
  readonly render: (row: T) => ReactNode;
  /** What the column sorts by; absent means the header does not sort. Rows with no value come last. */
  readonly sortValue?: (row: T) => string | number | null | undefined;
  readonly align?: "left" | "right";
  /** The width in pixels before a person drags it; absent shares what is left. */
  readonly width?: number;
}

const MIN_COLUMN_PX = 48;

/** The rows ordered by one column, ascending or descending; no column or no sort value keeps the order given. */
export function sortRows<T>(rows: readonly T[], column: DataColumn<T> | undefined, direction: "asc" | "desc"): readonly T[] {
  const value = column?.sortValue;
  if (!value) return rows;
  const sign = direction === "desc" ? -1 : 1;
  return [...rows].sort((a, b) => {
    const left = value(a);
    const right = value(b);
    if (left == null && right == null) return 0;
    if (left == null) return 1;
    if (right == null) return -1;
    const order = typeof left === "number" && typeof right === "number" ? left - right : String(left).localeCompare(String(right), undefined, { numeric: true });
    return order * sign;
  });
}

/** The one table of fully loaded data: header clicks sort ascending, descending, then as given (kept in the address as
 *  `<prefix>sort` and `<prefix>dir`), columns drag wider or narrower and the widths are kept per account. Lists the server
 *  pages use ListTable, which sorts on the server. */
export function DataTable<T>({
  name,
  columns,
  rows,
  rowKey,
  searchPrefix = "",
  caption,
  rowClassName,
}: {
  /** Names the table's saved widths. */
  name: string;
  columns: readonly DataColumn<T>[];
  rows: readonly T[];
  rowKey: (row: T) => string | number;
  /** Tells two tables of one page apart in the address. */
  searchPrefix?: string;
  caption?: string;
  /** Extra classes of one row, to stress it. */
  rowClassName?: (row: T) => string;
}) {
  const navigate = useNavigate();
  const search = useSearch({ strict: false }) as Record<string, unknown>;
  const sortKey = typeof search[`${searchPrefix}sort`] === "string" ? (search[`${searchPrefix}sort`] as string) : undefined;
  const direction = search[`${searchPrefix}dir`] === "desc" ? "desc" : "asc";
  const sorted = useMemo(
    () => sortRows(rows, columns.find((column) => column.key === sortKey), direction),
    [rows, columns, sortKey, direction],
  );

  const [stored, storeWidths] = usePreference<Record<string, number>>(`table.widths.${name}`, {});
  const [dragging, setDragging] = useState<Record<string, number> | null>(null);
  const widths = dragging ?? stored;
  const headers = useRef<Record<string, HTMLTableCellElement | null>>({});

  const sortBy = (key: string) => {
    const next = sortKey !== key ? { sort: key, dir: undefined } : direction === "asc" ? { sort: key, dir: "desc" } : { sort: undefined, dir: undefined };
    void navigate({
      to: ".",
      replace: true,
      search: ((previous: Record<string, unknown>) => ({ ...previous, [`${searchPrefix}sort`]: next.sort, [`${searchPrefix}dir`]: next.dir })) as never,
    });
  };

  const startResize = (key: string, event: React.PointerEvent) => {
    event.preventDefault();
    event.stopPropagation();
    const startX = event.clientX;
    const startWidth = headers.current[key]?.getBoundingClientRect().width ?? MIN_COLUMN_PX;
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

  return (
    <div className="overflow-x-auto">
      <table className="w-full table-fixed text-sm">
        {caption && <caption className="sr-only">{caption}</caption>}
        <colgroup>
          {columns.map((column) => {
            const width = widths[column.key] ?? column.width;
            return <col key={column.key} style={width ? { width: `${width}px` } : undefined} />;
          })}
        </colgroup>
        <thead>
          <tr className="text-left text-xs text-ink-muted">
            {columns.map((column) => (
              <th
                key={column.key}
                ref={(element) => {
                  headers.current[column.key] = element;
                }}
                scope="col"
                aria-sort={sortKey === column.key ? (direction === "asc" ? "ascending" : "descending") : undefined}
                className={`relative px-2 py-1 font-normal ${column.align === "right" ? "text-right" : ""}`}
              >
                {column.sortValue ? (
                  <button type="button" onClick={() => sortBy(column.key)} className="max-w-full truncate hover:text-ink">
                    {column.header}
                    {sortKey === column.key && <span aria-hidden> {direction === "asc" ? "▲" : "▼"}</span>}
                  </button>
                ) : (
                  <span className="truncate">{column.header}</span>
                )}
                {column.header !== "" && (
                  <span
                    role="separator"
                    aria-orientation="vertical"
                    aria-label={t("dataTable.resize", { header: column.header })}
                    onPointerDown={(event) => startResize(column.key, event)}
                    className="absolute inset-y-0 -right-1 z-10 w-2 cursor-col-resize touch-none hover:bg-accent/30"
                  />
                )}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {sorted.map((row) => (
            <tr key={rowKey(row)} className={`border-t border-border-subtle ${rowClassName?.(row) ?? ""}`}>
              {columns.map((column) => (
                <td key={column.key} className={`truncate px-2 py-1.5 ${column.align === "right" ? "text-right tabular-nums" : ""}`}>
                  {column.render(row)}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}
