import { useCallback, useEffect, type MouseEvent } from "react";
import { useNavigate, useSearch } from "@tanstack/react-router";

import type { LibraryList } from "@/list/useLibraryList";

import { isPlainClick, movedIndex, rowOfIndex, workOfPath } from "./panelSelection";

const ARROWS = ["ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown"];

/** The work the panel shows, kept in `?item=`; a plain click on a title selects it instead of opening its page. */
export function usePanelSelection<T extends { id: number }>({ enabled, list }: { enabled: boolean; list: LibraryList<T> }) {
  const search = useSearch({ strict: false }) as { item?: unknown };
  const navigate = useNavigate();
  const item = Number(search.item);
  const selected = enabled && Number.isInteger(item) && item > 0 ? item : undefined;

  const select = useCallback(
    (id: number | undefined) => {
      void navigate({ to: ".", search: ((previous: Record<string, unknown>) => ({ ...previous, item: id })) as never, replace: true });
    },
    [navigate],
  );

  const onAreaClick = (event: MouseEvent) => {
    if (!enabled || !isPlainClick(event) || !(event.target instanceof Element)) return;
    // A button inside a linked poster or row keeps its own click.
    const hit = event.target.closest("a, button, input, select");
    if (!(hit instanceof HTMLAnchorElement)) return;
    const id = workOfPath(hit.pathname);
    if (id === undefined) return;
    event.preventDefault();
    select(id);
  };

  const { items, perRow, layout, virtualizer } = list;
  const index = selected === undefined ? -1 : items.findIndex((entry) => entry.id === selected);

  // The grid narrows when the panel opens, which moves the selected item to another row.
  useEffect(() => {
    if (index >= 0) virtualizer.scrollToIndex(rowOfIndex(index, perRow, layout), { align: "auto" });
  }, [index, perRow, layout, virtualizer]);

  useEffect(() => {
    if (selected === undefined) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.ctrlKey || event.metaKey || event.altKey) return;
      // Another dialog or menu has the keys; the panel's own sheet does not count.
      if (document.querySelector('[role="menu"], [role="dialog"]:not([data-work-sheet])')) return;
      const target = event.target instanceof Element ? event.target : null;
      if (target?.closest("input, select, textarea")) return;
      if (event.key === "Escape") {
        select(undefined);
      } else if (ARROWS.includes(event.key) && index >= 0) {
        event.preventDefault();
        const next = items[movedIndex(index, event.key, items.length, perRow, layout)];
        if (next) select(next.id);
      } else if (event.key === "Enter") {
        const hit = target?.closest("a, button");
        if (hit && !(hit instanceof HTMLAnchorElement && workOfPath(hit.pathname) === selected)) return;
        event.preventDefault();
        // The panel's own link knows which library holds the work.
        document.querySelector<HTMLAnchorElement>("a[data-open-page]")?.click();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [selected, index, items, perRow, layout, select]);

  return { selected, select, onAreaClick };
}
