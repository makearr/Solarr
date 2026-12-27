import type { LayoutRow } from "@/list/useLibraryList";

/** Below this the panel is a sheet over the grid, from it a column beside the grid. */
export const PANEL_BESIDE = 1180;

/** The work a link to a title page names, else undefined. */
export function workOfPath(pathname: string): number | undefined {
  const match = /\/library\/\d+\/works\/(\d+)\/?$/.exec(pathname);
  return match ? Number(match[1]) : undefined;
}

/** A plain primary click; with a modifier or another button the browser opens the page itself. */
export function isPlainClick(event: { button: number; ctrlKey: boolean; metaKey: boolean; shiftKey: boolean; altKey: boolean }): boolean {
  return event.button === 0 && !event.ctrlKey && !event.metaKey && !event.shiftKey && !event.altKey;
}

/** The index an arrow key moves the selection to; in rows of posters Up and Down keep the column. */
export function movedIndex(index: number, key: string, count: number, perRow: number, layout: readonly LayoutRow[] | null): number {
  const clamp = (next: number) => Math.min(Math.max(next, 0), count - 1);
  if (key === "ArrowLeft") return clamp(index - 1);
  if (key === "ArrowRight") return clamp(index + 1);
  const step = key === "ArrowUp" ? -1 : 1;
  if (!layout) {
    const next = index + step * perRow;
    return next < 0 || next >= count ? index : next;
  }
  const rows = layout.filter((row) => row.kind === "items");
  const at = rows.findIndex((row) => index >= row.start && index < row.end);
  const target = rows[at + step];
  if (at < 0 || !target) return index;
  return Math.min(target.start + index - rows[at]!.start, target.end - 1);
}

/** The virtual row that holds an item. */
export function rowOfIndex(index: number, perRow: number, layout: readonly LayoutRow[] | null): number {
  if (!layout) return Math.floor(index / perRow);
  return layout.findIndex((row) => row.kind === "items" && index >= row.start && index < row.end);
}

/** Rings every link to the selected work, in whichever view draws it. */
export function currentOutline(id: number): string {
  const link = `.work-area a[href$="/works/${id}"]`;
  // Round the picture alone where a view marks one, so the name below stays clear.
  return `${link} [data-poster],${link}:not(:has([data-poster])){outline:2px solid var(--color-accent);outline-offset:2px;border-radius:11px}`;
}

/** The folder of a title from one of its files, given relative to its root: that directory, or for a grouped title the first one. */
export function titleFolder(file: string | undefined, root: string | undefined, grouped: boolean): string | undefined {
  if (!file) return undefined;
  const directory = file.split("/").slice(0, -1);
  const own = (grouped ? directory.slice(0, 1) : directory).join("/");
  return [root, own].filter(Boolean).join("/") || undefined;
}
