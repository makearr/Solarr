// How a library list looks, per person: the built-in values, what was saved for every library, and one library's own.

export type PosterSize = "small" | "medium" | "large";
export type LookView = "poster" | "overview" | "list";

export interface ListLook {
  size: PosterSize;
  showTitle: boolean;
  showMonitored: boolean;
  showAvailability: boolean;
  showSearch: boolean;
  /** "app" follows the density chosen under Settings. */
  density: "app" | "comfortable" | "compact";
  /** What a click on a title does: open it, or show its overview beside the list. */
  click: "item" | "overview";
  /** "last" opens the list as it was left. */
  view: LookView | "last";
  /** "" opens the list in the order it was left in. */
  sort: string;
  direction: "asc" | "desc";
  /** The table columns switched off; absent keeps what the list remembered before. */
  hidden?: string[];
}

export const DEFAULT_LOOK: ListLook = {
  size: "medium", showTitle: true, showMonitored: true, showAvailability: true, showSearch: false,
  density: "app", click: "item", view: "last", sort: "", direction: "asc",
};

/** One kind of list's saved looks: the one for every library, and single libraries' own. Only what differs is kept. */
export interface StoredLooks {
  all?: Partial<ListLook>;
  libraries?: Record<string, Partial<ListLook>>;
}

export interface LookScope {
  /** Which list: titles, people, a level. */
  kind: string;
  /** Which library. */
  id: string;
}

/** The look a list has now; `legacy` is what the released preferences said, below anything saved here. */
export function lookOf(stored: StoredLooks | null | undefined, id: string, legacy: Partial<ListLook> = {}): ListLook {
  return { ...DEFAULT_LOOK, ...legacy, ...stored?.all, ...stored?.libraries?.[id] };
}

/** What `look` says that `below` does not; a preference holds little, so nothing else is kept. */
function differing(look: ListLook, below: ListLook): Partial<ListLook> {
  return Object.fromEntries(Object.entries(look).filter(([key, value]) => JSON.stringify(value) !== JSON.stringify(below[key as keyof ListLook])));
}

/** The saved looks with this library's set, or with every library's set and no library's own kept. */
export function withLook(stored: StoredLooks | null | undefined, id: string, look: ListLook, everywhere: boolean, legacy: Partial<ListLook> = {}): StoredLooks {
  const base = { ...DEFAULT_LOOK, ...legacy };
  if (everywhere) return { all: differing(look, base) };
  return { all: stored?.all, libraries: { ...stored?.libraries, [id]: differing(look, { ...base, ...stored?.all }) } };
}

/** The order a list is in: the address's, else the default chosen for it, else the list's own. */
export function orderOf(
  query: { sort: string | null; direction: "asc" | "desc" },
  look: ListLook,
  offered: readonly string[],
  own: { sort: string; direction: "asc" | "desc" },
): { sort: string; direction: "asc" | "desc" } {
  if (query.sort !== null) return { sort: query.sort, direction: query.direction };
  if (offered.includes(look.sort)) return { sort: look.sort, direction: look.direction };
  return own;
}
