import { useEffect } from "react";
import { useInfiniteQuery, type InfiniteData, type QueryKey } from "@tanstack/react-query";

interface Page {
  next_cursor?: string;
}

/** Every page of a list, for a caller that needs the whole answer (a lookup). */
export async function allPages<P extends Page>(fetch: (cursor: string | undefined) => Promise<P>): Promise<P[]> {
  const pages = [await fetch(undefined)];
  for (let cursor = pages[0]!.next_cursor; cursor; cursor = pages[pages.length - 1]!.next_cursor) pages.push(await fetch(cursor));
  return pages;
}

/** A paged list read to its end: the first page shows at once, the rest follow one by one, so a filter or sort on the screen sees every row. */
export function useAllPages<P extends Page>(
  queryKey: QueryKey,
  fetch: (cursor: string | undefined) => Promise<P>,
  enabled = true,
  options: { refetchOnMount?: "always"; refetchInterval?: (first: NoInfer<P> | undefined) => number | false } = {},
) {
  const { refetchInterval } = options;
  const query = useInfiniteQuery<P, Error, InfiniteData<P, string>, QueryKey, string>({
    queryKey,
    refetchOnMount: options.refetchOnMount,
    refetchInterval: (current) => refetchInterval?.(current.state.data?.pages[0]) ?? false,
    enabled,
    initialPageParam: "",
    queryFn: ({ pageParam }) => fetch(pageParam || undefined),
    getNextPageParam: (page) => page.next_cursor,
  });
  const { hasNextPage, isFetching, isError, fetchNextPage } = query;
  useEffect(() => {
    if (hasNextPage && !isFetching && !isError) void fetchNextPage();
  }, [hasNextPage, isFetching, isError, fetchNextPage]);
  return { pages: query.data?.pages, isLoading: query.isLoading, isError: query.isError };
}
