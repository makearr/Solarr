import { ChevronDown, ChevronLeft, ChevronRight, ChevronUp, Maximize2, Minimize2 } from "lucide-react";
import { useEffect, useRef, useState, type CSSProperties, type PointerEvent as ReactPointerEvent } from "react";

import { t } from "@/lib/i18n";
import { ArrangeTools, idUnder, trackPointer } from "@/ui/Arrange";

import { ErrorBoundary } from "../ErrorBoundary";
import { GRID_COLUMNS, hide, moveOnto, resize, step, type Placed, type WidgetId } from "./layout";
import type { Widget } from "./widgets";

export const ROW_PX = 34;
export const GAP_PX = 14;
const FIGURE_ROWS = 2;

/** Under 1181 px figures and narrow widgets take half the width; under 768 px only figures stay side by side. */
function spanClass(placed: Placed, lone: boolean): string {
  const stored = "min-[1181px]:[grid-column:span_var(--columns)]";
  if (lone) return `col-span-12 ${stored}`;
  if (placed.rows <= FIGURE_ROWS) return `col-span-6 ${stored}`;
  if (placed.columns <= 3) return `col-span-12 md:max-[1181px]:col-span-6 ${stored}`;
  return `col-span-12 ${stored}`;
}

interface Props {
  readonly layout: readonly Placed[];
  readonly widgets: ReadonlyMap<WidgetId, Widget>;
  readonly editing: boolean;
  readonly onChange: (next: Placed[]) => void;
}

/** The widgets on a twelve-column grid. Editing adds drag, corner resize and a button for each, for the keyboard. */
export function Grid({ layout, widgets, editing, onChange }: Props) {
  const grid = useRef<HTMLDivElement>(null);
  const [dragged, setDragged] = useState<WidgetId>();
  const visible = (id: WidgetId) => widgets.has(id);
  // An odd number of figures would leave a hole beside the last one where they stand two to a row.
  const figures = layout.filter((placed) => visible(placed.widget) && placed.rows <= FIGURE_ROWS);
  const lone = figures.length % 2 === 1 ? figures.at(-1)?.widget : undefined;

  // The listeners outlive the render that added them, so each move builds on the latest order.
  const latest = useRef(layout);
  useEffect(() => {
    latest.current = layout;
  }, [layout]);

  const drag = (event: ReactPointerEvent, widget: WidgetId) => {
    if ((event.target as Element).closest("button")) return;
    setDragged(widget);
    trackPointer(event, (at) => {
      const over = idUnder(at, "widget") as WidgetId | undefined;
      if (over && over !== widget) onChange(moveOnto(latest.current, widget, over));
    }, () => setDragged(undefined));
  };

  const pull = (event: ReactPointerEvent, placed: Placed) => {
    event.stopPropagation();
    const columnPx = ((grid.current?.clientWidth ?? 0) + GAP_PX) / GRID_COLUMNS;
    const from = { x: event.clientX, y: event.clientY };
    trackPointer(event, (at) => {
      const columns = placed.columns + Math.round((at.clientX - from.x) / (columnPx || 1));
      const rows = placed.rows + Math.round((at.clientY - from.y) / (ROW_PX + GAP_PX));
      onChange(resize(latest.current, placed.widget, columns, rows));
    });
  };

  return (
    <div ref={grid} className="grid grid-flow-row-dense grid-cols-12 gap-3.5 md:auto-rows-[34px]">
      {layout.map((placed) => {
        const widget = widgets.get(placed.widget);
        if (!widget) return null;
        const name = t(widget.title);
        const steps = [
          { label: t("dashboard.edit.earlier"), Icon: ChevronLeft, run: () => onChange(step(layout, placed.widget, -1, visible)) },
          { label: t("dashboard.edit.later"), Icon: ChevronRight, run: () => onChange(step(layout, placed.widget, 1, visible)) },
          { label: t("dashboard.edit.narrower"), Icon: Minimize2, run: () => onChange(resize(layout, placed.widget, placed.columns - 1, placed.rows)) },
          { label: t("dashboard.edit.wider"), Icon: Maximize2, run: () => onChange(resize(layout, placed.widget, placed.columns + 1, placed.rows)) },
          { label: t("dashboard.edit.shorter"), Icon: ChevronUp, run: () => onChange(resize(layout, placed.widget, placed.columns, placed.rows - 1)) },
          { label: t("dashboard.edit.taller"), Icon: ChevronDown, run: () => onChange(resize(layout, placed.widget, placed.columns, placed.rows + 1)) },
        ];
        return (
          <div
            key={placed.widget}
            data-widget={placed.widget}
            // A widget with nothing to show renders nothing, and its place closes up.
            className={`relative min-w-0 empty:hidden max-md:flex max-md:max-h-(--height) max-md:flex-col md:[grid-row:span_var(--rows)] ${spanClass(placed, placed.widget === lone)} ${editing ? "touch-none cursor-grab select-none" : ""} ${dragged === placed.widget ? "opacity-60" : ""}`}
            style={{ "--columns": placed.columns, "--rows": placed.rows, "--height": `${placed.rows * (ROW_PX + GAP_PX) - GAP_PX}px` } as CSSProperties}
            onPointerDown={editing ? (event) => drag(event, placed.widget) : undefined}
          >
            {editing ? (
              <>
                <div inert className="h-full max-md:flex max-md:min-h-0 max-md:flex-col">
                  <ErrorBoundary name={name}><widget.Body rows={placed.rows} /></ErrorBoundary>
                </div>
                <div className="pointer-events-none absolute inset-0 rounded-[14px] border border-dashed border-accent" />
                <ArrangeTools name={name} steps={steps} onHide={() => onChange(hide(layout, placed.widget))} />
                <span aria-hidden onPointerDown={(event) => pull(event, placed)} className="absolute right-1 bottom-1 size-4 cursor-nwse-resize touch-none rounded-br-[10px] border-r-2 border-b-2 border-accent" />
              </>
            ) : (
              <ErrorBoundary name={name}><widget.Body rows={placed.rows} /></ErrorBoundary>
            )}
          </div>
        );
      })}
    </div>
  );
}
