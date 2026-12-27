import { Link } from "@tanstack/react-router";

/** A tab strip scrolls sideways on a narrow screen and never wraps. */
export const tabStripStyle =
  "flex items-end gap-x-1 overflow-x-auto overflow-y-hidden border-b border-border-subtle text-sm [scrollbar-width:none]";

export function tabStyle(active: boolean): string {
  return `-mb-px flex shrink-0 items-center gap-1.5 rounded-t-md border-b-2 px-3 py-2 whitespace-nowrap focus-visible:outline-2
          focus-visible:-outline-offset-2 focus-visible:outline-accent ${
            active ? "border-accent font-semibold text-accent" : "border-transparent text-ink-muted hover:text-ink"
          }`;
}

/** One tab of a TabRow: where it goes, whether it is the current one, and an optional count. */
export interface TabRowItem {
  readonly key: string;
  readonly label: string;
  readonly to: string;
  readonly search?: Readonly<Record<string, string | number>>;
  readonly active: boolean;
  readonly badge?: number;
}

/** The one tab row every section and library page uses (a section's pages side by side above the page). */
export function TabRow({ items, label, lead, sticky = false }: {
  items: readonly TabRowItem[];
  label: string;
  /** A small name before the first tab, such as the library the row belongs to. */
  lead?: string;
  sticky?: boolean;
}) {
  return (
    <nav
      aria-label={label}
      className={`${sticky ? "sticky top-0 z-10" : ""} ${tabStripStyle} bg-canvas px-5 pt-1`}
    >
      {lead && <span className="mr-2 shrink-0 pb-2 text-xs text-ink-muted">{lead}</span>}
      {items.map((item) => (
        <Link
          key={item.key}
          to={item.to}
          search={item.search}
          aria-current={item.active ? "page" : undefined}
          className={tabStyle(item.active)}
        >
          {item.label}
          {item.badge != null && item.badge > 0 && (
            <span className="rounded-full bg-accent/15 px-1.5 text-[0.6875rem] font-semibold tabular-nums text-accent">
              {item.badge.toLocaleString()}
            </span>
          )}
        </Link>
      ))}
    </nav>
  );
}
