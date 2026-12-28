import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { ChevronDown, ChevronLeft, ChevronRight, ChevronUp, Ellipsis, Maximize2, Minimize2, X } from "lucide-react";
import { useEffect, useRef, useState, type CSSProperties, type PointerEvent as ReactPointerEvent } from "react";

import { t } from "@/lib/i18n";

import { ErrorBoundary } from "../ErrorBoundary";
import { GRID_COLUMNS, hide, moveOnto, resize, step, type Placed, type WidgetId } from "./layout";
import type { Widget } from "./widgets";

export const ROW_PX = 34;
export const GAP_PX = 14;
const FIGURE_ROWS = 2;
const toolStyle = "rounded-md p-1 text-accent hover:bg-canvas focus-visible:outline-2 focus-visible:outline-accent";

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

  const track = (event: ReactPointerEvent, move: (at: PointerEvent) => void, done?: () => void) => {
    event.preventDefault();
    const stop = () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", stop);
      window.removeEventListener("pointercancel", stop);
      done?.();
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", stop);
    window.addEventListener("pointercancel", stop);
  };

  // The listeners outlive the render that added them, so each move builds on the latest order.
  const latest = useRef(layout);
  useEffect(() => {
    latest.current = layout;
  }, [layout]);

  const drag = (event: ReactPointerEvent, widget: WidgetId) => {
    if ((event.target as Element).closest("button")) return;
    setDragged(widget);
    track(event, (at) => {
      const over = document.elementFromPoint(at.clientX, at.clientY)?.closest<HTMLElement>("[data-widget]")?.dataset.widget as WidgetId | undefined;
      if (over && over !== widget) onChange(moveOnto(latest.current, widget, over));
    }, () => setDragged(undefined));
  };

  const pull = (event: ReactPointerEvent, placed: Placed) => {
    event.stopPropagation();
    const columnPx = ((grid.current?.clientWidth ?? 0) + GAP_PX) / GRID_COLUMNS;
    const from = { x: event.clientX, y: event.clientY };
    track(event, (at) => {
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
          { label: t("dashboard.edit.earlier"), Icon: ChevronLeft, next: () => step(layout, placed.widget, -1, visible) },
          { label: t("dashboard.edit.later"), Icon: ChevronRight, next: () => step(layout, placed.widget, 1, visible) },
          { label: t("dashboard.edit.narrower"), Icon: Minimize2, next: () => resize(layout, placed.widget, placed.columns - 1, placed.rows) },
          { label: t("dashboard.edit.wider"), Icon: Maximize2, next: () => resize(layout, placed.widget, placed.columns + 1, placed.rows) },
          { label: t("dashboard.edit.shorter"), Icon: ChevronUp, next: () => resize(layout, placed.widget, placed.columns, placed.rows - 1) },
          { label: t("dashboard.edit.taller"), Icon: ChevronDown, next: () => resize(layout, placed.widget, placed.columns, placed.rows + 1) },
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
                <div className="absolute top-1.5 right-1.5 flex rounded-lg border border-border-subtle bg-surface p-0.5 shadow">
                  <DropdownMenu.Root>
                    <DropdownMenu.Trigger aria-label={`${t("dashboard.edit.menu")}: ${name}`} title={t("dashboard.edit.menu")} className={toolStyle}>
                      <Ellipsis aria-hidden className="size-4" />
                    </DropdownMenu.Trigger>
                    <DropdownMenu.Portal>
                      <DropdownMenu.Content align="end" sideOffset={4} className="z-50 min-w-44 rounded-md border border-border-subtle bg-surface p-1 text-sm shadow-lg">
                        {steps.map(({ label, Icon, next }) => (
                          // Stays open, so several steps do not need the menu reopened each time.
                          <DropdownMenu.Item key={label} onSelect={(event) => { event.preventDefault(); onChange(next()); }} className="flex cursor-default items-center gap-2 rounded px-2 py-1.5 outline-none data-[highlighted]:bg-canvas">
                            <Icon aria-hidden className="size-4 text-accent" />
                            {label}
                          </DropdownMenu.Item>
                        ))}
                      </DropdownMenu.Content>
                    </DropdownMenu.Portal>
                  </DropdownMenu.Root>
                  <button type="button" aria-label={`${t("dashboard.edit.hide")}: ${name}`} title={t("dashboard.edit.hide")} onClick={() => onChange(hide(layout, placed.widget))} className={toolStyle}>
                    <X aria-hidden className="size-4" />
                  </button>
                </div>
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
