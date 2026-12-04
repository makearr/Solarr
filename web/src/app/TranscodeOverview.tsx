import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, type MessageKey } from "@/lib/i18n";
import { lastErrorText } from "@/lib/transcodeReason";
import { Button } from "@/ui/Button";

import { formatSize } from "./work/workFormat";

type Item = components["schemas"]["TranscodeItem"];

function useOverview() {
  return useQuery({
    queryKey: ["transcode-overview", 0],
    queryFn: () => ok(api.GET("/transcode/overview", { params: {} })),
    refetchInterval: 30_000,
  });
}

/** Transcode > Queue: the next 20 files the dispatcher will start, with what holds each one back. */
export function TranscodeQueue() {
  const overview = useOverview();
  if (overview.isError) return <p className="text-sm text-ink-muted">{t("transcode.overview.readFailed")}</p>;
  const items = overview.data?.upcoming ?? [];
  if (overview.data && items.length === 0) return <p className="text-sm text-ink-muted">{t("transcode.overview.upcomingEmpty")}</p>;
  return (
    <section aria-label={t("transcode.overview.upcoming")}>
      <h2 className="mb-2 text-sm font-medium">{t("transcode.overview.upcoming")}</h2>
      <ol className="divide-y divide-border-subtle rounded-lg border border-border-subtle bg-surface text-sm">
        {items.map((item) => (
          <li key={item.media_object_id} className="flex items-baseline justify-between gap-3 px-3 py-1.5">
            <span className="min-w-0 truncate" title={item.path}>
              {item.path}
              {item.waiting && <span className="ml-2 text-warn">{t(`transcode.waiting.${item.waiting}` as MessageKey)}</span>}
            </span>
            <span className="shrink-0 tabular-nums text-ink-muted">{formatSize(item.original_size_bytes ?? 0)}</span>
          </li>
        ))}
      </ol>
    </section>
  );
}

const seconds = (value: number | undefined) => {
  if (!value) return "-";
  const minutes = Math.floor(value / 60);
  return minutes > 0 ? `${minutes} min ${value % 60} s` : `${value} s`;
};

/** Transcode > History: what was converted lately (ratio, engine, time) and what failed, with a retry. */
export function TranscodeHistory() {
  const queryClient = useQueryClient();
  const overview = useOverview();
  const failed = useQuery({
    queryKey: ["transcode-files", "failed"],
    queryFn: () => ok(api.GET("/transcode/items", { params: { query: { state: "failed", limit: 50 } } })),
    refetchInterval: 30_000,
  });
  const retry = useMutation({
    mutationFn: (item: Item) => ok(api.POST("/transcode/items/retry", { body: { ids: [item.media_object_id] } })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["transcode-files"] });
      void queryClient.invalidateQueries({ queryKey: ["transcode-summary"] });
    },
  });
  const recent = overview.data?.recent ?? [];
  return (
    <div className="flex flex-col gap-6">
      <section aria-label={t("transcode.overview.recent")}>
        <h2 className="mb-2 text-sm font-medium">{t("transcode.overview.recent")}</h2>
        {recent.length === 0 ? (
          <p className="text-sm text-ink-muted">{t("transcode.overview.recentEmpty")}</p>
        ) : (
          <table className="w-full text-sm">
            <thead>
              <tr className="text-left text-xs text-ink-muted">
                <th className="py-1 font-normal">{t("transcode.files.file")}</th>
                <th className="px-2 py-1 text-right font-normal">{t("transcode.history.ratio")}</th>
                <th className="px-2 py-1 font-normal">{t("transcode.history.engine")}</th>
                <th className="px-2 py-1 text-right font-normal">{t("transcode.history.duration")}</th>
              </tr>
            </thead>
            <tbody>
              {recent.map((item) => (
                <tr key={item.media_object_id} className="border-t border-border-subtle">
                  <td className="max-w-0 truncate py-1.5" title={item.path}>
                    {item.path}
                  </td>
                  <td className="whitespace-nowrap px-2 text-right tabular-nums" title={`${formatSize(item.original_size_bytes ?? 0)} → ${formatSize(item.result_size_bytes ?? 0)}`}>
                    {item.result_ratio_pct != null ? `${item.result_ratio_pct}%` : "-"}
                  </td>
                  <td className="px-2">{item.engine ?? "-"}</td>
                  <td className="whitespace-nowrap px-2 text-right tabular-nums">{seconds(item.encode_seconds)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>
      <section aria-label={t("transcode.history.failed")}>
        <h2 className="mb-2 text-sm font-medium">{t("transcode.history.failed")}</h2>
        {(failed.data?.items.length ?? 0) === 0 ? (
          <p className="text-sm text-ink-muted">{t("transcode.history.failedEmpty")}</p>
        ) : (
          <ul className="divide-y divide-border-subtle rounded-lg border border-border-subtle bg-surface text-sm">
            {failed.data?.items.map((item) => (
              <li key={item.media_object_id} className="flex items-center justify-between gap-3 px-3 py-1.5">
                <span className="min-w-0">
                  <span className="block truncate" title={item.path}>{item.path}</span>
                  <span className="block truncate text-xs text-danger">{lastErrorText(item.last_error || item.failure_code || "")}</span>
                </span>
                <Button busy={retry.isPending} onClick={() => retry.mutate(item)}>
                  {t("transcode.files.retry")}
                </Button>
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  );
}
