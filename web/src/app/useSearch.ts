import { useQueries, useQuery } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { useLibraries } from "@/lib/resources";
import { useMediaTypes, type MediaTypeInfo } from "@/lib/useMediaTypes";

import { useDebouncedValue } from "./useDebouncedValue";

type Library = components["schemas"]["Library"];
export type AddCandidate = components["schemas"]["AddCandidate"];

const NEW_PER_KIND = 5;
// Mirrors library.ErrQueryTooShort's floor, so one character never fires a request the server would reject.
export const MINIMUM_QUERY_LENGTH = 2;
const DEBOUNCE_MS = 250;

/** A media type something can be added to, with the library a find of that type goes to. */
export interface AddTarget {
  readonly info: MediaTypeInfo;
  readonly library: Library;
}

export interface NewResults extends AddTarget {
  readonly loading: boolean;
  readonly failed: boolean;
  readonly results: readonly AddCandidate[];
}

/** One library per media type: the narrowed one, else the first the person may add to. */
export function addTargets(libraries: readonly Library[], types: readonly MediaTypeInfo[], libraryId: number | undefined): AddTarget[] {
  const narrowed = libraries.find((library) => library.id === libraryId);
  const targets: AddTarget[] = [];
  for (const info of types) {
    if (info.add_kinds.length === 0 || (narrowed && narrowed.media_type !== info.key)) continue;
    const library = narrowed ?? libraries.find((entry) => entry.media_type === info.key && entry.permission !== "read");
    if (library && library.permission !== "read") targets.push({ info, library });
  }
  return targets;
}

/** One from each list in turn, so the first few of a type show every kind it has. */
function alternate<T>(lists: readonly (readonly T[])[]): T[] {
  const longest = Math.max(0, ...lists.map((list) => list.length));
  return Array.from({ length: longest }, (_, index) => lists.flatMap((list) => list.slice(index, index + 1))).flat();
}

/** The library's own works and people, and what could be added, each type answering on its own (ADR-56's global half). */
export function useSearch(input: string, { mediaType, libraryId, enabled = true }: { mediaType?: string; libraryId?: number; enabled?: boolean } = {}) {
  const query = useDebouncedValue(input.trimStart(), DEBOUNCE_MS);
  const searchable = enabled && query.trim().length >= MINIMUM_QUERY_LENGTH;

  const works = useQuery({
    queryKey: ["search", query],
    queryFn: ({ signal }) => ok(api.GET("/search", { signal, params: { query: { q: query, limit: 20 } } })),
    enabled: searchable,
    staleTime: 30_000,
  });
  // Artists too, not only album titles (found 2026-09-30).
  const people = useQuery({
    queryKey: ["search-artists", query],
    queryFn: async ({ signal }) => (await ok(api.GET("/people", { signal, params: { query: { q: query, limit: 5 } } }))).items,
    enabled: searchable,
    staleTime: 30_000,
  });

  const libraries = useLibraries().data ?? [];
  const types = useMediaTypes();
  const targets = addTargets(libraries, types, libraryId);
  const asked = targets.filter((target) => mediaType === undefined || target.info.key === mediaType);
  const lookups = useQueries({
    queries: asked.map(({ info, library }) => ({
      queryKey: ["search-new", library.id, query],
      queryFn: async ({ signal }: { signal: AbortSignal }) => {
        const settled = await Promise.allSettled(
          info.add_kinds.map((kind) => ok(api.GET("/works/lookup", { signal, params: { query: { category_id: library.id, q: query, kind: kind.key, limit: NEW_PER_KIND } } }))),
        );
        // One kind failing must not hide what the other found; only a type that answered nothing is retried.
        const answered = settled.filter((outcome) => outcome.status === "fulfilled");
        if (answered.length === 0) throw (settled[0] as PromiseRejectedResult).reason;
        // What the library already has is listed with it, not offered again (found 2026-09-30).
        return { partial: answered.length < settled.length, found: alternate(answered.map((outcome) => outcome.value.filter((result) => result.library_id == null))) };
      },
      enabled: searchable,
      staleTime: 60_000,
    })),
  });
  const fresh: NewResults[] = asked.map((target, index) => ({
    ...target,
    loading: searchable && lookups[index]!.isLoading,
    failed: lookups[index]!.isError || (lookups[index]!.data?.partial ?? false),
    results: lookups[index]!.data?.found ?? [],
  }));

  return { query, searchable, works, people, targets, fresh };
}
