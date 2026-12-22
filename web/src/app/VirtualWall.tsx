import { useVirtualizer } from "@tanstack/react-virtual";
import { useEffect, useRef, useState, type ReactNode } from "react";

/** A scrolling wall of items of which only the visible rows are in the page. With a columnWidth the items tile in as
 *  many columns as fit; without, they are one column of rows of any height. onNearEnd fires when the last rows come into view. */
export function VirtualWall<T>({
  items,
  itemKey,
  render,
  estimate,
  columnWidth,
  gap = 16,
  maxHeight = "70vh",
  onNearEnd,
  jumpTo,
}: {
  items: readonly T[];
  itemKey: (item: T) => string;
  render: (item: T) => ReactNode;
  /** The height a row is expected to have until it is measured. */
  estimate: number;
  columnWidth?: number;
  gap?: number;
  maxHeight?: string;
  onNearEnd?: () => void;
  /** The item to bring to the top; a new object jumps again. */
  jumpTo?: { index: number };
}) {
  const scroller = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(800);
  useEffect(() => {
    const element = scroller.current;
    if (!element || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(([entry]) => entry && entry.contentRect.width > 0 && setWidth(entry.contentRect.width));
    observer.observe(element);
    return () => observer.disconnect();
  }, []);
  const columns = columnWidth ? Math.max(1, Math.floor((width + gap) / (columnWidth + gap))) : 1;
  const rowCount = Math.ceil(items.length / columns);
  const virtualizer = useVirtualizer({
    count: rowCount,
    getScrollElement: () => scroller.current,
    estimateSize: () => estimate + gap,
    overscan: 4,
    initialRect: { width: 800, height: 600 },
    getItemKey: (row) => items[row * columns] ? itemKey(items[row * columns]!) : row,
  });
  const visible = virtualizer.getVirtualItems();
  const last = visible[visible.length - 1];
  const nearEnd = last !== undefined && last.index >= rowCount - 3;
  useEffect(() => {
    if (nearEnd) onNearEnd?.();
  }, [nearEnd, rowCount, onNearEnd]);
  const { scrollToIndex } = virtualizer;
  // Only a new jump scrolls: a column count that changes later must not.
  const columnsNow = useRef(columns);
  columnsNow.current = columns;
  useEffect(() => {
    if (jumpTo) scrollToIndex(Math.floor(jumpTo.index / columnsNow.current), { align: "start" });
  }, [jumpTo, scrollToIndex]);
  return (
    <div ref={scroller} style={{ maxHeight }} className="overflow-y-auto">
      <div style={{ height: virtualizer.getTotalSize(), position: "relative" }}>
        {visible.map((row) => (
          <div
            key={row.key}
            ref={virtualizer.measureElement}
            data-index={row.index}
            style={{ position: "absolute", top: 0, left: 0, width: "100%", transform: `translateY(${row.start}px)`, paddingBottom: gap }}
          >
            <div className="grid" style={{ gridTemplateColumns: `repeat(${columns}, minmax(0, 1fr))`, gap }}>
              {items.slice(row.index * columns, row.index * columns + columns).map((item) => (
                <div key={itemKey(item)}>{render(item)}</div>
              ))}
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}
