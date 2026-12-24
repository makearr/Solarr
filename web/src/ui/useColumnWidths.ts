import { useRef, useState } from "react";

import { usePreference } from "@/lib/usePreference";

/** The narrowest a dragged column may get. */
const MIN_COLUMN_PX = 48;

/** The dragged widths of a table's columns, kept per person under `name`: the header cells register themselves, a grip starts the drag. */
export function useColumnWidths(name: string) {
  const [stored, store] = usePreference<Record<string, number>>(name, {});
  // While a column is dragged its width follows the pointer without a save per movement.
  const [dragging, setDragging] = useState<Record<string, number> | null>(null);
  const headers = useRef<Record<string, HTMLElement | null>>({});

  const startResize = (key: string, event: React.PointerEvent) => {
    event.preventDefault();
    event.stopPropagation();
    const startX = event.clientX;
    const startWidth = headers.current[key]?.getBoundingClientRect().width ?? MIN_COLUMN_PX;
    let latest = stored;
    const move = (moved: PointerEvent) => {
      latest = { ...stored, [key]: Math.max(MIN_COLUMN_PX, Math.round(startWidth + moved.clientX - startX)) };
      setDragging(latest);
    };
    const finish = () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", finish);
      window.removeEventListener("pointercancel", finish);
      setDragging(null);
      // A click on the grip without a drag changes nothing.
      if (latest !== stored) store(latest);
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", finish);
    window.addEventListener("pointercancel", finish);
  };

  return {
    widths: dragging ?? stored,
    header: (key: string) => (element: HTMLElement | null) => {
      headers.current[key] = element;
    },
    startResize,
  };
}
