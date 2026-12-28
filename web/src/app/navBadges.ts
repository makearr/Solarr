import { useQuery } from "@tanstack/react-query";

import { isTierVisible } from "@/lib/useTier";
import { api, ok } from "@/api/client";
import { useLibraryTree } from "@/lib/resources";
import { useRunningConversions } from "@/lib/runningConversions";

import { queueQuery } from "./Queue";
import type { BadgeName, Viewer } from "./sections";

const PAGE = 100;

/** How many of each kind wait, by the Review page that lists them; from the housekeeping counters, never a live count.
 *  A check not counted yet, or not the viewer's to read, is absent. */
export function useReviewCounts(viewer: Viewer, categoryId?: string | number): { byPath: Partial<Record<string, number>>; more: boolean } {
  const library = categoryId === undefined ? undefined : Number(categoryId);
  const files = useQuery({
    queryKey: ["files-counts", categoryId ?? "all"],
    queryFn: () => ok(api.GET("/library/files-counts", { params: { query: { category_id: library } } })),
    staleTime: 30_000,
    refetchInterval: 60_000,
    retry: false,
  });
  const findings = useQuery({
    queryKey: ["findings", "summary", categoryId ?? "all"],
    queryFn: () => ok(api.GET("/library/findings/summary", { params: { query: { category_id: library } } })),
    staleTime: 30_000,
    refetchInterval: 60_000,
    retry: false,
    enabled: viewer.administrator,
  });
  const requests = useQuery({
    queryKey: ["requests", "badge"],
    queryFn: () => ok(api.GET("/requests", { params: { query: { state: "PENDING", limit: PAGE } } })),
    refetchInterval: 60_000,
    retry: false,
    enabled: viewer.administrator,
  });
  return {
    byPath: {
      "/review/unidentified": files.data?.unidentified,
      "/review/duplicates": isTierVisible(viewer.tier, "advanced") ? files.data?.duplicates : undefined,
      "/review/wrong-library": files.data?.belongs_elsewhere,
      "/review/defective": files.data?.defective,
      "/review/problems": findings.data?.total,
      "/review/requests": requests.data?.items.length,
    },
    more: requests.data?.next_cursor !== undefined,
  };
}

/** The sidebar's figures, each only when it asks the viewer to act; "" shows none. */
export function useNavBadges(viewer: Viewer): Record<BadgeName, string> {
  const queue = useQuery({ ...queueQuery(), refetchInterval: 15_000 });
  const libraries = useLibraryTree().data ?? [];
  const health = useQuery({
    queryKey: ["system-health"],
    queryFn: () => ok(api.GET("/system/health")),
    refetchInterval: 60_000,
    enabled: viewer.administrator,
  });
  const running = useRunningConversions();
  const review = useReviewCounts(viewer);
  const waiting = Object.values(review.byPath).reduce((sum: number, count) => sum + (count ?? 0), 0);
  const figure = (count: number) => (count > 0 ? count.toLocaleString() : "");
  return {
    downloads: figure(queue.data?.items.length ?? 0),
    wanted: figure(libraries.flatMap((library) => [library, ...(library.members ?? [])]).reduce((sum, library) => sum + (library.wanted ?? 0), 0)),
    review: review.more && waiting > 0 ? `${waiting.toLocaleString()}+` : figure(waiting),
    transcoding: figure(running.length),
    status: viewer.administrator ? figure(health.data?.length ?? 0) : "",
  };
}
