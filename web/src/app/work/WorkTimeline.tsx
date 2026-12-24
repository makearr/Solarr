import { useRef } from "react";

import { useInfiniteQuery } from "@tanstack/react-query";
import { useVirtualizer } from "@tanstack/react-virtual";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, tOr } from "@/lib/i18n";
import { EmptyState } from "@/ui/EmptyState";
import { ReadFailed } from "@/ui/Failed";

import { ruleLabel } from "./WantedCauses";

type Event = components["schemas"]["TimelineEvent"];

const ROW_HEIGHT = 46;

const words = (code: string) => code.replace(/_/g, " ").toLowerCase();

/** One event as a sentence and, below it, the release or message it is about. */
export function describeEvent(event: Event): { what: string; about: string } {
  const code = event.code ?? "";
  const detail = event.detail ?? "";
  const rules = detail.split(",").filter(Boolean).map(ruleLabel).join(", ");
  switch (event.kind) {
    case "search": {
      const what = tOr(`timeline.search.${code}`, words(code));
      return { what: event.releases ? t("timeline.searchJudged", { what, count: event.releases }) : what, about: rules };
    }
    case "release": {
      const what = tOr(`timeline.release.${code}`, words(code));
      return { what: rules ? `${what}: ${rules}` : what, about: event.title ?? "" };
    }
    case "download":
      return { what: t("timeline.download", { state: words(code) }), about: [event.title, detail].filter(Boolean).join(" - ") };
    case "history":
      return { what: tOr(`timeline.history.${code}`, words(code)), about: [event.title, detail].filter(Boolean).join(" - ") };
    case "import_check":
      return { what: t("timeline.importCheck", { outcome: words(code) }), about: words(detail) };
    case "blocked":
      return { what: t("timeline.blocked", { reason: tOr(`timeline.reason.${detail || code}`, words(detail || code)) }), about: event.title ?? "" };
    case "request":
      return { what: t("timeline.request", { state: words(code) }), about: "" };
    default:
      return { what: t("timeline.added"), about: "" };
  }
}

/** Everything recorded about a work, newest first: searches, what was refused and why, downloads and import checks. */
export function WorkTimeline({ workId }: { workId: number }) {
  const scrollRef = useRef<HTMLDivElement>(null);
  const list = useInfiniteQuery({
    queryKey: ["timeline", workId],
    initialPageParam: "",
    queryFn: ({ pageParam }) => ok(api.GET("/works/{id}/timeline", { params: { path: { id: workId }, query: { cursor: pageParam || undefined, limit: 100 } } })),
    getNextPageParam: (page) => page.next_cursor,
  });
  const rows: Event[] = list.data?.pages.flatMap((page) => page.items) ?? [];
  const virtualizer = useVirtualizer({ count: rows.length, getScrollElement: () => scrollRef.current, estimateSize: () => ROW_HEIGHT, overscan: 8 });
  if (list.isLoading) return <p className="text-xs text-ink-muted">{t("work.loading")}</p>;
  if (list.isError) return <ReadFailed error={list.error} />;
  if (rows.length === 0) return <EmptyState title={t("timeline.empty")} />;
  return (
    <div ref={scrollRef} className="h-[min(65vh,44rem)] overflow-y-auto rounded-md border border-border-subtle">
      <div className="relative" style={{ height: virtualizer.getTotalSize() }}>
        {virtualizer.getVirtualItems().map((item) => {
          const row = rows[item.index];
          if (!row) return null;
          if (item.index >= rows.length - 3 && list.hasNextPage && !list.isFetchingNextPage && !list.isFetchNextPageError) void list.fetchNextPage();
          const { what, about } = describeEvent(row);
          return (
            <div key={item.key} className="absolute inset-x-0 flex items-center gap-3 border-b border-border-subtle px-3 text-sm" style={{ height: item.size, transform: `translateY(${item.start}px)` }}>
              <time className="w-40 shrink-0 font-mono text-xs text-ink-muted" dateTime={new Date(row.at * 1000).toISOString()}>
                {new Date(row.at * 1000).toLocaleString(undefined, { hour12: false })}
              </time>
              <span className="min-w-0 flex-1">
                <span className="block truncate" title={what}>{what}</span>
                {about && <span className="block truncate text-xs text-ink-muted" title={about}>{about}</span>}
              </span>
            </div>
          );
        })}
      </div>
    </div>
  );
}
