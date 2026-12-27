export const focusRing = "focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-accent";

export function rowStyle(active: boolean, rail = false): string {
  return `flex min-w-0 items-center gap-2.5 rounded-md px-2 py-1.5 text-sm ${focusRing} ${rail ? "justify-center" : "w-full"} ${
    active ? "bg-active text-active-ink" : "text-ink-muted hover:bg-raised hover:text-ink"
  }`;
}
