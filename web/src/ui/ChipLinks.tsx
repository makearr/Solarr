import { Link } from "@tanstack/react-router";

export interface ChipLink {
  readonly key: string;
  readonly label: string;
  readonly to: string;
  readonly active: boolean;
}

export function chipStyle(active: boolean): string {
  return `shrink-0 rounded-full border px-3 py-1 text-sm whitespace-nowrap focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent ${
    active ? "border-accent bg-active text-active-ink" : "border-border-subtle text-ink-muted hover:text-ink"
  }`;
}

/** A second choice under a tab row: which page of the tab, or which member of a library. */
export function ChipLinks({ items, label }: { items: readonly ChipLink[]; label: string }) {
  return (
    <nav aria-label={label} className="flex min-w-0 gap-1.5 overflow-x-auto py-0.5 [scrollbar-width:none]">
      {items.map((item) => (
        <Link key={item.key} to={item.to as never} aria-current={item.active ? "page" : undefined} className={chipStyle(item.active)}>
          {item.label}
        </Link>
      ))}
    </nav>
  );
}
