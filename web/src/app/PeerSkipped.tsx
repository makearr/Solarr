import { useRef, useState } from "react";
import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { useVirtualizer } from "@tanstack/react-virtual";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";

type Title = components["schemas"]["PeerSkippedTitle"];
type Page = components["schemas"]["PeerSkippedPage"];

const ROW_HEIGHT = 32;

/** Where the next page starts: after the last title of this one, or nowhere. */
export function nextAfter(page: Page): { title: string; id: number } | undefined {
  const last = page.titles.at(-1);
  return page.more && last ? { title: last.title, id: last.peer_work_id } : undefined;
}

/** What one linked pair has on the way and what it passes over, with why. */
export function PeerSkipped({ peerId, categoryId }: { peerId: number; categoryId: number }) {
  const [open, setOpen] = useState(false);
  const queryClient = useQueryClient();
  const key = ["peers", peerId, "skipped", categoryId];
  const list = useInfiniteQuery({
    queryKey: key,
    initialPageParam: undefined as { title: string; id: number } | undefined,
    queryFn: ({ pageParam }) => ok(api.GET("/peers/{id}/skipped", {
      params: { path: { id: peerId }, query: { category_id: categoryId, after_title: pageParam?.title, after_id: pageParam?.id } },
    })),
    getNextPageParam: nextAfter,
  });
  const again = useMutation({
    mutationFn: (peerWorkId: number) =>
      ok(api.POST("/peers/{id}/skipped", { params: { path: { id: peerId } }, body: { category_id: categoryId, peer_work_id: peerWorkId } })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: key }),
  });
  const first = list.data?.pages[0];
  if (!first) return list.isError ? <p className="w-full text-xs text-danger">{t("instances.skipped.couldNotRead")}</p> : null;
  const skipped = first.declined + first.ambiguous + first.no_ids + first.failed;
  const titles = list.data?.pages.flatMap((page) => page.titles) ?? [];
  return (
    <div className="flex w-full flex-col gap-1 text-xs">
      <div className="flex flex-wrap items-center gap-2 text-ink-muted">
        {first.files_pending > 0 && <span>{t("instances.migrate.pending", { count: first.files_pending })}</span>}
        {skipped > 0 && (
          <Button aria-expanded={open} onClick={() => setOpen(!open)}>{t("instances.skipped.show", { count: skipped })}</Button>
        )}
      </div>
      {open && skipped > 0 && (
        <>
          <p className="text-ink-muted">
            {t("instances.sync.skipped", { declined: first.declined, ambiguous: first.ambiguous, noIds: first.no_ids, failed: first.failed })}
          </p>
          <Titles
            titles={titles} busy={again.isPending} onAgain={(id) => again.mutate(id)}
            onEnd={() => { if (list.hasNextPage && !list.isFetchingNextPage) void list.fetchNextPage(); }}
          />
        </>
      )}
      {again.isError && <p className="text-danger">{t("common.saveFailed")}</p>}
    </div>
  );
}

function Titles({ titles, busy, onAgain, onEnd }: { titles: Title[]; busy: boolean; onAgain: (peerWorkId: number) => void; onEnd: () => void }) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const virtualizer = useVirtualizer({ count: titles.length, getScrollElement: () => scrollRef.current, estimateSize: () => ROW_HEIGHT, overscan: 8 });
  return (
    <div ref={scrollRef} className="max-h-64 overflow-auto rounded-md border border-border-subtle">
      <ul className="relative" style={{ height: virtualizer.getTotalSize() }}>
        {virtualizer.getVirtualItems().map((item) => {
          const title = titles[item.index];
          if (!title) return null;
          if (item.index === titles.length - 3) queueMicrotask(onEnd);
          return (
            <li key={title.peer_work_id} className="absolute inset-x-0 flex items-center gap-2 px-2" style={{ height: item.size, transform: `translateY(${item.start}px)` }}>
              <span className="truncate">{title.year > 0 ? `${title.title} (${title.year})` : title.title}</span>
              <span className="shrink-0 text-ink-muted">{t(`instances.skipped.${title.reason}`)}</span>
              {title.reason === "declined" && (
                <span className="ml-auto shrink-0">
                  {title.asked
                    ? <span className="text-ink-muted">{t("instances.skipped.asked")}</span>
                    : <Button disabled={busy} onClick={() => onAgain(title.peer_work_id)}>{t("instances.skipped.again")}</Button>}
                </span>
              )}
            </li>
          );
        })}
      </ul>
    </div>
  );
}
