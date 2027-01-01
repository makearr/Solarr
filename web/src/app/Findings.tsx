import { ItemPath } from "./ItemPath";
import { useEffect, useRef, useState } from "react";
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useVirtualizer } from "@tanstack/react-virtual";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, type MessageKey } from "@/lib/i18n";
import { isTyping } from "@/lib/shortcuts";
import { showToast } from "@/lib/toast";
import { problemText } from "@/lib/useNotifications";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { Button } from "@/ui/Button";
import { Chip } from "@/ui/Chip";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { EmptyState } from "@/ui/EmptyState";
import { inputStyle, labelStyle } from "@/ui/form";

import { SafeModeBanner } from "./SafeModeBanner";

type Finding = components["schemas"]["Finding"];
type Nature = components["schemas"]["FindingNature"];
type State = components["schemas"]["FindingState"];
type FixRequest = components["schemas"]["FindingsFixRequest"];
type Run = { batch: string; undo: boolean; findingId?: number };

const ROW_HEIGHT = 64;
const NATURES: readonly Nature[] = ["safe", "destructive", "review"];
const STATES: readonly State[] = ["open", "fixed", "dismissed"];
/** How often a queued run is asked whether it is over. */
const RUN_POLL_MS = 1500;

const label = (check: string) => t(`finding.${check}.label` as MessageKey);
const evidence = (finding: Finding) =>
  finding.evidence.map((fact) => t(`finding.fact.${fact.key}` as MessageKey, { value: fact.value })).join(", ");

/** The checks whose fix adds to what is there and removes no file. */
const ADDING: ReadonlySet<string> = new Set(["tags_empty", "cover_missing", "metadata_gaps"]);

/** The checks whose fix is taking a source's change over, which touches no file of anyone's. */
const ACCEPTING: ReadonlySet<string> = new Set(["title_changed", "parts_lost", "work_switched"]);

const removes = (checks: readonly { check: string }[] | undefined) =>
  (checks ?? []).some((one) => !ADDING.has(one.check) && !ACCEPTING.has(one.check));

const acceptsOnly = (checks: readonly { check: string }[] | undefined) =>
  !!checks?.length && checks.every((one) => ACCEPTING.has(one.check));

/** What confirming does, said for the kinds of fix among the chosen checks. */
const consequence = (checks: readonly string[]) =>
  [removes(checks.map((check) => ({ check }))) && t("findings.confirmConsequence"),
    checks.some((check) => ACCEPTING.has(check)) && t("findings.confirmAccept"),
    checks.includes("tags_empty") && t("findings.confirmTags"),
    checks.some((check) => check === "cover_missing" || check === "metadata_gaps") && t("findings.confirmRefresh")].filter(Boolean).join(" ");

/** What is selected: chosen rows, or every safe finding of the filter but the excluded ones, so a selection covers rows not loaded. */
interface Selection {
  allSafe: boolean;
  ids: ReadonlySet<number>;
  excluded: ReadonlySet<number>;
}
const NOTHING: Selection = { allSafe: false, ids: new Set(), excluded: new Set() };

/** Manage > Files > Findings: the library problems the checks found, with safe fixes, dismiss and undo. */
export function Findings() {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const administrator = useIsAdministrator();
  const search = useSearch({ strict: false }) as { category_id?: string | number; check?: string; group?: string; state?: string };
  const categoryId = search.category_id === undefined ? undefined : Number(search.category_id);
  const nature = NATURES.find((one) => one === search.group);
  const state = STATES.find((one) => one === search.state) ?? "open";
  const check = search.check;
  const [selection, setSelection] = useState<Selection>(NOTHING);
  const [asking, setAsking] = useState<FixRequest>();
  const [run, setRun] = useState<Run>();
  const scrollRef = useRef<HTMLDivElement>(null);
  const setSearch = (changes: Record<string, string | undefined>) => {
    setSelection(NOTHING);
    void navigate({ to: ".", replace: true, search: ((previous: Record<string, unknown>) => ({ ...previous, ...changes })) as never });
  };

  const summary = useQuery({
    queryKey: ["findings", "summary", search.category_id ?? "all"],
    queryFn: () => ok(api.GET("/library/findings/summary", { params: { query: { category_id: categoryId } } })),
  });
  const list = useInfiniteQuery({
    queryKey: ["findings", "list", search.category_id ?? "all", state, check ?? "", nature ?? ""],
    initialPageParam: "",
    queryFn: ({ pageParam }) =>
      ok(api.GET("/library/findings", { params: { query: { category_id: categoryId, state, check, nature, cursor: pageParam || undefined, limit: 100 } } })),
    getNextPageParam: (page) => page.next_cursor,
  });
  const rows: Finding[] = list.data?.pages.flatMap((page) => page.items) ?? [];
  const checks = summary.data?.checks ?? [];
  const openSafe = checks.filter((one) => one.nature === "safe" && (!check || one.key === check)).reduce((sum, one) => sum + one.open, 0);

  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: ["findings"] });
    void queryClient.invalidateQueries({ queryKey: ["files-counts"] });
  };
  const failed = (error: unknown) => showToast({ tone: "error", message: t("findings.actionFailed"), detail: problemText(error) });

  const preview = useQuery({
    queryKey: ["findings", "preview", asking],
    enabled: asking !== undefined,
    gcTime: 0,
    queryFn: () => ok(api.POST("/library/findings/fix", { body: { ...asking, preview: true } })),
  });
  const fix = useMutation({
    mutationFn: (request: FixRequest) => ok(api.POST("/library/findings/fix", { body: request })),
    onSuccess: (result) => {
      setAsking(undefined);
      setSelection(NOTHING);
      if (result.batch_id) {
        setRun({ batch: result.batch_id, undo: false });
        showToast({ message: t("findings.queued") });
      }
    },
    onError: failed,
  });
  const dismiss = useMutation({
    mutationFn: (body: components["schemas"]["FindingsDismissRequest"]) => ok(api.POST("/library/findings/dismiss", { body })),
    onSuccess: () => {
      setSelection(NOTHING);
      refresh();
    },
    onError: failed,
  });
  const undo = useMutation({
    mutationFn: (body: components["schemas"]["FindingsUndoRequest"]) => ok(api.POST("/library/findings/undo", { body })),
    onSuccess: (result, body) => {
      if (!result.batch_id) return;
      setRun({ batch: result.batch_id, undo: true, findingId: body.finding_id });
      showToast({ message: t("findings.undoQueued") });
    },
    onError: failed,
  });
  const report = useQuery({
    queryKey: ["findings-run", run],
    enabled: run !== undefined,
    refetchInterval: (query) => (query.state.data?.finished ? false : RUN_POLL_MS),
    queryFn: () =>
      ok(api.GET("/library/findings/runs/{batchId}", { params: { path: { batchId: run!.batch }, query: { undo: run!.undo, finding_id: run!.findingId } } })),
  });
  useEffect(() => {
    if (!run || !report.data?.finished) return;
    const kept = report.data.kept.map((one) => t(`findings.kept.${one.reason}` as MessageKey, { count: one.count })).join(", ");
    const done = run.undo ? "findings.undone" : "findings.done";
    const lost = run.undo ? "findings.lostUndo" : "findings.lost";
    const asked = report.data.asked > 0 ? t("findings.asked", { count: report.data.asked }) : "";
    // A run that only asked has fixed nothing, and says that instead of "Fixed 0".
    const onlyAsked = !report.data.lost && asked !== "" && report.data.done === 0;
    const leftAlone = kept ? t("findings.kept", { reasons: kept }) : "";
    showToast({
      message: onlyAsked ? asked : t(report.data.lost ? lost : done, { count: report.data.done }),
      detail: [onlyAsked ? "" : asked, leftAlone].filter(Boolean).join(" ") || undefined,
      action: !run.undo && administrator && report.data.done > 0 ? { label: t("findings.undoRun"), run: () => undo.mutate({ batch_id: run.batch }) } : undefined,
    });
    setRun(undefined);
    refresh();
    // The run is reported once, when it is first seen finished.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [report.data?.finished]);

  const chosen = (finding: Finding) =>
    selection.ids.has(finding.id) || (selection.allSafe && finding.nature === "safe" && !selection.excluded.has(finding.id));
  // With every safe finding selected, only safe rows are ticked or unticked: a filter fix carries no others.
  const locked = (finding: Finding) => selection.allSafe && finding.nature !== "safe";
  const toggle = (finding: Finding) =>
    !locked(finding) &&
    setSelection((current) => {
      const ids = new Set(current.ids);
      const excluded = new Set(current.excluded);
      if (current.allSafe && finding.nature === "safe") {
        if (!excluded.delete(finding.id)) excluded.add(finding.id);
      } else if (!ids.delete(finding.id)) ids.add(finding.id);
      return { allSafe: current.allSafe, ids, excluded };
    });
  const allSafeRequest = (excluded: ReadonlySet<number>): FixRequest => ({ category_id: categoryId, checks: check ? [check] : undefined, excluded: [...excluded] });
  const count = (selection.allSafe ? Math.max(0, openSafe - selection.excluded.size) : 0) + selection.ids.size;
  const selectedRequest = (): FixRequest => (selection.allSafe ? allSafeRequest(selection.excluded) : { ids: [...selection.ids] });

  const virtualizer = useVirtualizer({ count: rows.length, getScrollElement: () => scrollRef.current, estimateSize: () => ROW_HEIGHT, overscan: 8 });
  const onRowKey = (event: React.KeyboardEvent, finding: Finding) => {
    if (event.ctrlKey || event.metaKey || event.altKey || isTyping(event.target)) return;
    if (event.key === "f" && finding.state === "open" && finding.fixable) setAsking({ ids: [finding.id] });
    else if (event.key === "d" && finding.state === "open") dismiss.mutate({ ids: [finding.id] });
    else if (event.key === " ") toggle(finding);
    else return;
    event.preventDefault();
  };

  return (
    <div className="flex flex-col gap-3 p-3">
      <SafeModeBanner />
      <p className="text-xs text-ink-muted">{t("findings.intro")}</p>
      <p className="flex flex-wrap gap-x-3 text-xs text-ink-muted">
        {t("findings.intro.links")}
        {(["duplicates", "defective", "belongs-elsewhere"] as const).map((page) => (
          <Link key={page} to={page === "belongs-elsewhere" ? "/review/wrong-library" : `/review/${page}`} search={{ category_id: search.category_id } as never} className="underline">
            {t(`files.tab.${page}`)}
          </Link>
        ))}
      </p>
      <div className="flex flex-wrap items-end gap-3 text-sm">
        <div className="flex gap-1">
          {[undefined, ...NATURES].map((one) => (
            <Button key={one ?? "all"} variant={one === nature ? "primary" : "secondary"} aria-pressed={one === nature} onClick={() => setSearch({ group: one })}>
              {one ? t(`findings.group.${one}`) : t("findings.all")}
              <span className="ml-1.5 tabular-nums">
                {checks.filter((entry) => !one || entry.nature === one).reduce((sum, entry) => sum + entry.open, 0)}
              </span>
            </Button>
          ))}
        </div>
        <label className={labelStyle}>
          {t("findings.type")}
          <select className={inputStyle} value={check ?? ""} onChange={(event) => setSearch({ check: event.target.value || undefined })}>
            <option value="">{t("findings.anyType")}</option>
            {checks.map((one) => (
              <option key={one.key} value={one.key}>
                {label(one.key)} ({one.open})
              </option>
            ))}
          </select>
        </label>
        <label className={labelStyle}>
          {t("findings.state")}
          <select className={inputStyle} value={state} onChange={(event) => setSearch({ state: event.target.value })}>
            {STATES.map((one) => (
              <option key={one} value={one}>{t(`findings.state.${one}`)}</option>
            ))}
          </select>
        </label>
      </div>
      {state === "open" && (
        <div className="flex flex-wrap items-center gap-2 text-sm">
          <Button disabled={openSafe === 0} onClick={() => setSelection(selection.allSafe ? NOTHING : { allSafe: true, ids: new Set(), excluded: new Set() })}>
            {selection.allSafe ? t("findings.selectNone") : t("findings.selectSafe")}
          </Button>
          <span className="tabular-nums text-ink-muted">{t("findings.selected", { count })}</span>
          <span className="ml-auto flex gap-2">
            <Button disabled={count === 0} onClick={() => setAsking(selectedRequest())}>{t("findings.fixSelected")}</Button>
            <Button disabled={selection.ids.size === 0} onClick={() => dismiss.mutate({ ids: [...selection.ids] })}>{t("findings.dismiss")}</Button>
            <Button variant="primary" disabled={openSafe === 0} onClick={() => setAsking(allSafeRequest(new Set()))}>{t("findings.fixSafe")}</Button>
          </span>
        </div>
      )}
      {list.isError && <p className="text-sm text-danger">{t("findings.failed")}</p>}
      {!list.isPending && rows.length === 0 && <EmptyState title={t("findings.none")} />}
      <div ref={scrollRef} className="h-[min(65vh,44rem)] overflow-y-auto rounded-md border border-border-subtle" hidden={rows.length === 0}>
        <div role="grid" className="relative" style={{ height: virtualizer.getTotalSize() }}>
          {virtualizer.getVirtualItems().map((item) => {
            const finding = rows[item.index];
            if (!finding) return null;
            if (item.index === rows.length - 3 && list.hasNextPage && !list.isFetchingNextPage && !list.isFetchNextPageError) void list.fetchNextPage();
            return (
              <div
                key={finding.id}
                role="row"
                aria-selected={chosen(finding)}
                tabIndex={0}
                onKeyDown={(event) => onRowKey(event, finding)}
                className="absolute inset-x-0 flex items-center gap-3 border-b border-border-subtle px-3 text-sm focus-visible:outline-2 focus-visible:outline-accent"
                style={{ height: item.size, transform: `translateY(${item.start}px)` }}
              >
                {finding.state === "open" && (
                  <input type="checkbox" checked={chosen(finding)} disabled={locked(finding)} onChange={() => toggle(finding)} aria-label={finding.path} />
                )}
                <span role="gridcell" className="min-w-0 flex-1">
                  <span className="block truncate font-mono text-xs" title={finding.path}>
                    <ItemPath workId={finding.work_id} path={finding.path} />
                  </span>
                  <span className="block truncate text-xs text-ink-muted" title={evidence(finding)}>
                    {[finding.went_away && finding.resolved_at ? t("findings.wentAway", { date: new Date(finding.resolved_at * 1000).toLocaleDateString() }) : "", evidence(finding), finding.asked_at ? t("findings.askedAt", { date: new Date(finding.asked_at * 1000).toLocaleDateString() }) : ""].filter(Boolean).join(" · ")}
                  </span>
                </span>
                <span className="max-sm:hidden"><Chip tone={finding.nature === "safe" ? "danger" : finding.nature === "destructive" ? "caution" : "neutral"}>{label(finding.check)}</Chip></span>
                {finding.state === "open" && finding.fixable && <Button variant="ghost" onClick={() => setAsking({ ids: [finding.id] })}>{t(`finding.verb.${finding.action || "replace"}`)}</Button>}
                {finding.state === "open" && <Button variant="ghost" onClick={() => dismiss.mutate({ ids: [finding.id] })}>{t(finding.action === "accept" ? "findings.keepOld" : "findings.dismiss")}</Button>}
                {finding.state === "dismissed" && <Button variant="ghost" onClick={() => dismiss.mutate({ ids: [finding.id], reopen: true })}>{t("findings.reopen")}</Button>}
                {finding.state === "fixed" && finding.batch_id && <Button variant="ghost" onClick={() => undo.mutate({ finding_id: finding.id })}>{t("findings.undo")}</Button>}
              </div>
            );
          })}
        </div>
      </div>
      {asking && (
        <ConfirmDialog
          title={t(acceptsOnly(preview.data?.checks) ? "findings.confirmAcceptTitle" : "findings.confirmTitle", { count: preview.data?.total ?? 0 })}
          consequence={preview.data && preview.data.total === 0 ? t("findings.nothingToDo") : consequence(preview.data?.checks.map((one) => one.check) ?? [])}
          confirmLabel={removes(preview.data?.checks) ? t("findings.confirm")
            : acceptsOnly(preview.data?.checks) ? t("findings.confirmAcceptButton") : t("findings.confirmAdd")}
          danger={removes(preview.data?.checks)}
          busy={fix.isPending}
          disabled={!preview.data || preview.data.total === 0}
          onConfirm={() => fix.mutate(asking)}
          onCancel={() => setAsking(undefined)}
        >
          <ul className="text-sm">
            {preview.data?.checks.map((one) => (
              <li key={one.check}>
                {t(ACCEPTING.has(one.check) ? "findings.confirmAcceptLine" : "findings.confirmLine", { name: label(one.check), count: one.count })}
              </li>
            ))}
          </ul>
        </ConfirmDialog>
      )}
    </div>
  );
}
