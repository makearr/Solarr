/** How one person arranged one Discover page: the all-libraries page or one library's. */
export interface PageArrangement {
  /** Rows in the order they were left; a row not named here follows them. */
  readonly order: readonly string[];
  readonly hidden: readonly string[];
}

export const DEFAULT_ARRANGEMENT: PageArrangement = { order: [], hidden: [] };

const texts = (value: unknown): string[] => (Array.isArray(value) ? [...new Set(value.filter((one): one is string => typeof one === "string"))] : []);

/** A stored arrangement with whatever is not one dropped. */
export function normaliseArrangement(stored: unknown): PageArrangement {
  const from = (stored ?? {}) as Partial<Record<keyof PageArrangement, unknown>>;
  return { order: texts(from.order), hidden: texts(from.hidden) };
}

/** Which of the rows a page can have are shown, in order, and which were taken off it. A row new to the page shows. */
export function arrangedRows(available: readonly string[], arrangement: PageArrangement): { shown: string[]; hidden: string[] } {
  const hidden = available.filter((row) => arrangement.hidden.includes(row));
  const kept = arrangement.order.filter((row) => available.includes(row) && !hidden.includes(row));
  return { shown: [...kept, ...available.filter((row) => !kept.includes(row) && !hidden.includes(row))], hidden };
}

// Rows this page cannot offer just now keep their place in what is stored, so they come back where they were.
const absent = (from: readonly string[], shown: readonly string[]) => from.filter((row) => !shown.includes(row));

export const reordered = (arrangement: PageArrangement, shown: readonly string[]): PageArrangement => ({ ...arrangement, order: [...shown, ...absent(arrangement.order, shown)] });

export const withoutRow = (arrangement: PageArrangement, row: string): PageArrangement => ({
  ...arrangement,
  order: arrangement.order.filter((one) => one !== row),
  hidden: [...arrangement.hidden.filter((one) => one !== row), row],
});

export const withRow = (arrangement: PageArrangement, row: string, shown: readonly string[]): PageArrangement =>
  reordered({ ...arrangement, hidden: arrangement.hidden.filter((one) => one !== row) }, [...shown.filter((one) => one !== row), row]);
