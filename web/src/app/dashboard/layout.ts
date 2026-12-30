import type { DashboardEntry, DashboardWidget } from "@/lib/interfacePreferences";

export const GRID_COLUMNS = 12;
const MAX_ROWS = 20;

interface Size {
  readonly columns: number;
  readonly rows: number;
}

/** Every widget's default and smallest size; the ones not on the default page wait in the gallery. */
export const WIDGET_SIZES = {
  libraries_count: { size: { columns: 3, rows: 2 }, min: { columns: 2, rows: 2 }, byDefault: true },
  available: { size: { columns: 3, rows: 2 }, min: { columns: 2, rows: 2 }, byDefault: true },
  wanted: { size: { columns: 3, rows: 2 }, min: { columns: 2, rows: 2 }, byDefault: true },
  free_space: { size: { columns: 3, rows: 2 }, min: { columns: 2, rows: 2 }, byDefault: true },
  downloads: { size: { columns: 4, rows: 5 }, min: { columns: 3, rows: 4 }, byDefault: true },
  transcoding: { size: { columns: 4, rows: 5 }, min: { columns: 3, rows: 4 }, byDefault: true },
  attention: { size: { columns: 4, rows: 5 }, min: { columns: 3, rows: 4 }, byDefault: true },
  recent: { size: { columns: 12, rows: 6 }, min: { columns: 6, rows: 6 }, byDefault: true },
  duplicates: { size: { columns: 3, rows: 5 }, min: { columns: 3, rows: 4 }, byDefault: true },
  nodes: { size: { columns: 3, rows: 5 }, min: { columns: 3, rows: 4 }, byDefault: true },
  federation: { size: { columns: 3, rows: 5 }, min: { columns: 3, rows: 4 }, byDefault: true },
  storage: { size: { columns: 3, rows: 5 }, min: { columns: 3, rows: 4 }, byDefault: true },
  coming_soon: { size: { columns: 6, rows: 6 }, min: { columns: 4, rows: 4 }, byDefault: true },
  suggested: { size: { columns: 6, rows: 6 }, min: { columns: 4, rows: 4 }, byDefault: true },
  growth: { size: { columns: 12, rows: 5 }, min: { columns: 6, rows: 5 }, byDefault: true },
  libraries: { size: { columns: 6, rows: 5 }, min: { columns: 3, rows: 4 }, byDefault: false },
  scans: { size: { columns: 6, rows: 4 }, min: { columns: 3, rows: 3 }, byDefault: false },
  problems: { size: { columns: 6, rows: 5 }, min: { columns: 3, rows: 4 }, byDefault: false },
  requests: { size: { columns: 4, rows: 5 }, min: { columns: 3, rows: 4 }, byDefault: false },
  imports: { size: { columns: 12, rows: 3 }, min: { columns: 3, rows: 3 }, byDefault: true },
  schedule: { size: { columns: 6, rows: 6 }, min: { columns: 4, rows: 5 }, byDefault: false },
  clock: { size: { columns: 3, rows: 2 }, min: { columns: 2, rows: 2 }, byDefault: false },
  month_calendar: { size: { columns: 4, rows: 7 }, min: { columns: 3, rows: 6 }, byDefault: false },
  system: { size: { columns: 4, rows: 6 }, min: { columns: 3, rows: 5 }, byDefault: false },
  history: { size: { columns: 4, rows: 5 }, min: { columns: 3, rows: 4 }, byDefault: false },
  subtitles: { size: { columns: 4, rows: 5 }, min: { columns: 3, rows: 4 }, byDefault: false },
  cache: { size: { columns: 3, rows: 4 }, min: { columns: 3, rows: 3 }, byDefault: false },
  on_this_day: { size: { columns: 4, rows: 5 }, min: { columns: 3, rows: 4 }, byDefault: false },
} as const satisfies Record<string, { size: Size; min: Size; byDefault: boolean }>;

export type WidgetId = keyof typeof WIDGET_SIZES;
export interface Placed extends Size {
  readonly widget: WidgetId;
}

const ALL = Object.keys(WIDGET_SIZES) as WidgetId[];
const isWidget = (id: unknown): id is WidgetId => typeof id === "string" && Object.hasOwn(WIDGET_SIZES, id);

const atDefaultSize = (widget: WidgetId): Placed => ({ widget, ...WIDGET_SIZES[widget].size });

export const DEFAULT_LAYOUT: readonly Placed[] = ALL.filter((id) => WIDGET_SIZES[id].byDefault).map(atDefaultSize);

const within = (value: unknown, min: number, max: number, fallback: number) =>
  typeof value === "number" && Number.isFinite(value) ? Math.min(max, Math.max(min, Math.round(value))) : fallback;

function clamped(widget: WidgetId, columns: unknown, rows: unknown): Placed {
  const { size, min } = WIDGET_SIZES[widget];
  return { widget, columns: within(columns, min.columns, GRID_COLUMNS, size.columns), rows: within(rows, min.rows, MAX_ROWS, size.rows) };
}

/** A stored layout with unknown and repeated widgets dropped and sizes brought into range. */
export function normaliseLayout(stored: unknown): Placed[] {
  if (!Array.isArray(stored)) return [...DEFAULT_LAYOUT];
  const seen = new Set<WidgetId>();
  return (stored as Partial<Placed>[]).flatMap((entry) => {
    if (!isWidget(entry?.widget) || seen.has(entry.widget)) return [];
    seen.add(entry.widget);
    return [clamped(entry.widget, entry.columns, entry.rows)];
  });
}

// What each section of the released dashboard became.
const SUCCESSORS: Partial<Record<DashboardWidget, WidgetId>> = {
  attention: "attention",
  scanning: "scans",
  downloads: "downloads",
  discover: "suggested",
  recent: "recent",
  libraries: "libraries",
};

/** The first layout of someone who arranged the released dashboard: what they hid stays away, their order holds. */
export function fromSections(stored: readonly DashboardEntry[]): Placed[] {
  if (stored.length === 0) return [...DEFAULT_LAYOUT];
  const successors = stored.flatMap((entry) => {
    const widget = SUCCESSORS[entry.widget];
    return widget ? [{ widget, shown: entry.shown }] : [];
  });
  const hidden = new Set(successors.filter((entry) => !entry.shown).map((entry) => entry.widget));
  const ordered = successors.filter((entry) => entry.shown).map((entry) => entry.widget);
  const queue = ordered.filter((widget) => WIDGET_SIZES[widget].byDefault);
  const extra = ordered.filter((widget) => !WIDGET_SIZES[widget].byDefault);
  // Their sections take the places the same widgets have by default; what only they had goes to the end.
  const filled = DEFAULT_LAYOUT.filter((entry) => !hidden.has(entry.widget)).map((entry) => (ordered.includes(entry.widget) ? atDefaultSize(queue.shift()!) : entry));
  return [...filled, ...extra.map(atDefaultSize)];
}

/** The default layout for one viewer: widgets they cannot see leave holes, so the others in a row share its whole width. */
export function fillRows(layout: readonly Placed[], visible: (widget: WidgetId) => boolean): Placed[] {
  const rows: Placed[][] = [];
  let used = GRID_COLUMNS;
  for (const entry of layout.filter((placed) => visible(placed.widget))) {
    if (used + entry.columns > GRID_COLUMNS) {
      rows.push([]);
      used = 0;
    }
    rows.at(-1)!.push(entry);
    used += entry.columns;
  }
  const widths = new Map(rows.flatMap((row) => {
    const spare = GRID_COLUMNS - row.reduce((sum, entry) => sum + entry.columns, 0);
    return row.map((entry, at) => [entry.widget, entry.columns + Math.floor(spare / row.length) + (at < spare % row.length ? 1 : 0)] as const);
  }));
  return layout.map((entry) => ({ ...entry, columns: widths.get(entry.widget) ?? entry.columns }));
}

/** Moves a widget to where another one stands. */
export function moveOnto(layout: readonly Placed[], widget: WidgetId, target: WidgetId): Placed[] {
  const from = layout.findIndex((entry) => entry.widget === widget);
  const to = layout.findIndex((entry) => entry.widget === target);
  if (from < 0 || to < 0 || from === to) return [...layout];
  const next = [...layout];
  next.splice(to, 0, ...next.splice(from, 1));
  return next;
}

/** One step earlier or later among the widgets the viewer can see. */
export function step(layout: readonly Placed[], widget: WidgetId, by: -1 | 1, visible: (widget: WidgetId) => boolean): Placed[] {
  const shown = layout.filter((entry) => visible(entry.widget));
  const neighbour = shown[shown.findIndex((entry) => entry.widget === widget) + by];
  return neighbour ? moveOnto(layout, widget, neighbour.widget) : [...layout];
}

export const resize = (layout: readonly Placed[], widget: WidgetId, columns: number, rows: number): Placed[] =>
  layout.map((entry) => (entry.widget === widget ? clamped(widget, columns, rows) : entry));

export const hide = (layout: readonly Placed[], widget: WidgetId): Placed[] => layout.filter((entry) => entry.widget !== widget);

export const add = (layout: readonly Placed[], widget: WidgetId): Placed[] =>
  layout.some((entry) => entry.widget === widget) ? [...layout] : [...layout, atDefaultSize(widget)];

export const notPlaced = (layout: readonly Placed[]): WidgetId[] => ALL.filter((id) => !layout.some((entry) => entry.widget === id));
