import { ItemPath } from "./ItemPath";
import { useRef, useState } from "react";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Ban, ChevronDown, ChevronRight, Undo2, X } from "lucide-react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { api, ok } from "@/api/client";
import { t, type MessageKey } from "@/lib/i18n";
import type { components } from "@/api/schema";
import { factsOf, guessName } from "@/lib/identificationEvidence";
import { useLibraryLabel } from "@/lib/libraryLabel";
import { invalidateWorkLists, useCategories, useImportSettings } from "@/lib/resources";
import { useLibrary } from "@/lib/useLibrary";
import { useMediaTypes } from "@/lib/useMediaTypes";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";
import { inputStyle } from "@/ui/form";
import { IdentificationCandidates } from "./IdentificationCandidates";
import { ImportBulkBar, MonitorSelect, isSelected, NOTHING_SELECTED, toggleSelected, type UnitSelection } from "./ImportBulkBar";
import { IdentifyAs, type IdentityChoice, queryFromPath } from "./IdentifyAs";
import { ImportMatcher } from "./ImportMatcher";
import type { TransferMethod } from "./ImportRules";
import { useConfirm } from "@/ui/useConfirm";
import { PanelMessage } from "@/ui/Message";
import { Failed } from "@/ui/Failed";

type ImportSession = components["schemas"]["ImportSession"];
type ImportUnit = components["schemas"]["ImportUnit"];

/** todo 4.21's own SSE shape (internal/importing/importjob.ImportProgress),
 *  one "topic: job" event per cluster committed. */
export interface ImportProgress {
  session_id: number;
  phase: "walking" | "done" | "cancelled" | "failed" | "placing" | "placed";
  current_unit?: string;
}


const RUNNING_STATES = new Set<ImportSession["state"]>(["INSPECTING", "CANCELLING"]);
// A session that has stopped walking: the only kind that can be reverted, and
// the only kind whose held units are final enough to commit by hand. REVERTED
// is deliberately not one -- nothing may be placed into it again.
const FINISHED_STATES = new Set<ImportSession["state"]>(["DONE", "FAILED", "CANCELLED"]);

/** Rate from measured throughput, absent while the sample is small (todo
 *  4.21's own wording) -- no total is known ahead of time (units_estimated
 *  is a cheap, tag-free, possibly-undercounting pre-count, not a real
 *  count), so this reads units_committed+queued+skipped+failed against
 *  started_at rather than trusting any single "N of M" framing. */
/** How the server begins the reason of a unit held because adding unknown items is off. */
const UNKNOWN_ITEM = "not in your library yet";

function describeProgress(session: ImportSession): string | null {
  const processed =
    session.units_committed + session.units_waiting + session.units_queued + session.units_skipped + session.units_failed;
  const minSampleUnits = 5;
  const minSampleMs = 10_000;
  const elapsedMs = Date.now() - new Date(session.started_at).getTime();
  if (processed < minSampleUnits || elapsedMs < minSampleMs) return null;

  const perMinute = processed / (elapsedMs / 60_000);
  const rate = `~${Math.max(1, Math.round(perMinute))} units/min`;

  const estimated = session.units_estimated;
  if (estimated === undefined || estimated <= processed) return rate;
  const remainingMinutes = (estimated - processed) / perMinute;
  if (!Number.isFinite(remainingMinutes) || remainingMinutes <= 0) return rate;
  const eta =
    remainingMinutes < 1 ? "<1 min left" : `~${Math.round(remainingMinutes)} min left`;
  return `${rate} · ${eta} (of ~${estimated} est.)`;
}

export function SessionList({
  selectedId,
  onSelect,
  liveProgress,
}: {
  selectedId: number | null;
  onSelect: (id: number) => void;
  liveProgress: Record<number, ImportProgress>;
}) {
  // "Needs attention" is the default; everything ever run is on the other tab.
  const { sessions: tab } = useSearch({ strict: false }) as { sessions?: string };
  const navigate = useNavigate();
  const attention = tab !== "all";
  const sessions = useInfiniteQuery({
    queryKey: ["import-sessions", { attention }],
    queryFn: ({ pageParam }) => ok(api.GET("/import/sessions", {
      params: {
        query: {
          attention,
          limit: SESSION_PAGE,
          ...(pageParam ? { before_started_at: pageParam.startedAt, before_id: pageParam.id } : {}),
        },
      },
    })),
    initialPageParam: null as { startedAt: number; id: number } | null,
    getNextPageParam: (page) => {
      const last = page[page.length - 1];
      return page.length < SESSION_PAGE || !last
        ? undefined
        : { startedAt: Math.floor(Date.parse(last.started_at) / 1000), id: last.id };
    },
    // Only the first page is polled, and only while something on it runs; events cover the rest.
    refetchInterval: (query) =>
      query.state.data?.pages[0]?.some((session) => RUNNING_STATES.has(session.state)) ? 5000 : false,
  });
  const rows = sessions.data?.pages.flat() ?? [];
  const scrollRef = useRef<HTMLDivElement>(null);
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => SESSION_ROW_ESTIMATE,
    getItemKey: (index) => rows[index]?.id ?? index,
    overscan: 6,
  });
  const queryClient = useQueryClient();
  const dismissFinished = useMutation({
    mutationFn: () => ok(api.POST("/import/sessions/dismiss")),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["import-sessions"] }),
  });

  return (
    <div className="flex max-h-[75vh] w-full shrink-0 flex-col gap-2 md:sticky md:top-0 md:w-96">
      <SessionTabs
        attention={attention}
        onChange={(next) =>
          void navigate({ to: ".", search: (prev: Record<string, unknown>) => ({ ...prev, sessions: next ? undefined : "all" }) })
        }
      />
      {attention && rows.some((session) => !RUNNING_STATES.has(session.state)) && (
        <div className="flex items-center gap-2">
          <button
            type="button"
            disabled={dismissFinished.isPending}
            onClick={() => dismissFinished.mutate()}
            title={t("import.dismissFinishedHelp")}
            className="rounded-md border border-border-subtle px-2 py-1 text-xs text-ink-muted hover:text-ink disabled:opacity-50"
          >
            {t("import.dismissFinished")}
          </button>
          {dismissFinished.isSuccess && <span className="text-xs text-ok">{t("import.dismissedCount", { count: dismissFinished.data.count })}</span>}
        </div>
      )}
      {sessions.isLoading && <PanelMessage>{t("importSessions.loadingSessions")}</PanelMessage>}
      {sessions.error !== null && <PanelMessage>{t("import.sessionsCouldNotBe")}</PanelMessage>}
      {sessions.data && rows.length === 0 && (
        <PanelMessage>{attention ? t("importSessions.nothingNeedsYou") : t("importSessions.noImportHasRunYet")}</PanelMessage>
      )}
      <div ref={scrollRef} className="min-h-0 flex-1 overflow-y-auto">
        <div className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
          {virtualizer.getVirtualItems().map((item) => {
            const session = rows[item.index];
            if (!session) return null;
            return (
              <div
                key={session.id}
                ref={virtualizer.measureElement}
                data-index={item.index}
                className="absolute inset-x-0 pb-2"
                style={{ transform: `translateY(${item.start}px)` }}
              >
                <SessionRow
                  session={session}
                  selected={selectedId === session.id}
                  onSelect={() => onSelect(session.id)}
                  progress={liveProgress[session.id]}
                />
              </div>
            );
          })}
        </div>
      </div>
      {sessions.hasNextPage && (
        <button
          type="button"
          disabled={sessions.isFetchingNextPage}
          onClick={() => void sessions.fetchNextPage()}
          className="rounded-md border border-border-subtle px-2 py-1 text-xs text-ink-muted hover:text-ink disabled:opacity-50"
        >
          {sessions.isFetchingNextPage ? t("mediaServers.loading") : t("tags.showMore")}
        </button>
      )}
    </div>
  );
}

const SESSION_PAGE = 50;
const SESSION_ROW_ESTIMATE = 76;

/** The two views of the session list: what needs the user, and everything ever run. */
export function SessionTabs({ attention, onChange }: { attention: boolean; onChange: (attention: boolean) => void }) {
  return (
    <div className="flex gap-1" role="tablist" aria-label={t("import.importsShown")}>
      {[
        { id: true, label: t("categories.health.warning") },
        { id: false, label: t("providerDefs.filter.all") },
      ].map((entry) => (
        <button
          key={entry.label}
          type="button"
          role="tab"
          aria-selected={entry.id === attention}
          onClick={() => onChange(entry.id)}
          className={`rounded-md border px-2 py-1 text-xs ${
            entry.id === attention ? "border-accent text-ink" : "border-border-subtle text-ink-muted hover:text-ink"
          }`}
        >
          {entry.label}
        </button>
      ))}
    </div>
  );
}

function SessionRow({
  session,
  selected,
  onSelect,
  progress,
}: {
  session: ImportSession;
  selected: boolean;
  onSelect: () => void;
  progress: ImportProgress | undefined;
}) {
  const { ask, dialog } = useConfirm();
  const queryClient = useQueryClient();
  const invalidate = () => queryClient.invalidateQueries({ queryKey: ["import-sessions"] });

  const cancel = useMutation({
    mutationFn: async () => {
      await ok(api.POST("/import/sessions/{id}/cancel", { params: { path: { id: session.id } } }));
    },
    onSuccess: invalidate,
  });

  const revert = useMutation({
    mutationFn: async () => {
      await ok(api.POST("/import/sessions/{id}/revert", { params: { path: { id: session.id } } }));
    },
    onSuccess: () => {
      invalidate();
      void queryClient.invalidateQueries({ queryKey: ["import-units", session.id] });
      // Placed or taken back: the library's lists and counts move with it.
      invalidateWorkLists(queryClient);
      void queryClient.invalidateQueries({ queryKey: ["unidentified"] });
    },
  });

  const dismiss = useMutation({
    mutationFn: async () => {
      await ok(api.POST("/import/sessions/{id}/dismiss", { params: { path: { id: session.id } } }));
    },
    onSuccess: invalidate,
  });

  const commitHeld = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/import/sessions/{id}/commit", {
      params: { path: { id: session.id } },
      body: {},
    })),
    onSuccess: invalidate,
  });
  const placing = commitHeld.isPending || (commitHeld.isSuccess && progress?.phase === "placing");

  return (
    <div
      className={`flex flex-col gap-1.5 rounded-lg border p-3 text-left text-xs ${
        selected ? "border-accent bg-surface" : "border-border-subtle bg-surface hover:border-accent/50"
      }`}
    >
      {dialog}
      <div className="flex items-start gap-2">
        <button
          type="button"
          onClick={onSelect}
          className="flex min-w-0 flex-1 flex-col gap-1 text-left focus-visible:outline-2
                     focus-visible:outline-offset-2 focus-visible:outline-accent"
        >
          <span className="truncate font-mono text-sm text-ink" title={session.source_path}>
            {session.source_path}
          </span>
          <span className="flex flex-wrap items-center gap-1.5">
            <StateBadge state={session.state} />
            <span className="text-ink-muted">{session.origin}</span>
          </span>
          <span className="text-ink-muted">
            {t("importSessions.committed", { units_committed: session.units_committed })}{" "}
            {session.units_waiting > 0 && (
              <>
                <span title={t("import.unitsWaitingTitle")}>{t("import.unitsWaiting", { count: session.units_waiting })}</span> /{" "}
              </>
            )}
            {t("importSessions.queuedSkippedFailedTotal", { units_queued: session.units_queued, units_skipped: session.units_skipped, units_failed: session.units_failed, units_total: session.units_total })}
          </span>
          {session.units_identifying > 0 && (
            <span className="text-ink-muted">
              {t("importSessions.identified", { identified: session.units_total - session.units_identifying, total: session.units_total })}
            </span>
          )}
          {RUNNING_STATES.has(session.state) && progress?.current_unit && (
            <span className="truncate text-ink-muted" title={progress.current_unit}>
              {t("importSessions.now", { current_unit: progress.current_unit })}
            </span>
          )}
          {RUNNING_STATES.has(session.state) && describeProgress(session) && (
            <span className="text-ink-muted">{describeProgress(session)}</span>
          )}
          {session.error && <span className="text-danger">{session.error}</span>}
          {!selected && session.units_total > 0 && (
            <span className="text-accent">{t("importSessions.showWhatWasFound")}</span>
          )}
        </button>
        {RUNNING_STATES.has(session.state) && (
          <button
            type="button"
            onClick={() => cancel.mutate()}
            disabled={cancel.isPending}
            title={t("import.cancelThisImport")}
            className="shrink-0 rounded-md p-1 text-ink-muted hover:text-danger disabled:opacity-50
                       focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
          >
            <Ban aria-hidden className="size-3.5" />
          </button>
        )}
        {session.state !== "INSPECTING" && session.state !== "CANCELLING" && (
          <button
            type="button"
            onClick={() => dismiss.mutate()}
            disabled={dismiss.isPending}
            title={t("import.dismissThisSessionIt")}
            className="shrink-0 rounded-md p-1 text-ink-muted hover:text-ink disabled:opacity-50
                       focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
          >
            <X aria-hidden className="size-3.5" />
          </button>
        )}
        {FINISHED_STATES.has(session.state) && session.units_committed > 0 && (
          <button
            type="button"
            onClick={() =>
              ask({
                title: t("importSessions.revertThisSession"),
                consequence: t("importSessions.everyPlacedFileMovesBack"),
                confirmLabel: t("importSessions.revert"),
                run: () => revert.mutate(),
              })
            }
            disabled={revert.isPending}
            title={t("import.revertThisSession")}
            className="shrink-0 rounded-md p-1 text-ink-muted hover:text-danger disabled:opacity-50
                       focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
          >
            <Undo2 aria-hidden className="size-3.5" />
          </button>
        )}
      </div>
      {session.category_id === undefined && session.library_ids !== undefined && <RoutedLibraries ids={session.library_ids} />}
      {session.category_id === undefined && session.state !== "REVERTED" && (session.units_unassigned ?? 0) > 0 && (
        <AssignCategory sessionId={session.id} />
      )}
      {FINISHED_STATES.has(session.state) && session.units_queued > 0 && session.category_id !== undefined && (
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            onClick={() =>
              ask({
                title: t("importSessions.commitAllHeldUnits", { units_queued: session.units_queued }),
                consequence: t("importSessions.eachIsPlacedUsingIts"),
                confirmLabel: t("importSessions.commitAll"),
                danger: false,
                run: () => commitHeld.mutate(),
              })
            }
            disabled={placing}
            className="rounded-md border border-border-subtle px-2 py-1 text-ink hover:border-accent
                       disabled:opacity-50 focus-visible:outline-2 focus-visible:outline-offset-2
                       focus-visible:outline-accent"
          >
            {placing ? t("identifyAs.placing") : t("importSessions.commitAllHeld", { units_queued: session.units_queued })}
          </button>
          {commitHeld.data?.already_queued && (
            <span className="text-ink-muted">{t("importSessions.aPlacementOfThisImport")}</span>
          )}
          {commitHeld.isError && <Failed error={commitHeld.error} inline className="text-danger">{t("import.thatCouldNotBe2")}</Failed>}
        </div>
      )}
    </div>
  );
}

/** Where a Best match import sent its units, as it has no library of its own. */
function RoutedLibraries({ ids }: { ids: number[] }) {
  const libraryLabel = useLibraryLabel();
  const libraries = useCategories().data?.filter((entry) => ids.includes(entry.id)) ?? [];
  if (libraries.length === 0) return null;
  return <p className="text-ink-muted">{t("importSessions.wentInto", { libraries: libraries.map(libraryLabel).join(", ") })}</p>;
}

/** todo 4.9's "assign a category later": a session that started with
 *  "decide per unit" gets one from here, which also places every unit it
 *  already decided COMMIT but never placed. */
function AssignCategory({ sessionId }: { sessionId: number }) {
  const libraryLabel = useLibraryLabel();
  const queryClient = useQueryClient();
  const categories = useCategories();
  const [categoryId, setCategoryId] = useState<number | "">("");

  const assign = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (id: number) => ok(api.POST("/import/sessions/{id}/category", {
      params: { path: { id: sessionId } },
      body: { category_id: id },
    })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["import-sessions"] });
      void queryClient.invalidateQueries({ queryKey: ["import-units", sessionId] });
    },
  });

  return (
    <div className="flex items-center gap-1.5 border-t border-border-subtle pt-1.5">
      <select
        className={`${inputStyle} flex-1`}
        value={categoryId}
        disabled={assign.isPending}
        onChange={(event) => setCategoryId(event.target.value === "" ? "" : Number(event.target.value))}
      >
        <option value="">{t("import.noCategoryYet")}</option>
        {categories.data?.map((category) => (
          <option key={category.id} value={category.id}>
            {libraryLabel(category)}
          </option>
        ))}
      </select>
      <button
        type="button"
        disabled={categoryId === "" || assign.isPending}
        onClick={() => categoryId !== "" && assign.mutate(categoryId)}
        className="shrink-0 rounded-md border border-border-subtle px-2 py-1 text-ink-muted hover:text-ink
                   disabled:opacity-50 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
      >
        {t("importSessions.assign")}
      </button>
      {assign.isError && <Failed error={assign.error} inline className="text-danger">{t("import.couldNotAssign")}</Failed>}
      {assign.isSuccess && <span className="text-ink-muted">{t("importSessions.placingWhatWasAlreadyDecided")}</span>}
    </div>
  );
}

const UNIT_PAGE = 200;

/** The found files as a table; a narrow screen stacks the same cells. */
const UNIT_COLUMNS = "md:grid md:grid-cols-[1rem_minmax(0,3fr)_minmax(0,2fr)_minmax(0,1.4fr)_minmax(0,1fr)_4rem_minmax(0,1.6fr)] md:items-center md:gap-2";

export function UnitList({ sessionId }: { sessionId: number }) {
  const units = useInfiniteQuery({
    queryKey: ["import-units", sessionId],
    initialPageParam: 0,
    queryFn: ({ pageParam }) => ok(api.GET("/import/sessions/{id}/units", {
      params: { path: { id: sessionId }, query: { after_id: pageParam, limit: UNIT_PAGE } },
    })),
    getNextPageParam: (page) => (page.length < UNIT_PAGE ? undefined : page.at(-1)?.id),
  });
  const shown = units.data?.pages.flat() ?? [];

  const queryClient = useQueryClient();
  const session = useQuery({
    queryKey: ["import-session", sessionId],
    queryFn: () => ok(api.GET("/import/sessions/{id}", { params: { path: { id: sessionId } } })),
  });
  const categoryId = session.data?.category_id ?? null;
  const importSettings = useImportSettings();
  // "Place all identified" (asked 2026-09-30): every waiting unit matched at or above the import's own
  // confidence; the uncertain ones stay for review.
  const threshold = importSettings.data?.auto_commit_confidence ?? 0.9;
  const identified = shown.filter(
    (unit) => unit.decision === "QUEUE" && (unit.candidates?.length ?? 0) > 0 && unit.confidence >= threshold,
  );
  const placeAll = useMutation({
    meta: { handlesErrors: true },
    // One bulk placing: a unit that cannot be placed says why on itself and the rest still go.
    mutationFn: (ids: number[]) => ok(api.POST("/import/sessions/{id}/commit", {
      params: { path: { id: sessionId } },
      body: { unit_ids: ids },
    })),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ["import-units", sessionId] });
      void queryClient.invalidateQueries({ queryKey: ["import-sessions"] });
      invalidateWorkLists(queryClient);
      void queryClient.invalidateQueries({ queryKey: ["unidentified"] });
    },
  });

  const [selection, setSelection] = useState<UnitSelection>(NOTHING_SELECTED);
  const [monitor, setMonitor] = useState("");
  const [rowMonitors, setRowMonitors] = useState<ReadonlyMap<number, string>>(new Map());
  // Choosing for all fills the rows, so what a row was set to before gives way.
  const monitorAll = (next: string) => {
    setMonitor(next);
    setRowMonitors(new Map());
  };
  const held = shown.filter((unit) => unit.decision === "QUEUE" && unit.reason !== "IDENTIFYING" && unit.reason !== "UNPAIRED");
  const scrollRef = useRef<HTMLDivElement>(null);
  const rows = useVirtualizer({
    count: shown.length, getScrollElement: () => scrollRef.current, estimateSize: () => 72, overscan: 8,
    getItemKey: (index) => shown[index]!.id,
  });

  return (
    <div className="min-w-0 flex-1 rounded-lg border border-border-subtle bg-surface">
      {(held.length > 0 || selection.all) && (
        <ImportBulkBar
          sessionId={sessionId}
          selection={selection}
          onSelection={setSelection}
          held={held}
          monitor={monitor}
          onMonitor={monitorAll}
          rowMonitors={rowMonitors}
          sessionCategoryId={categoryId}
          onQueued={() => {
            void queryClient.invalidateQueries({ queryKey: ["import-units", sessionId] });
            void queryClient.invalidateQueries({ queryKey: ["import-sessions"] });
          }}
        />
      )}
      {shown.length > 0 && (
        <div className="flex flex-wrap items-center gap-3 border-b border-border-subtle px-3 py-2 text-xs text-ink-muted">
          <span className="flex-1">{describeSessionTransfers(shown)}</span>
          {placeAll.isError && <Failed error={placeAll.error} inline className="text-danger">{t("import.thatCouldNotBe2")}</Failed>}
          <button
            type="button"
            disabled={identified.length === 0 || placeAll.isPending}
            onClick={() => placeAll.mutate(identified.map((unit) => unit.id))}
            title={t("importSessions.placesEveryWaitingUnitIdentifiedAt", { threshold: Math.round(threshold * 100) })}
            className="rounded-md bg-accent-fill px-2.5 py-1 text-accent-ink disabled:opacity-50"
          >
            {placeAll.isPending ? t("identifyAs.placing") : t("importSessions.placeAllIdentified", { count: identified.length })}
          </button>
        </div>
      )}
      {units.isLoading && <PanelMessage>{t("importSessions.loadingUnits")}</PanelMessage>}
      {units.error !== null && <PanelMessage>{t("import.unitsCouldNotBe")}</PanelMessage>}
      {units.data && shown.length === 0 && <PanelMessage>{t("import.nothingFoundUnderThis")}</PanelMessage>}
      {shown.length > 0 && (
        <>
          <div aria-hidden className={`hidden border-b border-border-subtle px-3 py-1.5 text-[0.6875rem] uppercase text-ink-muted ${UNIT_COLUMNS}`}>
            <span />
            <span>{t("importTable.file")}</span>
            <span>{t("importTable.item")}</span>
            <span>{t("importBulk.library")}</span>
            <span>{t("importBulk.quality")}</span>
            <span>{t("importTable.language")}</span>
            <span>{t("importTable.why")}</span>
          </div>
          <div ref={scrollRef} className="max-h-[70vh] overflow-auto">
            <ul className="relative" style={{ height: rows.getTotalSize() }}>
              {rows.getVirtualItems().map((row) => {
                const unit = shown[row.index]!;
                return (
                  <li
                    key={row.key}
                    ref={rows.measureElement}
                    data-index={row.index}
                    className="absolute inset-x-0 border-b border-border-subtle"
                    style={{ transform: `translateY(${row.start}px)` }}
                  >
                    <UnitRow
                      sessionId={sessionId}
                      unit={unit}
                      categoryId={categoryId}
                      monitor={rowMonitors.get(unit.id) ?? monitor}
                      onMonitor={(next) => setRowMonitors((held) => new Map(held).set(unit.id, next))}
                      selected={isSelected(selection, unit.id)}
                      onSelect={held.includes(unit) ? () => setSelection(toggleSelected(selection, unit.id)) : undefined}
                    />
                  </li>
                );
              })}
            </ul>
          </div>
        </>
      )}
      {units.hasNextPage && (
        <div className="p-3">
          <Button busy={units.isFetchingNextPage} onClick={() => void units.fetchNextPage()}>{t("tags.showMore")}</Button>
        </div>
      )}
    </div>
  );
}

/** Past tense, because it already happened: "reflinked", not "reflink". The
 *  whole point of recording the method is that a reflink and a copy look
 *  identical on disk, so the word has to come from the record. */
const TRANSFER_PAST: Record<TransferMethod, string> = {
  reflink: t("importSessions.reflinked"),
  hardlink: t("importSessions.hardlinked"),
  move: t("importSessions.moved"),
  copy: t("importSessions.copied"),
  symlink: t("importSessions.symlinked"),
};

/** How this session's files actually got into the library, counted across
 *  every unit -- a reflink and a copy are indistinguishable on disk, so the
 *  commit overview has to say which one placed them (2026-09-19 review).
 *  Units committed before the method was recorded carry none, and are
 *  reported as such rather than guessed at. */
function describeSessionTransfers(units: ImportUnit[]): string {
  const files = new Map<TransferMethod, number>();
  for (const unit of units) {
    for (const entry of unit.transfer_methods ?? []) {
      files.set(entry.method, (files.get(entry.method) ?? 0) + entry.files);
    }
  }
  if (files.size === 0) return t("importSessions.nothingPlacedYetSoNoImport");
  const parts = [...files].map(([method, count]) => `${count} ${TRANSFER_PAST[method]}`);
  return t("importSessions.importedBy", { parts: parts.join(", ") });
}

function describeTransfer(methods: { method: TransferMethod; files: number }[]): string {
  if (methods.length === 1) return TRANSFER_PAST[methods[0]!.method];
  return methods.map((m) => `${m.files} ${TRANSFER_PAST[m.method]}`).join(", ");
}

function reasonText(reason: string): string {
  if (reason === "LEARNED") return t("importSessions.matchesCorrection");
  if (reason === "UNPAIRED") return t("importSessions.leftUnpaired");
  if (reason === "DISMISSED") return t("importSessions.dismissedUnpaired");
  if (reason === "TRACK_FILLED") return t("importSessions.trackFilled");
  if (reason === "NOT_PLACED") return t("importSessions.notPlaced");
  const unreadable = /^ARCHIVE_UNREADABLE: (.*)$/s.exec(reason);
  if (unreadable) return t("importSessions.archiveUnreadable", { detail: unreadable[1]! });
  const silent = /^SOURCE_SILENT\|([^|]*)\|(.*)$/.exec(reason);
  if (silent) {
    const source = silent[1]!;
    return silent[2]
      ? t("importSessions.sourceSilentUntil", { source, time: new Date(silent[2]).toLocaleString() })
      : t("importSessions.sourceSilent", { source });
  }
  const refused = /^REFUSED\|([a-z_]+)\|(.*)$/s.exec(reason);
  if (refused) return refusalText(refused[1]!, refused[2]!);
  if (reason.startsWith("LEFT|")) return leftText(reason.slice(5));
  return reason;
}

/** The files a placed unit left in the source, each with why. */
function leftText(listed: string): string {
  const left = JSON.parse(listed) as { file: string; reason: keyof typeof LEFT_REASON }[];
  return t("importSessions.leftFiles", { files: left.map((one) => `${one.file} (${t(LEFT_REASON[one.reason])})`).join(", ") });
}

const LEFT_REASON = {
  identical: "importSessions.leftIdentical", forced_dropped: "importSessions.leftForced", hearing_dropped: "importSessions.leftHearing",
  hearing_unused: "importSessions.leftHearingUnused", normal_unused: "importSessions.leftNormalUnused",
  unnumbered: "importSessions.leftUnnumbered", numbering_unclear: "importSessions.leftUnclear", not_listed: "importSessions.leftNotListed",
  already_held: "importSessions.leftHeld", refused: "importSessions.leftRefused",
} as const;

/** Why placing several units at once could not take this one. */
function refusalText(kind: string, detail: string): string {
  if (kind === "nothing_new") return t("importSessions.refusedNothingNew");
  if (kind === "taken") return t("importSessions.refusedTaken", { path: detail });
  if (kind === "other_type") return t("importSessions.refusedOtherType", { title: detail });
  if (kind === "no_candidate") return t("importSessions.refusedNoCandidate");
  if (kind === "weak_guess") return t("importSessions.refusedWeakGuess");
  if (kind === "blocked") return t("importSessions.refusedBlocked");
  if (kind === "no_root") return t("importSessions.refusedNoRoot");
  if (kind === "changed") return t("importSessions.refusedChanged");
  if (kind === "rules") return t("importSessions.refusedRules", { detail });
  return t("importSessions.refusedFailed", { detail });
}

function UnitRow({ sessionId, unit, categoryId: sessionCategoryId, selected, onSelect, monitor, onMonitor }: {
  sessionId: number;
  unit: ImportUnit;
  categoryId: number | null;
  selected: boolean;
  /** Absent for a unit nothing is waiting on. */
  onSelect?: () => void;
  monitor: string;
  onMonitor: (monitor: string) => void;
}) {
  const libraryLabel = useLibraryLabel();
  const categories = useCategories().data ?? [];
  const [expanded, setExpanded] = useState(false);
  const [identifying, setIdentifying] = useState(false);
  const [matching, setMatching] = useState(false);
  const queryClient = useQueryClient();
  // A Best match import routed the unit to a library of its own; the rest go where the session does.
  const categoryId = unit.category_id ?? sessionCategoryId;
  const library = useLibrary(categoryId === null ? undefined : String(categoryId));
  // Only a type whose held units are committed by hand offers Commit anyway and Identify as.
  const mediaType = useMediaTypes().find((type) => type.key === library?.media_type);
  const commitsHeld = mediaType?.commits_held_imports === true;
  // A best reading of another type cannot be confirmed here: the unit is sent to a library of that type first.
  const otherType = factsOf(unit.candidates?.[0]?.evidence).other_type;
  const otherLibraries = categories.filter((entry) => entry.media_type === otherType);
  const move = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (target: number) => {
      await ok(api.POST("/import/sessions/{id}/units/{unitId}/library", {
        params: { path: { id: sessionId, unitId: unit.id } },
        body: { category_id: target },
      }));
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["import-units", sessionId] });
      void queryClient.invalidateQueries({ queryKey: ["import-sessions"] });
    },
  });
  // Below the type's floor a guess is named by a person (Identify as), never placed as it stands.
  const topGuess = Math.max(0, ...(unit.candidates ?? []).map((candidate) => candidate.confidence));
  const guessPlaceable = unit.work_id != null || topGuess >= (mediaType?.commit_guess_floor ?? 0);
  // A candidate of the exact title and year is one click to confirm, whatever held the confidence under the floor.
  const exact = (unit.candidates ?? []).find(
    (candidate) => candidate.provider && candidate.external_id && candidate.evidence?.some((fact) => fact.kind === "exact_title_year"),
  );

  // Readings a person picks between: the unit cannot be placed as it stands.
  const partChoices = (unit.candidates ?? []).filter((candidate) => candidate.evidence?.some((fact) => fact.kind === "part_choice"));

  const commit = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (as?: IdentityChoice) => {
      await ok(api.POST("/import/sessions/{id}/units/{unitId}/commit", {
        params: { path: { id: sessionId, unitId: unit.id } },
        body: { ...(as ? { provider: as.provider, external_id: as.external_id } : {}), ...(monitor === "" ? {} : { monitor }) },
      }));
    },
    onSuccess: () => {
      setIdentifying(false);
      void queryClient.invalidateQueries({ queryKey: ["import-units", sessionId] });
      void queryClient.invalidateQueries({ queryKey: ["import-sessions"] });
    },
  });

  const unpaired = unit.decision === "QUEUE" && unit.reason === "UNPAIRED";
  const { ask, dialog } = useConfirm();
  const dismissUnpaired = useMutation({
    mutationFn: async () => {
      await ok(api.POST("/import/sessions/{id}/units/{unitId}/dismiss", { params: { path: { id: sessionId, unitId: unit.id } } }));
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["import-units", sessionId] });
      void queryClient.invalidateQueries({ queryKey: ["import-sessions"] });
    },
  });

  return (
    <div className="flex flex-col gap-1.5 px-3 py-2.5 text-xs">
      <div className={`flex flex-col gap-1 ${UNIT_COLUMNS}`}>
        <span>
          {onSelect && (
            <input type="checkbox" checked={selected} onChange={onSelect} aria-label={t("importTable.select", { name: unit.rel_path || unit.file_name || "" })} />
          )}
        </span>
        <button
          type="button"
          onClick={() => setExpanded((value) => !value)}
          aria-expanded={expanded}
          className="flex min-w-0 items-center gap-1.5 text-left focus-visible:outline-2
                     focus-visible:outline-offset-2 focus-visible:outline-accent"
        >
          {expanded ? (
            <ChevronDown aria-hidden className="size-3.5 shrink-0 text-ink-muted" />
          ) : (
            <ChevronRight aria-hidden className="size-3.5 shrink-0 text-ink-muted" />
          )}
          {unit.work_id == null && <span className="min-w-0 break-all font-mono text-ink">{unit.rel_path || unit.file_name || t("importSessions.thisFolder")}</span>}
        </button>
        <span className="flex min-w-0 flex-wrap items-center gap-1.5">
          {/* A placed unit's path leads to its item, so it stands outside the row's expand button. */}
          {unit.work_id != null && <ItemPath workId={unit.work_id} path={unit.rel_path || unit.file_name || t("importSessions.thisFolder")} className="min-w-0 break-all font-mono text-ink" />}
          {/* A person chose among several episodes: the first guess is not necessarily what was placed. */}
          {matchedAlbum(unit) && !(unit.decision === "COMMIT" && partChoices.length > 0) && <span className="min-w-0 break-words text-ink">{matchedAlbum(unit)}</span>}
          <ShapeBadge shape={unit.shape} />
          <DecisionBadge decision={unit.decision} identifying={unit.reason === "IDENTIFYING"} waiting={unit.decision === "COMMIT" && unit.work_id == null} />
          <span className="text-ink-muted">
            {unit.decision === "SKIP" || unit.confidence === 0
              ? t("importSessions.fileCount", { count: unit.file_count })
              : t("importSessions.fileCountConfidence", { count: unit.file_count, percent: Math.round(unit.confidence * 100) })}
          </span>
        </span>
        <span className="min-w-0">
          {onSelect && unit.work_id == null ? (
            <select
              aria-label={t("importBulk.library")}
              className={`${inputStyle} w-full`}
              value={categoryId ?? ""}
              disabled={move.isPending}
              onChange={(event) => event.target.value !== "" && move.mutate(Number(event.target.value))}
            >
              <option value="">{t("import.noCategoryYet")}</option>
              {categories.map((entry) => <option key={entry.id} value={entry.id}>{libraryLabel(entry)}</option>)}
            </select>
          ) : (
            <span className="text-ink-muted">{library?.name}</span>
          )}
        </span>
        <span className="text-ink-muted">{unit.quality}</span>
        <span className="text-ink-muted">{unit.languages?.join(", ")}</span>
        <span className="flex min-w-0 flex-col break-words text-ink-muted">
          {unit.reason && unit.reason !== "IDENTIFYING" && <span>{reasonText(unit.reason)}</span>}
          {clearLeadOf(unit) && <span>{t("importSessions.clearLead", clearLeadOf(unit)!)}</span>}
          {(unit.transfer_methods?.length ?? 0) > 0 && <span>{describeTransfer(unit.transfer_methods!)}</span>}
        </span>
      </div>
      <div className="flex flex-wrap items-center justify-end gap-2 empty:hidden">
        {/* Only an item the import may add has a monitoring to choose. */}
        {onSelect && unit.work_id == null && (
          <MonitorSelect value={monitor} onChange={onMonitor} empty={t("importBulk.monitorDefault")} options={mediaType?.monitor_options} />
        )}
        {commitsHeld && unit.decision === "QUEUE" && unit.reason !== "IDENTIFYING" && !otherType && !unpaired && ((unit.candidates?.length ?? 0) > 0 || unit.work_id != null) && guessPlaceable && partChoices.length === 0 && (
          <button
            type="button"
            onClick={() => commit.mutate()}
            disabled={commit.isPending}
            title={t("import.placeItAsIts")}
            className="shrink-0 rounded-md border border-border-subtle px-2 py-1 text-ink-muted hover:text-ink
                       disabled:opacity-50 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
          >
            {commit.isPending ? t("importSessions.committing")
              : unit.reason?.startsWith(UNKNOWN_ITEM) ? t("importSessions.addAndImport") : t("importSessions.commitAnyway")}
          </button>
        )}
        {commitsHeld && unit.decision === "QUEUE" && unit.reason !== "IDENTIFYING" && !guessPlaceable && !unpaired && exact !== undefined && (
          <button
            type="button"
            onClick={() => commit.mutate({ provider: exact.provider!, external_id: exact.external_id! })}
            disabled={commit.isPending}
            title={t("importSessions.confirmExactTitle")}
            className="shrink-0 rounded-md border border-accent-fill px-2 py-1 text-accent hover:bg-accent-fill hover:text-accent-ink
                       disabled:opacity-50 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
          >
            {t("importSessions.confirmExact")}
          </button>
        )}
        {commitsHeld && unit.decision === "QUEUE" && partChoices.map((choice) => (
          <button
            key={choice.external_id}
            type="button"
            onClick={() => commit.mutate({ provider: choice.provider!, external_id: choice.external_id! })}
            disabled={commit.isPending}
            className="shrink-0 rounded-md border border-accent-fill px-2 py-1 text-accent hover:bg-accent-fill hover:text-accent-ink
                       disabled:opacity-50 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
          >
            {t("importSessions.placeAs", { episode: choice.evidence?.find((fact) => fact.kind === "part_choice")?.detail ?? "" })}
          </button>
        ))}
        {unit.decision === "QUEUE" && unit.reason !== "IDENTIFYING" && otherLibraries.map((target) => (
          <button
            key={target.id}
            type="button"
            onClick={() => move.mutate(target.id)}
            disabled={move.isPending}
            title={t("importSessions.sendToExplain")}
            className="shrink-0 rounded-md border border-accent-fill px-2 py-1 text-accent hover:bg-accent-fill hover:text-accent-ink
                       disabled:opacity-50 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
          >
            {t("importSessions.sendTo", { name: target.name })}
          </button>
        ))}
        {commitsHeld && unit.decision === "QUEUE" && unit.reason !== "IDENTIFYING" && categoryId !== null && (
          <button
            type="button"
            onClick={() => setIdentifying(true)}
            title={t("import.searchForWhatThese")}
            className="shrink-0 rounded-md border border-border-subtle px-2 py-1 text-ink-muted hover:text-ink
                       focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
          >
            {t("importSessions.identifyAs")}
          </button>
        )}
        {mediaType?.pairs_held_imports && unit.decision === "QUEUE" && unit.reason !== "IDENTIFYING" && !otherType && categoryId !== null && unit.work_id == null && (
          <button
            type="button"
            onClick={() => setMatching(true)}
            className="shrink-0 rounded-md border border-border-subtle px-2 py-1 text-ink-muted hover:text-ink
                       focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
          >
            {t("importSessions.matchTracks")}
          </button>
        )}
        {unpaired && (
          <button
            type="button"
            onClick={() =>
              ask({
                title: t("importSessions.dismissUnpaired"),
                consequence: t("importSessions.dismissUnpairedConsequence", { count: unit.file_count }),
                confirmLabel: t("importSessions.dismissUnpaired"),
                run: () => dismissUnpaired.mutate(),
              })
            }
            disabled={dismissUnpaired.isPending}
            className="shrink-0 rounded-md border border-border-subtle px-2 py-1 text-ink-muted hover:text-ink
                       disabled:opacity-50 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
          >
            {t("importSessions.dismissUnpaired")}
          </button>
        )}
        {dialog}
      </div>
      {matching && categoryId !== null && (
        <ImportMatcher sessionId={sessionId} unit={unit} categoryId={categoryId} onClose={() => setMatching(false)} />
      )}
      {identifying && categoryId !== null && (
        <Dialog title={t("importSessions.identifyAs")} width="wide" onClose={() => setIdentifying(false)}>
          <IdentifyAs
            categoryId={categoryId}
            guess={queryFromPath(`${unit.rel_path}/`)}
            busy={commit.isPending}
            failed={commit.isError ? ((commit.error as { detail?: string }).detail ?? t("importSessions.thatCouldNotBePlaced")) : null}
            onPlace={(choice) => commit.mutate(choice)}
          />
        </Dialog>
      )}
      {move.isError && <span className="text-danger">{(move.error as { detail?: string }).detail ?? t("import.thatCouldNotBe2")}</span>}
      {commit.isError && <span className="text-danger">{(commit.error as { detail?: string }).detail ?? t("import.thatCouldNotBe2")}</span>}
      {expanded && (
        <div className="flex flex-col gap-1 rounded-md bg-canvas p-2 text-ink-muted">
          {unit.evidence?.signals && unit.evidence.signals.length > 0 ? (
            <ul className="flex flex-col gap-0.5">
              {unit.evidence.signals.map((signal, index) => (
                <li key={index}>
                  <span className="font-medium text-ink">{codeWords(SIGNAL_LABEL, signal.kind)}</span>
                  {signal.detail && `: ${signal.detail}`}
                </li>
              ))}
            </ul>
          ) : (
            <span>{t("import.noEvidenceRecorded")}</span>
          )}
          {unit.candidates && unit.candidates.length > 0 && (
            <div className="border-t border-border-subtle pt-1">
              <IdentificationCandidates candidates={unit.candidates} />
            </div>
          )}
        </div>
      )}
    </div>
  );
}

// The two fits of a unit placed because its match was clearly ahead.
function clearLeadOf(unit: ImportUnit): { best: string; next: string } | undefined {
  const [best, next] = factsOf(unit.candidates?.[0]?.evidence).clear_lead?.split(" ") ?? [];
  return best && next ? { best, next } : undefined;
}

// What the unit was matched to, visible without expanding: a preview that hides the album is no preview (2026-09-29).
function matchedAlbum(unit: ImportUnit): string | undefined {
  return guessName(unit.candidates?.[0]?.evidence);
}

function StateBadge({ state }: { state: ImportSession["state"] }) {
  const isTerminal = state === "DONE" || state === "FAILED" || state === "REVERTED" || state === "CANCELLED";
  return (
    <span
      className={`rounded-full border px-1.5 py-px text-[0.6875rem] ${
        state === "FAILED"
          ? "border-danger text-danger"
          : isTerminal
            ? "border-border-subtle text-ink-muted"
            : "border-accent text-accent"
      }`}
    >
      {state}
    </span>
  );
}

const SHAPE_LABEL: Record<string, MessageKey> = {
  SINGLE: "importSessions.shape.single",
  SET: "importSessions.shape.set",
  MULTI_DISC: "importSessions.shape.multiDisc",
  PACK: "importSessions.shape.pack",
};

const SIGNAL_LABEL: Record<string, MessageKey> = {
  embedded_release_id: "importSessions.signal.embeddedReleaseId",
  tag_agreement: "importSessions.signal.tagAgreement",
  disc_subfolder: "importSessions.signal.discSubfolder",
  directory_boundary: "importSessions.signal.directoryBoundary",
  track_continuity: "importSessions.signal.trackContinuity",
  disc_structure: "importSessions.signal.discStructure",
  named_release: "importSessions.signal.namedRelease",
};

/** The words for a server code; one this build has no words for reads as its code spelled out, never the raw key. */
function codeWords(labels: Record<string, MessageKey>, code: string): string {
  const key = labels[code];
  if (key) return t(key);
  const spelled = code.replaceAll("_", " ").toLowerCase();
  return spelled.charAt(0).toUpperCase() + spelled.slice(1);
}

function ShapeBadge({ shape }: { shape: ImportUnit["shape"] }) {
  return (
    <span className="rounded-full border border-border-subtle px-1.5 py-px text-[0.6875rem] text-ink-muted">
      {codeWords(SHAPE_LABEL, shape)}
    </span>
  );
}

function DecisionBadge({ decision, identifying, waiting }: { decision: ImportUnit["decision"]; identifying: boolean; waiting: boolean }) {
  return (
    <span
      className={`rounded-full border px-1.5 py-px text-[0.6875rem] ${
        decision === "COMMIT"
          ? "border-accent text-accent"
          : decision === "FAILED"
            ? "border-danger text-danger"
            : "border-border-subtle text-ink-muted"
      }`}
    >
      {identifying ? t("import.identifying") : waiting ? t("import.waitingBadge") : decision}
    </span>
  );
}

