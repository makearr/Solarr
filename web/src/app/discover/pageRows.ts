/** How one person arranged one Discover page: the all-libraries page or one library's. */
export interface PageArrangement {
  /** Rows in the order they were left; a row not named here follows them. */
  readonly order: readonly string[];
  readonly hidden: readonly string[];
  /** Turns a library has in each round of the page of all libraries, by id; one when not named. */
  readonly weights: Readonly<Record<string, number>>;
}

export const MAX_WEIGHT = 5;

export const DEFAULT_ARRANGEMENT: PageArrangement = { order: [], hidden: [], weights: {} };

const texts = (value: unknown): string[] => (Array.isArray(value) ? [...new Set(value.filter((one): one is string => typeof one === "string"))] : []);

function weightsOf(value: unknown): Record<string, number> {
  const entries = Object.entries(typeof value === "object" && value !== null ? value : {});
  return Object.fromEntries(entries.filter((entry): entry is [string, number] => /^\d+$/.test(entry[0]) && Number.isInteger(entry[1]) && (entry[1] as number) >= 0 && (entry[1] as number) <= MAX_WEIGHT));
}

/** The weights as the recommendation requests take them; undefined when every library has one turn. */
export function weightParams(weights: PageArrangement["weights"]): string[] | undefined {
  const pairs = Object.entries(weights).filter(([, turns]) => turns !== 1).map(([library, turns]) => `${library}:${turns}`);
  return pairs.length > 0 ? pairs : undefined;
}

/** A stored arrangement with whatever is not one dropped. */
export function normaliseArrangement(stored: unknown): PageArrangement {
  const from = (stored ?? {}) as Partial<Record<keyof PageArrangement, unknown>>;
  return { order: texts(from.order), hidden: texts(from.hidden), weights: weightsOf(from.weights) };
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
