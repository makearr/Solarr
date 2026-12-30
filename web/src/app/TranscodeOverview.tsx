import { ItemPath } from "./ItemPath";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, type MessageKey } from "@/lib/i18n";
import { lastErrorText } from "@/lib/transcodeReason";
import { invalidateTranscodes } from "@/lib/transcodes";
import { Button } from "@/ui/Button";
import { DataTable, type DataColumn } from "@/ui/DataTable";
import { ReadFailed } from "@/ui/Failed";
import { formatBytes } from "@/lib/format";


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
            <span className="min-w-0 truncate">
              <ItemPath workId={item.work_id} path={item.path} />
              {item.waiting && <span className="ml-2 text-warn">{t(`transcode.waiting.${item.waiting}` as MessageKey)}</span>}
            </span>
            <span className="shrink-0 tabular-nums text-ink-muted">{formatBytes(item.original_size_bytes ?? 0)}</span>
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

const HISTORY_COLUMNS: readonly DataColumn<Item>[] = [
  {
    key: "file",
    header: t("transcode.files.file"),
    width: 420,
    sortValue: (item) => item.path,
    render: (item) =>
      item.work_id != null ? (
        <Link to="/works/$id" params={{ id: String(item.work_id) }} title={item.path} className="hover:underline">
          {item.path}
        </Link>
      ) : (
        <span title={item.path}>{item.path}</span>
      ),
  },
  {
    key: "ratio",
    header: t("transcode.history.ratio"),
    align: "right",
    sortValue: (item) => item.result_ratio_pct,
    render: (item) => <span title={`${formatBytes(item.original_size_bytes ?? 0)} → ${formatBytes(item.result_size_bytes ?? 0)}`}>{item.result_ratio_pct != null ? `${item.result_ratio_pct}%` : "-"}</span>,
  },
  { key: "engine", header: t("transcode.history.engine"), sortValue: (item) => item.engine, render: (item) => item.engine ?? "-" },
  { key: "duration", header: t("transcode.history.duration"), align: "right", sortValue: (item) => item.encode_seconds, render: (item) => seconds(item.encode_seconds) },
];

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
      invalidateTranscodes(queryClient);
    },
  });
  const recent = overview.data?.recent ?? [];
  return (
    <div className="flex flex-col gap-6">
      <section aria-label={t("transcode.overview.recent")}>
        <h2 className="mb-2 text-sm font-medium">{t("transcode.overview.recent")}</h2>
        {overview.isError && <ReadFailed error={overview.error} />}
        {recent.length === 0 ? (
          overview.isSuccess && <p className="text-sm text-ink-muted">{t("transcode.overview.recentEmpty")}</p>
        ) : (
          <DataTable name="transcode-history" columns={HISTORY_COLUMNS} rows={recent} rowKey={(item) => item.media_object_id} searchPrefix="history_" />
        )}
      </section>
      <section aria-label={t("transcode.history.failed")}>
        <h2 className="mb-2 text-sm font-medium">{t("transcode.history.failed")}</h2>
        {failed.isError && <ReadFailed error={failed.error} />}
        {(failed.data?.items.length ?? 0) === 0 ? (
          failed.isSuccess && <p className="text-sm text-ink-muted">{t("transcode.history.failedEmpty")}</p>
        ) : (
          <ul className="divide-y divide-border-subtle rounded-lg border border-border-subtle bg-surface text-sm">
            {failed.data?.items.map((item) => (
              <li key={item.media_object_id} className="flex items-center justify-between gap-3 px-3 py-1.5">
                <span className="min-w-0">
                  <ItemPath workId={item.work_id} path={item.path} className="block truncate" />
                  <span className="block truncate text-xs text-danger">{lastErrorText(item.last_error || item.failure_code || "")}</span>
                </span>
                <Button busy={retry.isPending} disabled={item.waiting === "read_only"} title={item.waiting === "read_only" ? t("transcode.now.readOnly") : undefined} onClick={() => retry.mutate(item)}>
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
