import { useInfiniteQuery } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";

type Credit = components["schemas"]["WorkCredit"];

/** What follows the first page of a person's or organisation's credits that their detail carried. The pages are
 *  asked for as the wall nears its end; none is asked for when the detail already held them all. */
export function useMoreCredits(subject: "people" | "organisations", id: number, firstCursor: string | undefined) {
  const pages = useInfiniteQuery({
    queryKey: ["credits", subject, id, firstCursor],
    enabled: firstCursor !== undefined,
    initialPageParam: firstCursor ?? "",
    queryFn: ({ pageParam, signal }) =>
      ok(
        subject === "people"
          ? api.GET("/people/{id}/credits", { params: { path: { id }, query: { cursor: pageParam, limit: 60 } }, signal })
          : api.GET("/organisations/{id}/credits", { params: { path: { id }, query: { cursor: pageParam, limit: 60 } }, signal }),
      ),
    getNextPageParam: (last) => last.next_cursor,
  });
  const loaded = pages.data?.pages ?? [];
  const more = (): void => {
    if (pages.hasNextPage && !pages.isFetchingNextPage && !pages.isFetchNextPageError) void pages.fetchNextPage();
  };
  return {
    credits: loaded.flatMap((page): Credit[] => page.credits),
    videos: loaded.flatMap((page): Credit[] => page.videos ?? []),
    /** More pages are yet to come: the first one's cursor not yet read, or a later one waiting. */
    hasMore: firstCursor !== undefined && (pages.data === undefined || pages.hasNextPage),
    fetchMore: more,
  };
}
