import { ItemPath } from "./ItemPath";
import { useRef, useState } from "react";
import { useInfiniteQuery, useMutation } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { useVirtualizer } from "@tanstack/react-virtual";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { showToast } from "@/lib/toast";
import { problemText } from "@/lib/useNotifications";
import { Button } from "@/ui/Button";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { EmptyState } from "@/ui/EmptyState";

import { SafeModeBanner } from "./SafeModeBanner";

type Run = components["schemas"]["TagRun"];
type Write = components["schemas"]["TagWrite"];
type Ask = { run: Run; files?: number[]; redo: boolean; path?: string };

const RUN_HEIGHT = 44;
const WRITE_HEIGHT = 40;
/** How long the lists are read again after a restore was queued, and how often. */
const FOLLOW_MS = 20_000;
const FOLLOW_EVERY_MS = 2_000;

const when = (at: number) => new Date(at * 1000).toLocaleString();
const value = (text: string) => text.replaceAll("\u001f", "; ") || t("tagChanges.nothing");

/** Manage > Files > Tag changes: every value the tag writer changed, run by run, to be looked at and put back. */
export function TagChanges() {
  const navigate = useNavigate();
  const search = useSearch({ strict: false }) as { category_id?: string | number; run?: string; root?: string | number };
  const categoryId = search.category_id === undefined ? undefined : Number(search.category_id);
  const [asking, setAsking] = useState<Ask>();
  const [followUntil, setFollowUntil] = useState(0);
  const follow = () => (Date.now() < followUntil ? FOLLOW_EVERY_MS : false);

  const runs = useInfiniteQuery({
    queryKey: ["tag-changes", "runs", search.category_id ?? "all"],
    initialPageParam: "",
    refetchInterval: follow,
    queryFn: ({ pageParam }) => ok(api.GET("/library/tags/changes", { params: { query: { category_id: categoryId, cursor: pageParam || undefined } } })),
    getNextPageParam: (page) => page.next_cursor,
  });
  const rows: Run[] = runs.data?.pages.flatMap((page) => page.items) ?? [];
  const week = runs.data?.pages[0];
  const open = rows.find((run) => run.run_id === search.run && run.root_folder_id === Number(search.root));
  const writes = useInfiniteQuery({
    queryKey: ["tag-changes", "writes", search.run ?? "", search.root ?? ""],
    enabled: open !== undefined,
    initialPageParam: "",
    refetchInterval: follow,
    queryFn: ({ pageParam }) =>
      ok(api.GET("/library/tags/changes/{runId}", {
        params: { path: { runId: search.run! }, query: { root_folder_id: Number(search.root), cursor: pageParam || undefined } },
      })),
    getNextPageParam: (page) => page.next_cursor,
  });
  const changes: Write[] = writes.data?.pages.flatMap((page) => page.items) ?? [];

  const restore = useMutation({
    mutationFn: (ask: Ask) =>
      ok(api.POST("/library/tags/changes/{runId}/restore", {
        params: { path: { runId: ask.run.run_id } },
        body: { root_folder_id: ask.run.root_folder_id, media_object_ids: ask.files, redo: ask.redo },
        parseAs: "text",
      })),
    onSuccess: () => {
      setAsking(undefined);
      setFollowUntil(Date.now() + FOLLOW_MS);
      showToast({ message: t("tagChanges.queued") });
    },
    onError: (error) => showToast({ tone: "error", message: t("tagChanges.failed"), detail: problemText(error) }),
  });

  const runScroll = useRef<HTMLDivElement>(null);
  const writeScroll = useRef<HTMLDivElement>(null);
  const runRows = useVirtualizer({ count: rows.length, getScrollElement: () => runScroll.current, estimateSize: () => RUN_HEIGHT, overscan: 8 });
  const writeRows = useVirtualizer({ count: changes.length, getScrollElement: () => writeScroll.current, estimateSize: () => WRITE_HEIGHT, overscan: 8 });
  const show = (run: Run) =>
    void navigate({ to: ".", replace: true, search: ((previous: Record<string, unknown>) => ({ ...previous, run: run.run_id, root: run.root_folder_id })) as never });
  // What the dialog names: the values the chosen files would get back, as far as they are loaded.
  const affected = asking
    ? changes.filter((one) => one.undone === asking.redo && (!asking.files || asking.files.includes(one.media_object_id)))
    : [];

  return (
    <div className="page-body flex flex-col gap-3">
      <h1 className="sr-only">{t("files.tab.tag-changes")}</h1>
      <SafeModeBanner />
      <p className="text-xs text-ink-muted">{t("tagChanges.intro")}</p>
      {week && <p className="text-sm">{t("tagChanges.week", { count: week.week_fields, files: week.week_files })}</p>}
      {runs.isError && <p className="text-sm text-danger">{t("tagChanges.failed")}</p>}
      {!runs.isPending && rows.length === 0 && <EmptyState title={t("tagChanges.none")} />}
      <div ref={runScroll} className="max-h-[30vh] overflow-y-auto rounded-md border border-border-subtle" hidden={rows.length === 0}>
        <ul className="relative" style={{ height: runRows.getTotalSize() }}>
          {runRows.getVirtualItems().map((item) => {
            const run = rows[item.index];
            if (!run) return null;
            if (item.index === rows.length - 3 && runs.hasNextPage && !runs.isFetchingNextPage) void runs.fetchNextPage();
            return (
              <li key={run.id} className="absolute inset-x-0 flex items-center gap-3 border-b border-border-subtle px-3 text-sm" style={{ height: item.size, transform: `translateY(${item.start}px)` }}>
                <button type="button" className="min-w-0 flex-1 truncate text-left hover:underline" aria-expanded={run === open} onClick={() => show(run)}>
                  {when(run.at)} · {t(`tagChanges.kind.${run.kind}`)} · {t("tagChanges.counts", { count: run.fields, files: run.files })} · {run.root_folder}
                </button>
                {run.undone > 0 && <span className="text-xs text-ink-muted">{t("tagChanges.undoneCount", { count: run.undone })}</span>}
                {run.undone < run.fields && (
                  <Button variant="ghost" onClick={() => { show(run); setAsking({ run, redo: false }); }}>{t("tagChanges.undoRun")}</Button>
                )}
              </li>
            );
          })}
        </ul>
      </div>
      <div ref={writeScroll} className="h-[min(45vh,32rem)] overflow-y-auto rounded-md border border-border-subtle" hidden={!open}>
        <ul className="relative" style={{ height: writeRows.getTotalSize() }}>
          {writeRows.getVirtualItems().map((item) => {
            const one = changes[item.index];
            if (!one || !open) return null;
            if (item.index === changes.length - 3 && writes.hasNextPage && !writes.isFetchingNextPage) void writes.fetchNextPage();
            const first = changes[item.index - 1]?.media_object_id !== one.media_object_id;
            // A removed picture cannot be put back from the log.
            const redo = one.undone && one.field !== "cover";
            return (
              <li key={one.id} className="absolute inset-x-0 flex items-center gap-3 border-b border-border-subtle px-3 text-xs" style={{ height: item.size, transform: `translateY(${item.start}px)` }}>
                <span className="w-2/5 truncate font-mono">{first && <ItemPath workId={one.work_id} path={one.path} />}</span>
                <span className="w-28 truncate text-ink-muted">{one.field}</span>
                <span className="min-w-0 flex-1 truncate">
                  {one.field === "cover" ? t("tagChanges.cover") : `${value(one.before)} → ${value(one.after)}`}
                </span>
                {one.undone && <span className="text-ink-muted">{t("tagChanges.undone")}</span>}
                {one.replaced && <span className="text-ink-muted">{t("tagChanges.replaced")}</span>}
                {first && !one.replaced && <Button variant="ghost" onClick={() => setAsking({ run: open, files: [one.media_object_id], redo, path: one.path })}>
                  {redo ? t("tagChanges.redoFile") : t("tagChanges.undoFile")}
                </Button>}
              </li>
            );
          })}
        </ul>
      </div>
      {asking && (
        <ConfirmDialog
          title={t(asking.redo ? "tagChanges.redoTitle" : "tagChanges.undoTitle")}
          consequence={t(asking.redo ? "tagChanges.redoConsequence" : "tagChanges.undoConsequence")}
          confirmLabel={t(asking.redo ? "tagChanges.redo" : "tagChanges.undo")}
          busy={restore.isPending}
          onConfirm={() => restore.mutate(asking)}
          onCancel={() => setAsking(undefined)}
        >
          <p className="text-sm">{asking.path ?? t("tagChanges.counts", { count: asking.run.fields - asking.run.undone, files: asking.run.files })}</p>
          <ul className="max-h-40 overflow-y-auto text-xs">
            {affected.slice(0, 50).map((one) => (
              <li key={one.id} className="truncate">
                {one.field}: {one.field === "cover" ? t("tagChanges.cover") : asking.redo ? `${value(one.before)} → ${value(one.after)}` : `${value(one.after)} → ${value(one.before)}`}
              </li>
            ))}
          </ul>
        </ConfirmDialog>
      )}
    </div>
  );
}
