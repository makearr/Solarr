import { useQuery } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, type MessageKey } from "@/lib/i18n";

import { ConvertingNow } from "./ConvertingNow";
import { formatSize } from "./work/workFormat";

type Item = components["schemas"]["TranscodeItem"];

/** Settings > Transcode > Files: the last 20 converted files and the next 20 the dispatcher will start, for the list's library filter. */
export function TranscodeOverview({ categoryId }: { categoryId?: number }) {
  const overview = useQuery({
    queryKey: ["transcode-overview", categoryId ?? 0],
    queryFn: () => ok(api.GET("/transcode/overview", { params: { query: { category_id: categoryId } } })),
    refetchInterval: 30_000,
  });
  return (
    <details open className="border-b border-border-subtle px-3 py-2 text-xs">
      <summary className="cursor-pointer select-none font-medium">{t("transcode.overview.title")}</summary>
      <div className="mt-2">
        <ConvertingNow />
      </div>
      {overview.isError && <p className="py-2 text-ink-muted">{t("transcode.overview.readFailed")}</p>}
      {overview.data && (
        <div className="mt-2 grid gap-3 md:grid-cols-2">
          <Side heading={t("transcode.overview.recent")} empty={t("transcode.overview.recentEmpty")} items={overview.data.recent} finished />
          <Side heading={t("transcode.overview.upcoming")} empty={t("transcode.overview.upcomingEmpty")} items={overview.data.upcoming} />
        </div>
      )}
    </details>
  );
}

function Side({ heading, empty, items, finished }: { heading: string; empty: string; items: Item[]; finished?: boolean }) {
  return (
    <section aria-label={heading}>
      <h3 className="mb-1 text-ink-muted">{heading}</h3>
      {items.length === 0 ? (
        <p className="text-ink-muted">{empty}</p>
      ) : (
        <ol className="max-h-56 overflow-y-auto">
          {items.map((item) => (
            <li key={item.media_object_id} className="flex items-baseline justify-between gap-3 py-0.5">
              <span className="min-w-0 truncate" title={item.path}>
                {item.path}
                {item.waiting && <span className="ml-2 text-warn">{t(`transcode.waiting.${item.waiting}` as MessageKey)}</span>}
              </span>
              <span className="shrink-0 tabular-nums text-ink-muted">
                {finished ? `${formatSize(item.original_size_bytes ?? 0)} → ${formatSize(item.result_size_bytes ?? 0)}` : formatSize(item.original_size_bytes ?? 0)}
              </span>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}
