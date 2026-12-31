import { useEffect, useState } from "react";
import { useNow } from "@/lib/useNow";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, type Vocabulary } from "@/lib/i18n";
import { useIsAdministrator } from "@/lib/useAdministrator";
import type { MediaTypeInfo } from "@/lib/useMediaTypes";
import { Button } from "@/ui/Button";
import { Failed, ReadFailed } from "@/ui/Failed";

import { CandidateList, type SendRequest } from "../CandidateList";
import { IndexerProblems } from "../IndexerProblems";
import { grabNote } from "./grabNote";
import { ReplacementHistory } from "./ReplacementHistory";
import { relativeTime } from "./workFormat";

type Work = components["schemas"]["WorkDetail"];
type Wanted = components["schemas"]["Wanted"];

/** One-shot flag the header's Interactive search button sets, so the tab starts the search it opens on. */
export const runInteractiveKey = (workId: number) => ["work", workId, "run-interactive"] as const;

/** The work's search: what is searched (the work, or one group), when it was and will be searched, Search and
 *  Interactive search, different terms where the type takes them, and the latest search's releases. */
export function WorkSearchTab({ work, info, words, lead }: { work: Work; info: MediaTypeInfo | undefined; words: Vocabulary; lead: string }) {
  const queryClient = useQueryClient();
  const administrator = useIsAdministrator();
  const groups = work.groups ?? [];
  // The work's own item, else the newest monitored group, as the Overview opens the newest season.
  const [group, setGroup] = useState(
    groups.find((entry) => entry.ref === "")?.ref ?? [...groups].reverse().find((entry) => entry.monitored)?.ref ?? groups[groups.length - 1]?.ref,
  );
  const query = group ? { group } : {};
  const selected = groups.find((entry) => entry.ref === group);

  const candidates = useQuery({
    queryKey: ["work", work.id, "candidates", query],
    enabled: group !== undefined,
    queryFn: () => ok(api.GET("/works/{id}/candidates", { params: { path: { id: work.id }, query } })),
  });
  const changed = () => void queryClient.invalidateQueries({ queryKey: ["work", work.id] });
  const search = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (terms?: Record<string, string>) => ok(api.POST("/works/{id}/search", { params: { path: { id: work.id }, query }, body: terms })),
    onSuccess: changed,
  });
  useEffect(() => {
    if (queryClient.getQueryData(runInteractiveKey(work.id)) !== true) return;
    queryClient.removeQueries({ queryKey: runInteractiveKey(work.id) });
    search.mutate(undefined);
    // Mount only: the flag is consumed once.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  const grab = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/works/{id}/grab", { params: { path: { id: work.id }, query } })),
    onSuccess: changed,
  });
  const send = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async ({ decisionId, parts, anyway }: SendRequest) => {
      await ok(api.POST("/works/{id}/candidates/{decisionId}/send", { params: { path: { id: work.id, decisionId }, query }, body: parts || anyway ? { parts, anyway } : undefined }));
    },
    onSuccess: changed,
  });
  const blocklist = useMutation({
    mutationFn: async (decisionId: number) => {
      await ok(api.POST("/works/{id}/candidates/{decisionId}/blocklist", { params: { path: { id: work.id, decisionId }, query } }));
    },
    onSuccess: changed,
  });

  if (groups.length === 0 || group === undefined) return <p className="text-sm text-ink-muted">{t("work.notWanted", words)}</p>;
  if (!work.can_request) return <p className="text-sm text-ink-muted">{t("workSearchTab.searchingNeedsAddAccess")}</p>;

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-2">
        {groups.length > 1 && (
          <select
            aria-label={t("workSearchTab.whatToSearch")}
            value={group}
            onChange={(event) => {
              setGroup(event.target.value);
              // What the last search said was about the other group.
              search.reset();
              grab.reset();
            }}
            className="rounded-md border border-border-subtle bg-canvas px-2 py-1.5 text-sm"
          >
            {groups.map((entry) => (
              <option key={entry.ref} value={entry.ref}>
                {entry.label || work.title}
              </option>
            ))}
          </select>
        )}
        <Button busy={grab.isPending} busyLabel={t("identifyAs.searching")} title={t("workSearchTab.sendTheBestRelease")} onClick={() => grab.mutate()}>
          {t("action.search")}
        </Button>
        <Button busy={search.isPending} busyLabel={t("identifyAs.searching")} title={t("workSearchTab.listWhatTheIndexers")} onClick={() => search.mutate(undefined)}>
          {t("action.interactive")}
        </Button>
        {grab.data && <span className="text-xs text-ink-muted">{grabNote(grab.data)}</span>}
      </div>
      {group === "" && work.wanted ? <AutomaticSearchLine wanted={work.wanted} /> : selected?.last_searched_at && (
        <p className="text-xs text-ink-muted">{t("workSearchTab.lastSearchedLastSearchedAt", { last_searched_at: relativeTime(Date.parse(selected.last_searched_at) / 1000) })}</p>
      )}
      {(info?.search_terms.length ?? 0) > 0 && (
        <DifferentTerms
          terms={info?.search_terms ?? []}
          initial={(term) => (term.label === info?.lead_people.one ? lead : term.label === info?.work.one ? work.title : "")}
          busy={search.isPending}
          onSearch={(terms) => search.mutate(terms)}
        />
      )}
      {(search.isError || grab.isError) && <Failed error={search.error ?? grab.error}>{t("search.failed")}</Failed>}
      {candidates.isError && <ReadFailed error={candidates.error} />}
      <IndexerProblems problems={search.data?.indexer_errors} />
      <CandidateList
        decisions={candidates.data ?? []}
        loading={candidates.isLoading}
        onSend={(decisionId, parts, anyway) => send.mutate({ decisionId, parts, anyway })}
        sendPendingId={send.isPending ? send.variables.decisionId : undefined}
        sendError={send.isError ? send.variables.decisionId : undefined}
        sendErrorDetail={send.isError ? (send.error as { detail?: string }).detail : undefined}
        onBlocklist={administrator ? (decisionId) => blocklist.mutate(decisionId) : undefined}
      />
      <ReplacementHistory workId={work.id} />
    </div>
  );
}

/** "Search with different terms": the indexers call it something else. One field per term the type takes. */
function DifferentTerms({
  terms,
  initial,
  busy,
  onSearch,
}: {
  terms: readonly { key: string; label: string }[];
  initial: (term: { key: string; label: string }) => string;
  busy: boolean;
  onSearch: (terms: Record<string, string>) => void;
}) {
  const [values, setValues] = useState<Record<string, string>>(() => Object.fromEntries(terms.map((term) => [term.key, initial(term)])));
  const ready = terms.every((term) => (values[term.key] ?? "").trim() !== "");
  return (
    <details className="text-xs">
      <summary className="cursor-pointer text-ink-muted hover:text-ink">{t("workSearchTab.searchWithDifferentTerms")}</summary>
      <form
        className="mt-2 flex flex-wrap items-center gap-2"
        onSubmit={(event) => {
          event.preventDefault();
          if (ready) onSearch(Object.fromEntries(terms.map((term) => [term.key, (values[term.key] ?? "").trim()])));
        }}
      >
        {terms.map((term) => (
          <input
            key={term.key}
            aria-label={term.label}
            placeholder={term.label}
            value={values[term.key] ?? ""}
            onChange={(event) => setValues({ ...values, [term.key]: event.target.value })}
            className="rounded-md border border-border-subtle bg-canvas px-2 py-1 text-sm"
          />
        ))}
        <Button type="submit" disabled={busy || !ready}>
          {t("workSearchTab.searchThese")}
        </Button>
      </form>
    </details>
  );
}

/** F2: when the work was and will be searched on its own, or why it will not be. */
function AutomaticSearchLine({ wanted }: { wanted: Wanted }) {
  const now = useNow();
  const last = wanted.last_searched_at ? t("workSearchTab.lastSearched", { last_searched_at: relativeTime(wanted.last_searched_at) }) : t("workSearchTab.notSearchedYet");
  const next = wanted.next_search_at;
  const why: Record<string, string> = {
    not_wanted: "",
    downloading: t("workSearchTab.aDownloadForItIsOn"),
    held: t("workSearchTab.aReleaseWasFoundAnd"),
    peer_acquiring: t("workSearchTab.beingDownloadedBy", { name: wanted.peer_name ?? "" }),
    peer_preferred: t("workSearchTab.leftTo", { name: wanted.peer_name ?? "" }),
    peer_no_client: t("workSearchTab.noClientHere", { name: wanted.peer_name ?? "" }),
    no_indexer: t("workSearchTab.nothingIsSearchedAutomaticallyNo"),
    off: t("workSearchTab.automaticSearchingIsOffSettingsPriority"),
    no_room: t("workSearchTab.automaticDownloadsForThisLibrary"),
    not_planned: t("workSearchTab.itWillBeScheduledFor"),
    waiting_for_release: next != null ? t("workSearchTab.searchedAutomaticallyFromAfterItsRelease", { value: new Date(next * 1000).toLocaleString() }) : "",
    scheduled:
      next != null && next * 1000 > now ? t("workSearchTab.nextAutomaticSearch", { next: relativeTime(next) }) : t("workSearchTab.nextAutomaticSearchWithin15"),
  };
  const reason = why[wanted.automatic_search ?? "not_wanted"];
  if (!reason && wanted.automatic_search === "not_wanted") return null;
  return (
    <p className="text-xs text-ink-muted">
      {last}
      {wanted.search_count ? t("workSearchTab.searchedTimes", { count: wanted.search_count }) : ""}
      {reason}
    </p>
  );
}
