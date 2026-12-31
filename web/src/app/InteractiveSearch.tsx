import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import { Dialog } from "@/ui/Dialog";

import { CandidateList, type SendRequest } from "./CandidateList";
import { IndexerProblems } from "./IndexerProblems";

/** What of a work a search is for: one group by its ref (a season), one part by its id, or the work's own item. */
export interface SearchScope {
  group?: string;
  part?: number;
}

/** The releases an interactive search found, best first, each sendable; also shown inside the Add dialog. */
export function InteractiveSearchResults({ workId, scope = {}, onSent }: { workId: number; scope?: SearchScope; onSent?: () => void }) {
  const queryClient = useQueryClient();
  const query = { ...(scope.group !== undefined ? { group: scope.group } : {}), ...(scope.part ? { part: scope.part } : {}) };
  // A query, not a mutation: opening the dialog is the search, and reopening reuses it for a minute.
  const found = useQuery({
    // Not under ["work", id]: invalidating the work after a send would search every indexer again.
    queryKey: ["interactive-search", workId, query],
    queryFn: () => ok(api.POST("/works/{id}/search", { params: { path: { id: workId }, query } })),
    staleTime: 60_000,
    retry: false,
  });
  const send = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async ({ decisionId, parts, anyway }: SendRequest) => {
      await ok(api.POST("/works/{id}/candidates/{decisionId}/send", {
        params: { path: { id: workId, decisionId }, query }, body: parts || anyway ? { parts, anyway } : undefined,
      }));
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["wanted"] });
      void queryClient.invalidateQueries({ queryKey: ["series"] });
      void queryClient.invalidateQueries({ queryKey: ["work", workId] });
      onSent?.();
    },
  });
  return (
    <>
      <IndexerProblems problems={found.data?.indexer_errors} />
      {found.isError ? (
        <p className="text-xs text-danger">{t("search.failed")}</p>
      ) : (
        <CandidateList
          decisions={found.data?.decisions ?? []}
          loading={found.isLoading}
          onSend={(decisionId, parts, anyway) => send.mutate({ decisionId, parts, anyway })}
          sendPendingId={send.isPending ? send.variables.decisionId : undefined}
          sendError={send.isError ? send.variables.decisionId : undefined}
          sendErrorDetail={send.isError ? (send.error as { detail?: string }).detail : undefined}
        />
      )}
      {send.isSuccess && <p className="mt-2 text-xs text-ok">{t("grab.sent")}.</p>}
    </>
  );
}

/** Lidarr's and Sonarr's Interactive Search: search now, list what was found best first, the person sends one. */
export function InteractiveSearch({
  workId,
  scope = {},
  title,
  onClose,
}: {
  workId: number;
  scope?: SearchScope;
  title: string;
  onClose: () => void;
}) {
  return (
    <Dialog
      width="wide"
      title={`${t("action.interactive")}: ${title}`}
      description={t("interactiveSearch.bestFirstAReleaseThat")}
      onClose={onClose}
    >
      <InteractiveSearchResults workId={workId} scope={scope} />
    </Dialog>
  );
}
