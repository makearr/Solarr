import { api, ok } from "@/api/client";
import { useAllPages } from "@/lib/pages";

/** A category's collections, or with wholeLibrary every member's; every reader of one shares a cache entry. */
export function useFranchises(categoryId: string, wholeLibrary = false) {
  const { pages, isLoading } = useAllPages(
    wholeLibrary ? ["franchises", categoryId, "library"] : ["franchises", categoryId],
    (cursor) => ok(api.GET("/franchises", { params: { query: { category_id: Number(categoryId), whole_library: wholeLibrary || undefined, cursor, limit: 200 } } })),
    categoryId !== "",
  );
  return { franchises: pages?.flatMap((page) => page.franchises), isLoading };
}

/** A library's crossover events, and the suggestions the first page carries. */
export function useCrossovers(categoryId: string, wholeLibrary = false) {
  const { pages, isLoading } = useAllPages(wholeLibrary ? ["crossovers", categoryId, "library"] : ["crossovers", categoryId], (cursor) =>
    ok(api.GET("/crossovers", { params: { query: { category_id: Number(categoryId), whole_library: wholeLibrary || undefined, cursor, limit: 200 } } })),
  );
  return { events: pages?.flatMap((page) => page.events), suggestions: pages?.[0]?.suggestions ?? [], isLoading };
}
