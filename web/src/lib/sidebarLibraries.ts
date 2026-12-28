import { usePreference } from "./usePreference";

/** The libraries a person keeps in the sidebar, in their order, and the ones they put under More. A library in neither
 *  list is new since they chose, and is pinned. */
export interface SidebarPins {
  readonly pinned: readonly number[];
  readonly unpinned: readonly number[];
}

/** The libraries split as the sidebar shows them. The current one is shown even when it is not pinned. */
export function arrangeLibraries<T extends { id: number }>(all: readonly T[], pins: SidebarPins | null, current?: number): { shown: T[]; more: T[] } {
  if (!pins) return { shown: [...all], more: [] };
  const byId = new Map(all.map((library) => [library.id, library]));
  const chosen = pins.pinned.flatMap((id) => byId.get(id) ?? []);
  const added = all.filter((library) => !pins.pinned.includes(library.id) && !pins.unpinned.includes(library.id));
  const rest = all.filter((library) => pins.unpinned.includes(library.id) && !pins.pinned.includes(library.id));
  return {
    shown: [...chosen, ...added, ...rest.filter((library) => library.id === current)],
    more: rest.filter((library) => library.id !== current),
  };
}

export function useSidebarPins(): [SidebarPins | null, (value: SidebarPins) => void] {
  const [stored, set] = usePreference<SidebarPins | null>("ui.sidebar_libraries", null);
  return [stored && Array.isArray(stored.pinned) && Array.isArray(stored.unpinned) ? stored : null, set];
}

/** The order with one library moved to a place. */
export function moveTo(order: readonly number[], id: number, to: number): number[] {
  const rest = order.filter((other) => other !== id);
  return [...rest.slice(0, to), id, ...rest.slice(to)];
}
