import { useCallback, useEffect } from "react";

import { Link } from "@tanstack/react-router";
import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { useLibraries } from "@/lib/resources";
import { PageMessage } from "@/ui/Message";

import { CandidateList, type SendRequest } from "../CandidateList";
import { VirtualWall } from "../VirtualWall";

type Item = components["schemas"]["NearMiss"];

/** The wanted items whose releases were all refused, each with the best of them and why, sendable all the same. */
export function NearMisses({ categoryId, whole }: { categoryId?: string; whole?: boolean }) {
  const pages = useInfiniteQuery({
    queryKey: ["wanted", "near", categoryId ?? "all", whole],
    initialPageParam: "",
    queryFn: ({ pageParam }) => ok(api.GET("/wanted/near-misses", {
      params: { query: { category_id: categoryId ? Number(categoryId) : undefined, whole_library: whole || undefined, ...(pageParam ? { cursor: pageParam } : {}) } },
    })),
    getNextPageParam: (last) => last.next_cursor || undefined,
  });
  const libraries = useLibraries();
  const items = (pages.data?.pages ?? []).flatMap((page) => page.items);
  const { hasNextPage, isFetching, isError, fetchNextPage } = pages;
  const more = useCallback(() => {
    if (hasNextPage && !isFetching && !isError) void fetchNextPage();
  }, [hasNextPage, isFetching, isError, fetchNextPage]);
  // A page whose items all lost their decisions shows nothing to scroll to.
  useEffect(() => {
    if (items.length === 0) more();
  }, [items.length, more]);

  if (pages.isLoading) return <PageMessage>{t("mediaServers.loading")}</PageMessage>;
  if (pages.isError) return <PageMessage>{t("workWanted.wantedItemsCouldNot")}</PageMessage>;
  if (items.length === 0 && !hasNextPage) return <PageMessage>{t("nearMisses.empty")}</PageMessage>;
  return (
    <div className="min-h-0 flex-1 p-4">
      <VirtualWall
        items={items}
        itemKey={(item) => `${item.category_id}.${item.work_id}.${item.group ?? ""}`}
        estimate={240}
        maxHeight="calc(100dvh - 14rem)"
        onNearEnd={more}
        render={(item) => <NearMiss item={item} library={libraries.data?.find((entry) => entry.id === item.category_id)?.name} />}
      />
    </div>
  );
}

function NearMiss({ item, library }: { item: Item; library?: string }) {
  const queryClient = useQueryClient();
  const send = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async ({ decisionId, parts, anyway }: SendRequest) => {
      await ok(api.POST("/works/{id}/candidates/{decisionId}/send", {
        params: { path: { id: item.work_id, decisionId }, query: item.group ? { group: item.group } : {} },
        body: parts || anyway ? { parts, anyway } : undefined,
      }));
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["wanted"] });
      void queryClient.invalidateQueries({ queryKey: ["work", item.work_id] });
    },
  });
  return (
    <article className="flex flex-col gap-2">
      <h3 className="text-sm font-medium">
        <Link to="/works/$id" params={{ id: String(item.work_id) }} className="hover:underline">
          {[item.artist, item.title, item.group].filter(Boolean).join(" \u00b7 ")}
        </Link>
        <span className="ml-2 text-xs font-normal text-ink-muted">
          {[library, new Date(item.searched_at).toLocaleString()].filter(Boolean).join(" \u00b7 ")}
        </span>
      </h3>
      <CandidateList
        decisions={item.releases}
        loading={false}
        partial
        onSend={(decisionId, parts, anyway) => send.mutate({ decisionId, parts, anyway })}
        sendPendingId={send.isPending ? send.variables.decisionId : undefined}
        sendError={send.isError ? send.variables.decisionId : undefined}
        sendErrorDetail={send.isError ? (send.error as { detail?: string }).detail : undefined}
      />
      {send.isSuccess && <p className="text-xs text-ok">{t("grab.sent")}.</p>}
    </article>
  );
}
