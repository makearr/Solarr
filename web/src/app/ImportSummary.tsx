import { useQuery } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { Timestamp } from "@/ui/Timestamp";

type ImportSession = components["schemas"]["ImportSession"];

/** Imports nobody started by hand: watched folders, download clients, grabbed releases and paired instances. */
export function isAutomatic(origin: ImportSession["origin"]): boolean {
  return origin !== "manual" && origin !== "adoption";
}

/** What waits and what ran last, for the automatic and the manual imports apart. */
export function summarise(waiting: ImportSession[], recent: ImportSession[], automatic: boolean) {
  const own = (session: ImportSession) => isAutomatic(session.origin) === automatic;
  return {
    waiting: waiting.filter(own).reduce((sum, session) => sum + session.units_queued, 0),
    last: recent.find(own),
  };
}

const PAGE = 200;

export function useImportSummary() {
  const sessions = (attention: boolean) => ({
    queryKey: ["import-sessions", "summary", attention],
    queryFn: () => ok(api.GET("/import/sessions", { params: { query: { attention, limit: PAGE, include_dismissed: !attention } } })),
  });
  const waiting = useQuery(sessions(true));
  const recent = useQuery(sessions(false));
  return { waiting: waiting.data ?? [], recent: recent.data ?? [], failed: waiting.isError || recent.isError };
}

export function ImportSummaryLine({ automatic }: { automatic: boolean }) {
  const { waiting, recent } = useImportSummary();
  const summary = summarise(waiting, recent, automatic);
  return (
    <p className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-ink-muted">
      <span className={summary.waiting > 0 ? "text-accent" : undefined}>{t("importPage.waiting", { count: summary.waiting })}</span>
      {summary.last ? (
        <span className="min-w-0 break-all">
          {t("importPage.lastRun", { path: summary.last.source_path, count: summary.last.units_committed })}{" "}
          <Timestamp value={summary.last.started_at} />
        </span>
      ) : (
        <span>{t("importSessions.noImportHasRunYet")}</span>
      )}
    </p>
  );
}
