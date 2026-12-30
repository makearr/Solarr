import { useEffect, useEffectEvent, useState } from "react";
import { PageHeader } from "@/ui/PageHeader";
import { Link, useSearch } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import { t } from "@/lib/i18n";
import { subscribe } from "@/lib/eventStream";
import { invalidateWorkLists } from "@/lib/resources";
import { throttle } from "@/lib/throttle";

import { InspectForm } from "./ImportInspectForm";
import { ImportRules } from "./ImportRules";
import { ImportSummaryLine } from "./ImportSummary";
import { type ImportProgress, SessionList, UnitList } from "./ImportSessions";

export { TransferLadderControl, TransferLadderEditor, type TransferMethod } from "./ImportRules";
export { SessionTabs } from "./ImportSessions";

/** ADR-48: point at any path, and the pipeline (WALK/CLASSIFY/GROUP/EVIDENCE/
 *  IDENTIFY/SHAPE/DECIDE) finds and records what it contains. A COMMIT
 *  decision places a file the instant its session has a category -- given up
 *  front on the Inspect form, or assigned to a running or finished session
 *  from its own card below (todo 4.9: "decide per unit" stays available via
 *  the API, but this screen always offers assigning one). */
export function Import() {
  // The Unidentified page links here with the session whose held units wait.
  const { session: linkedSession } = useSearch({ strict: false }) as { session?: number | string };
  const [selectedSessionId, setSelectedSessionId] = useState<number | null>(Number(linkedSession) || null);
  const [liveProgress, setLiveProgress] = useState<Record<number, ImportProgress>>({});
  const queryClient = useQueryClient();

  const readAgain = (sessionIds: ReadonlySet<number>) => {
    void queryClient.invalidateQueries({ queryKey: ["import-sessions"] });
    if (selectedSessionId !== null && sessionIds.has(selectedSessionId)) {
      void queryClient.invalidateQueries({ queryKey: ["import-units", selectedSessionId] });
    }
  };
  useImportProgressStream(readAgain, (sessionId, progress) => {
    setLiveProgress((held) => ({ ...held, [sessionId]: progress }));
    if (progress.phase === "placed") {
      // A manual placement ran off the request: the library's lists and counts move now.
      invalidateWorkLists(queryClient);
      void queryClient.invalidateQueries({ queryKey: ["unidentified"] });
    }
  });

  return (
    <div className="flex flex-col gap-5 p-6">
      <PageHeader title={t("files.tab.import")} />

      <section aria-labelledby="import-automatic" className="flex flex-col gap-2">
        <h2 id="import-automatic" className="text-sm font-semibold">{t("importPage.automatic")}</h2>
        <p className="text-xs text-ink-muted">{t("importPage.automaticHelp")}</p>
        <ImportSummaryLine automatic />
        <p className="flex flex-wrap gap-4 text-xs">
          <Link to="/storage" className="underline">{t("importPage.folders")}</Link>
          <Link to="/connections/downloaders" className="underline">{t("importPage.clients")}</Link>
        </p>
        <ImportRules />
      </section>

      <section aria-labelledby="import-manual" className="flex flex-col gap-2">
        <h2 id="import-manual" className="text-sm font-semibold">{t("importPage.manual")}</h2>
        <ImportSummaryLine automatic={false} />
        <InspectForm />
      </section>

      <h2 className="text-sm font-semibold">{t("setup.finish.imports")}</h2>
      <div className="flex flex-col gap-4 md:flex-row md:items-start">
        <SessionList
          selectedId={selectedSessionId}
          onSelect={setSelectedSessionId}
          liveProgress={liveProgress}
        />
        {selectedSessionId !== null ? (
          <UnitList sessionId={selectedSessionId} />
        ) : (
          <p className="min-w-0 flex-1 rounded-lg border border-dashed border-border-subtle p-6 text-sm text-ink-muted">
            {t("import.pickAnImportOn")}
          </p>
        )}
      </div>
    </div>
  );
}

/** One event per placed cluster: a fast import sends many a second, and each reading of the lists answers all of them. */
const READ_AGAIN_MS = 2000;

/** Import progress as it is told; `readAgain` runs at most every two seconds, with the sessions that moved since. */
function useImportProgressStream(
  readAgain: (sessionIds: ReadonlySet<number>) => void,
  onSessionUpdated: (sessionId: number, progress: ImportProgress) => void,
) {
  const sessionUpdated = useEffectEvent(onSessionUpdated);
  const sessionsMoved = useEffectEvent(readAgain);

  useEffect(() => {
    let moved = new Set<number>();
    const refresh = throttle(() => {
      const ids = moved;
      moved = new Set();
      sessionsMoved(ids);
    }, READ_AGAIN_MS);
    const unsubscribe = subscribe<{ topic: string; entity: string; data?: ImportProgress }>({
      topics: ["job"],
      onEvents: (events) => {
        for (const event of events) {
          if (!event.entity.startsWith("import_session:") || !event.data) continue;
          sessionUpdated(event.data.session_id, event.data);
          moved.add(event.data.session_id);
        }
        if (moved.size > 0) refresh.call();
      },
    });
    return () => {
      unsubscribe();
      refresh.cancel();
    };
    // Re-subscribing for every selection change would thrash the connection;
    // the effect event always calls the latest callback instead.
  }, []);
}

