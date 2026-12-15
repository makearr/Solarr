import { useEffect, useRef, useState } from "react";
import { PageHeader } from "@/ui/PageHeader";
import { useSearch } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import { t } from "@/lib/i18n";
import { subscribe } from "@/lib/eventStream";
import { invalidateWorkLists } from "@/lib/resources";

import { InspectForm } from "./ImportInspectForm";
import { ImportRules } from "./ImportRules";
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

  useImportProgressStream((sessionId, progress) => {
    setLiveProgress((held) => ({ ...held, [sessionId]: progress }));
    void queryClient.invalidateQueries({ queryKey: ["import-sessions"] });
    if (progress.phase === "placed") {
      // A manual placement ran off the request: the library's lists and counts move now.
      invalidateWorkLists(queryClient);
      void queryClient.invalidateQueries({ queryKey: ["unidentified"] });
    }
    if (sessionId === selectedSessionId) {
      void queryClient.invalidateQueries({ queryKey: ["import-units", sessionId] });
    }
  });

  return (
    <div className="mx-auto flex max-w-6xl flex-col gap-5 p-6">
      <PageHeader title={t("files.tab.import")} />

      <InspectForm />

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

      <ImportRules />
    </div>
  );
}

/** Live progress, keyed by session id, most recently seen phase/current unit
 *  per session. Kept outside React state until read, so a burst of events for
 *  a session nobody has selected does not re-render the whole screen. */
function useImportProgressStream(
  onSessionUpdated: (sessionId: number, progress: ImportProgress) => void,
) {
  const callback = useRef(onSessionUpdated);
  callback.current = onSessionUpdated;

  useEffect(() => {
    return subscribe<{ topic: string; entity: string; data?: ImportProgress }>({
      topics: ["job"],
      onEvents: (events) => {
        for (const event of events) {
          if (!event.entity.startsWith("import_session:") || !event.data) continue;
          callback.current(event.data.session_id, event.data);
        }
      },
    });
    // Re-subscribing for every selection change would thrash the connection;
    // the latest callback is read through callback instead.
  }, []);
}

