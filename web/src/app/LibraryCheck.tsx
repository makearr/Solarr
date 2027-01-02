import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useParams } from "@tanstack/react-router";
import { useMemo, useRef, useState } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { t } from "@/lib/i18n";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { useMediaTypes } from "@/lib/useMediaTypes";
import { Button } from "@/ui/Button";
import { EmptyState } from "@/ui/EmptyState";

import { VirtualWall } from "./VirtualWall";
import { LibraryMoveDialog, type MoveSubject } from "./work/LibraryMoveDialog";

type Misplaced = components["schemas"]["MisplacedWork"];

/** What in this library belongs in another by the libraries' rules, to move or copy there, and the kinds of library
 *  some of it asks for that do not exist yet (plan 10-libraries L5). */
export function LibraryCheck() {
  const { categoryId } = useParams({ strict: false }) as { categoryId: string };
  return <LibraryCheckBody id={Number(categoryId)} />;
}

/** One row of the check, flattened so the list can be virtualised: a missing kind, a group's heading or one work. */
type CheckRow =
  | { key: string; kind: "missing"; missing: components["schemas"]["MissingKind"] }
  | { key: string; kind: "group"; works: Misplaced[] }
  | { key: string; kind: "work"; work: Misplaced };

const CHECK_ROW_ESTIMATE = 40;
/** The most works one request may decide on. */
const KEEP_BATCH = 500;

/** The works told to be in the right library, each with a way back. */
function KeptDecisions({ id }: { id: number }) {
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const kept = useInfiniteQuery({
    queryKey: ["library-kept", id],
    enabled: open,
    initialPageParam: "",
    queryFn: ({ pageParam }) => ok(api.GET("/categories/{id}/check/keep", { params: { path: { id }, query: { cursor: pageParam || undefined, limit: 100 } } })),
    getNextPageParam: (page) => page.next_cursor,
  });
  const takeBack = useMutation({
    mutationFn: async (workId: number) => {
      await ok(api.POST("/categories/{id}/check/keep", { params: { path: { id } }, body: { work_ids: [workId], keep: false } }));
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["library-kept"] });
      void queryClient.invalidateQueries({ queryKey: ["library-check"] });
    },
  });
  const entries = kept.data?.pages.flatMap((page) => page.items) ?? [];
  return (
    <details onToggle={(event) => setOpen(event.currentTarget.open)} className="text-xs text-ink-muted">
      <summary className="cursor-pointer">{t("libraryCheck.decisions")}</summary>
      {kept.isSuccess && entries.length === 0 && <p className="mt-1">{t("libraryCheck.noDecisions")}</p>}
      {kept.isError && <p className="mt-1 text-danger">{t("libraryCheck.failed")}</p>}
      <VirtualWall
        items={entries}
        itemKey={(entry) => String(entry.work_id)}
        estimate={26}
        gap={4}
        maxHeight="16rem"
        onNearEnd={() => {
          if (kept.hasNextPage && !kept.isFetchingNextPage && !kept.isFetchNextPageError) void kept.fetchNextPage();
        }}
        render={(entry) => (
          <div className="flex items-center gap-2">
            <Link to="/library/$categoryId/works/$workId" params={{ categoryId: String(entry.category_id), workId: String(entry.work_id) }} className="text-ink hover:underline">
              {entry.title}
            </Link>
            <span>{new Date(entry.kept_at).toLocaleDateString()}</span>
            <Button variant="ghost" busy={takeBack.isPending && takeBack.variables === entry.work_id} onClick={() => takeBack.mutate(entry.work_id)}>
              {t("libraryCheck.takeBack")}
            </Button>
          </div>
        )}
      />
    </details>
  );
}

function checkRows(check: components["schemas"]["LibraryCheck"]): CheckRow[] {
  const groups = new Map<string, Misplaced[]>();
  for (const work of check.misplaced) {
    const key = `${work.from_category_id}:${work.suggestion.category_id}`;
    const group = groups.get(key);
    if (group) group.push(work);
    else groups.set(key, [work]);
  }
  const rows: CheckRow[] = check.missing_kinds.map((missing) => ({ key: `missing:${missing.media_type}:${missing.kind}`, kind: "missing", missing }));
  for (const [key, works] of groups) {
    rows.push({ key: `group:${key}`, kind: "group", works });
    for (const work of works) rows.push({ key: `work:${work.work_id}`, kind: "work", work });
  }
  return rows;
}

export function LibraryCheckBody({ id }: { id: number }) {
  const administrator = useIsAdministrator();
  const queryClient = useQueryClient();
  const mediaTypes = useMediaTypes();
  const check = useQuery({
    queryKey: ["library-check", id],
    queryFn: () => ok(api.GET("/categories/{id}/check", { params: { path: { id } } })),
    // The server answers from its last check and computes a new one in the background: ask again until it has.
    refetchInterval: (query) => (query.state.data?.checking ? 4000 : false),
  });
  const [chosen, setChosen] = useState<ReadonlySet<number>>(new Set());
  const keep = useMutation({
    mutationFn: async (workIds: readonly number[]) => {
      for (let at = 0; at < workIds.length; at += KEEP_BATCH) {
        await ok(api.POST("/categories/{id}/check/keep", { params: { path: { id } }, body: { work_ids: workIds.slice(at, at + KEEP_BATCH) } }));
      }
    },
    onSettled: () => {
      setChosen(new Set());
      void queryClient.invalidateQueries({ queryKey: ["library-check"] });
      void queryClient.invalidateQueries({ queryKey: ["library-kept"] });
      void queryClient.invalidateQueries({ queryKey: ["files-counts"] });
    },
  });
  const choose = (ids: readonly number[], on: boolean) => {
    const next = new Set(chosen);
    for (const one of ids) {
      if (on) next.add(one);
      else next.delete(one);
    }
    setChosen(next);
  };
  // Asks the server to compute a new check, and shows its answer (the old lists, "checking") at once.
  const recheck = useMutation({
    mutationFn: () => ok(api.GET("/categories/{id}/check", { params: { path: { id }, query: { refresh: true } } })),
    onSuccess: (fresh) => queryClient.setQueryData(["library-check", id], fresh),
  });
  const [moving, setMoving] = useState<{ subject: MoveSubject; mediaType: string; from: number; to: number }>();
  const scrollRef = useRef<HTMLDivElement>(null);
  const rows = useMemo(() => (check.data ? checkRows(check.data) : []), [check.data]);
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => CHECK_ROW_ESTIMATE,
    getItemKey: (index) => rows[index]?.key ?? index,
    overscan: 8,
  });

  if (check.isLoading) return <p className="p-6 text-sm text-ink-muted">{t("libraryCheck.checking")}</p>;
  if (check.error !== null || !check.data || check.data.failed === true) return <p className="p-6 text-sm text-danger">{t("libraryCheck.failed")}</p>;
  const typeName = (mediaType: string) => mediaTypes.find((info) => info.key === mediaType)?.work.many.toLowerCase() ?? mediaType;
  const waiting = check.data.checked_at === undefined;
  // Only what is still listed counts: a work moved since it was ticked is gone from the check.
  const ticked = check.data.misplaced.filter((work) => chosen.has(work.work_id)).map((work) => work.work_id);

  return (
    <div className="flex flex-col gap-2 p-4">
      <p className="text-xs text-ink-muted">
        {waiting
          ? t("libraryCheck.firstCheck")
          : t("libraryCheck.checkedAt", { time: new Date(check.data.checked_at ?? 0).toLocaleString() })}
        {check.data.checking && !waiting && ` ${t("libraryCheck.recomputing")}`}
        {administrator && !check.data.checking && (
          <button
            type="button"
            className="ml-2 text-accent hover:underline"
            disabled={recheck.isPending}
            onClick={() => recheck.mutate()}
          >
            {t("libraryCheck.checkAgain")}
          </button>
        )}
      </p>
      {administrator && ticked.length > 0 && (
        <div className="flex flex-wrap items-center gap-2 rounded-md border border-border-subtle bg-surface px-3 py-2 text-xs">
          <span className="font-medium">{t("libraryCheck.selected", { count: ticked.length })}</span>
          <Button busy={keep.isPending} onClick={() => keep.mutate(ticked)}>{t("libraryCheck.rightLibrary")}</Button>
          <Button variant="ghost" onClick={() => setChosen(new Set())}>{t("transcode.files.clear")}</Button>
        </div>
      )}
      {!waiting && rows.length === 0 && (
        <EmptyState title={t("libraryCheck.allBelong")} hint={t("libraryCheck.eachLibrarySRulesIts")} />
      )}
      {rows.length > 0 && (
        <div ref={scrollRef} className="max-h-[70vh] overflow-y-auto">
          <div className="relative w-full" style={{ height: virtualizer.getTotalSize() }}>
            {virtualizer.getVirtualItems().map((item) => {
              const row = rows[item.index];
              if (!row) return null;
              return (
                <div key={row.key} ref={virtualizer.measureElement} data-index={item.index} className="absolute left-0 top-0 w-full" style={{ transform: `translateY(${item.start}px)` }}>
                  {row.kind === "missing" && (
                    <div className="mb-2 flex flex-wrap items-center gap-2 rounded-md border border-border-subtle bg-surface p-3 text-sm">
                      <span>
                        {t("libraryCheck.noLabelLibraryForMedia", { label: row.missing.label, media_type: typeName(row.missing.media_type), works: row.missing.works })}
                      </span>
                      {administrator && (
                        <Link to="/settings/libraries" className="ml-auto text-accent hover:underline">
                          {t("libraryCheck.addALabelLibrary", { label: row.missing.label })}
                        </Link>
                      )}
                    </div>
                  )}
                  {row.kind === "group" && (
                    <div className="flex flex-wrap items-center gap-2 pb-1 pt-3">
                      {administrator && (
                        <input
                          type="checkbox"
                          aria-label={t("libraryCheck.selectGroup", { name: row.works[0]?.suggestion.name ?? "" })}
                          checked={row.works.every((work) => chosen.has(work.work_id))}
                          onChange={(event) => choose(row.works.map((work) => work.work_id), event.target.checked)}
                        />
                      )}
                      <h2 className="text-sm font-semibold">
                        {t("libraryCheck.in", { count: row.works.length, name: row.works[0]?.suggestion.name ?? "" })}
                      </h2>
                      {administrator && (
                        <Button
                          onClick={() => setMoving({
                            subject: { selection: { ids: row.works.map((work) => work.work_id) }, count: row.works.length },
                            mediaType: row.works[0]?.media_type ?? "", from: row.works[0]?.from_category_id ?? id, to: row.works[0]?.suggestion.category_id ?? id,
                          })}
                        >
                          {t("libraryCheck.moveOrCopyAll")}
                        </Button>
                      )}
                    </div>
                  )}
                  {row.kind === "work" && (
                    <div className="flex flex-wrap items-center gap-2 border-x border-b border-border-subtle px-3 py-1.5 text-sm">
                      {administrator && (
                        <input type="checkbox" aria-label={t("libraryCheck.select", { title: row.work.title })} checked={chosen.has(row.work.work_id)} onChange={(event) => choose([row.work.work_id], event.target.checked)} />
                      )}
                      <Link
                        to="/library/$categoryId/works/$workId"
                        params={{ categoryId: String(row.work.from_category_id), workId: String(row.work.work_id) }}
                        className="font-medium hover:underline"
                      >
                        {row.work.title}
                      </Link>
                      <span className="text-xs text-ink-muted">{row.work.suggestion.reason}</span>
                      {administrator && (
                        <button
                          type="button"
                          disabled={keep.isPending}
                          onClick={() => keep.mutate([row.work.work_id])}
                          className="ml-auto text-xs text-ink-muted hover:text-ink"
                        >
                          {t("libraryCheck.rightLibrary")}
                        </button>
                      )}
                      {administrator && (
                        <button
                          type="button"
                          onClick={() => setMoving({ subject: { workId: row.work.work_id, title: row.work.title }, mediaType: row.work.media_type, from: row.work.from_category_id, to: row.work.suggestion.category_id })}
                          className="text-xs text-ink-muted hover:text-ink"
                        >
                          {t("libraryCheck.move")}
                        </button>
                      )}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        </div>
      )}
      {administrator && <KeptDecisions id={id} />}
      {moving && (
        <LibraryMoveDialog
          subject={moving.subject}
          mediaType={moving.mediaType}
          fromLibraryId={moving.from}
          initialTarget={moving.to}
          onClose={() => setMoving(undefined)}
          onDone={() => {
            setMoving(undefined);
            recheck.mutate();
          }}
        />
      )}
    </div>
  );
}
