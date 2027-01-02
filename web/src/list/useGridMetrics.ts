import { useEffect, useState, type RefObject } from "react";

import { useDensityScale } from "@/lib/density";

export interface GridMetrics {
  /** How many posters fit across. Never below 1. */
  columns: number;
  /** The width one poster gets, so a square cover's row height is known
   *  before the virtualiser asks for it. */
  cellWidth: number;
}

const TWO_ACROSS_MIN = 140;

/** Measures `ref` and works out how many posters of at least `minWidth` fit
 *  across it, with `gap` between them and `padding` either side. Remeasured
 *  as the element resizes. */
export function useGridMetrics(
  ref: RefObject<HTMLElement | null>,
  minWidth: number,
  gap: number,
  padding: number,
  scale?: number,
): GridMetrics {
  const appScale = useDensityScale();
  const wanted = minWidth * (scale ?? appScale);
  const [metrics, setMetrics] = useState<GridMetrics>({ columns: 1, cellWidth: wanted });

  useEffect(() => {
    const element = ref.current;
    if (!element) return;

    const measure = (outerWidth: number) => {
      const available = Math.max(0, outerWidth - padding * 2);
      const fit = Math.max(1, Math.floor((available + gap) / (wanted + gap)));
      // A phone shows two covers across, where one would fill the screen.
      const columns = fit === 1 && (available - gap) / 2 >= TWO_ACROSS_MIN ? 2 : fit;
      const cellWidth = Math.max(1, (available - gap * (columns - 1)) / columns);
      setMetrics((current) =>
        current.columns === columns && Math.abs(current.cellWidth - cellWidth) < 1
          ? current
          : { columns, cellWidth },
      );
    };

    measure(element.clientWidth);
    const observer = new ResizeObserver((entries) => {
      const entry = entries[0];
      if (entry) measure(entry.contentRect.width);
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, [ref, wanted, gap, padding]);

  return metrics;
}
