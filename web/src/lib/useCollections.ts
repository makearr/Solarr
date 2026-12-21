import { api, ok } from "@/api/client";
import { useAllPages } from "@/lib/pages";

/** A library's collections; every reader shares one cache entry, so they are all read the same way. */
export function useFranchises(categoryId: string) {
  const { pages, isLoading } = useAllPages(
    ["franchises", categoryId],
    (cursor) => ok(api.GET("/franchises", { params: { query: { category_id: Number(categoryId), cursor, limit: 200 } } })),
    categoryId !== "",
  );
  return { franchises: pages?.flatMap((page) => page.franchises), isLoading };
}

/** A library's crossover events, and the suggestions the first page carries. */
export function useCrossovers(categoryId: string) {
  const { pages, isLoading } = useAllPages(["crossovers", categoryId], (cursor) =>
    ok(api.GET("/crossovers", { params: { query: { category_id: Number(categoryId), cursor, limit: 200 } } })),
  );
  return { events: pages?.flatMap((page) => page.events), suggestions: pages?.[0]?.suggestions ?? [], isLoading };
}
