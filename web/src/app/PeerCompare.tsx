import { useRef, useState } from "react";
import { useInfiniteQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useVirtualizer } from "@tanstack/react-virtual";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { inputStyle } from "@/ui/form";

type Title = components["schemas"]["PeerComparedTitle"];
type Page = components["schemas"]["PeerComparePage"];
type Side = "all" | "here" | "there" | "both";

const ROW_HEIGHT = 32;
const SIDES: readonly Side[] = ["all", "here", "there", "both"];

/** Where the next page starts: after the last title of this one, or nowhere. */
export function compareAfter(page: Page): { title: string; id: number } | undefined {
  const last = page.titles.at(-1);
  return page.more && last ? { title: last.sort_title, id: last.work_id } : undefined;
}

/** The one word for who has files of a title. */
export function sideOf(title: Pick<Title, "here" | "there">): Exclude<Side, "all"> {
  if (title.here && title.there) return "both";
  return title.here ? "here" : "there";
}

/** A linked library's titles by where their files are: here, at the paired instance, or both. */
export function PeerCompare({ peerId, categoryId }: { peerId: number; categoryId: number }) {
  const [open, setOpen] = useState(false);
  const [side, setSide] = useState<Side>("all");
  return (
    <div className="flex w-full flex-col gap-1 text-xs">
      <div className="flex flex-wrap items-center gap-2">
        <Button aria-expanded={open} onClick={() => setOpen(!open)}>{t("instances.compare.show")}</Button>
        {open && (
          <select className={inputStyle} value={side} aria-label={t("instances.compare.filter")} onChange={(event) => setSide(event.target.value as Side)}>
            {SIDES.map((one) => <option key={one} value={one}>{t(`instances.compare.${one}`)}</option>)}
          </select>
        )}
      </div>
      {open && <Titles key={side} peerId={peerId} categoryId={categoryId} side={side} />}
    </div>
  );
}

function Titles({ peerId, categoryId, side }: { peerId: number; categoryId: number; side: Side }) {
  const list = useInfiniteQuery({
    queryKey: ["peers", peerId, "compare", categoryId, side],
    initialPageParam: undefined as { title: string; id: number } | undefined,
    queryFn: ({ pageParam }) => ok(api.GET("/peers/{id}/compare", {
      params: { path: { id: peerId }, query: { category_id: categoryId, side, after_title: pageParam?.title, after_id: pageParam?.id } },
    })),
    getNextPageParam: compareAfter,
  });
  const titles = list.data?.pages.flatMap((page) => page.titles) ?? [];
  const scrollRef = useRef<HTMLDivElement>(null);
  const virtualizer = useVirtualizer({ count: titles.length, getScrollElement: () => scrollRef.current, estimateSize: () => ROW_HEIGHT, overscan: 8 });
  if (list.isError) return <p className="text-danger">{t("instances.compare.couldNotRead")}</p>;
  if (list.data && titles.length === 0) return <p className="text-ink-muted">{t("instances.compare.none")}</p>;
  return (
    <div ref={scrollRef} className="max-h-64 overflow-auto rounded-md border border-border-subtle">
      <ul className="relative" style={{ height: virtualizer.getTotalSize() }}>
        {virtualizer.getVirtualItems().map((item) => {
          const title = titles[item.index];
          if (!title) return null;
          if (item.index === titles.length - 3 && list.hasNextPage && !list.isFetchingNextPage) queueMicrotask(() => void list.fetchNextPage());
          return (
            <li key={title.work_id} className="absolute inset-x-0 flex items-center gap-2 px-2" style={{ height: item.size, transform: `translateY(${item.start}px)` }}>
              <Link to="/works/$id" params={{ id: String(title.work_id) }} className="truncate hover:text-accent hover:underline">
                {title.year > 0 ? `${title.title} (${title.year})` : title.title}
              </Link>
              <span className="ml-auto shrink-0 text-ink-muted">{t(`instances.compare.${sideOf(title)}`)}</span>
            </li>
          );
        })}
      </ul>
    </div>
  );
}
