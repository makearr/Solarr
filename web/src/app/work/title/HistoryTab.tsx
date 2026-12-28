import { useState } from "react";
import { useQuery } from "@tanstack/react-query";

import { api } from "@/api/client";
import { HistoryKind, historySource, historyWhen } from "@/lib/downloadHistory";
import { t } from "@/lib/i18n";
import { EmptyState } from "@/ui/EmptyState";
import { ReadFailed } from "@/ui/Failed";

import { ReplacementHistory } from "../ReplacementHistory";
import { WorkTimeline } from "../WorkTimeline";

/** The work's own download history, as Lidarr's and Sonarr's History tabs show it. */
export function HistoryTab({ workId }: { workId: number }) {
  const [view, setView] = useState<"history" | "timeline">("history");
  return (
    <div className="flex flex-col gap-3">
      <div className="flex gap-1" role="group" aria-label={t("tab.history")}>
        {(["history", "timeline"] as const).map((key) => (
          <button key={key} type="button" aria-pressed={view === key} onClick={() => setView(key)}
            className={`rounded-md border px-2 py-1 text-xs ${view === key ? "border-accent bg-active text-active-ink" : "border-border-subtle text-ink-muted hover:text-ink"}`}>
            {key === "history" ? t("tab.history") : t("timeline.title")}
          </button>
        ))}
      </div>
      {view === "history" ? <DownloadHistory workId={workId} /> : <WorkTimeline workId={workId} />}
    </div>
  );
}

function DownloadHistory({ workId }: { workId: number }) {
  const history = useQuery({
    queryKey: ["history", "work", workId],
    queryFn: async () => {
      const { data, error } = await api.GET("/history", { params: { query: { work_id: workId, limit: 50 } } });
      if (error) throw error;
      return data.items;
    },
  });
  if (history.isLoading) return <p className="text-xs text-ink-muted">{t("work.loading")}</p>;
  if (history.isError) return <ReadFailed error={history.error} />;
  if (!history.data || history.data.length === 0) return <EmptyState title={t("workPage.nothingHasBeenDownloaded")} />;
  return (
    <div className="flex flex-col gap-3">
    <ReplacementHistory workId={workId} />
    <ul className="flex flex-col gap-1 text-sm">
      {history.data.map((entry) => (
        <li key={entry.id} className="flex items-baseline gap-3">
          <time className="shrink-0 font-mono text-xs text-ink-muted" dateTime={entry.at}>
            {historyWhen(entry)}
          </time>
          <span className="w-16 shrink-0">
            <HistoryKind kind={entry.kind} />
          </span>
          <span className="min-w-0 truncate" title={entry.release_title}>
            {entry.release_title}
            {entry.detail && <span className={entry.kind === "failed" ? "text-danger" : "text-ink-muted"}> — {entry.detail}</span>}
          </span>
          <span className="ml-auto shrink-0 text-xs text-ink-muted">{historySource(entry)}</span>
        </li>
      ))}
    </ul>
    </div>
  );
}
