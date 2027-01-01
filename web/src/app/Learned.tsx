import { useRef } from "react";
import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { useVirtualizer } from "@tanstack/react-virtual";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, tOr, type MessageKey } from "@/lib/i18n";
import { useCategories } from "@/lib/resources";
import { Button } from "@/ui/Button";
import { ReadFailed } from "@/ui/Failed";
import { PageHeader } from "@/ui/PageHeader";
import { RemoveButton } from "@/ui/RemoveButton";
import { inputStyle, labelStyle } from "@/ui/form";

type Rule = components["schemas"]["LearnedRule"];
type State = Rule["state"];

const KEY = ["learned-rules"];
const STATES: State[] = ["suggested", "active", "refused"];
const ROW_HEIGHT = 96;

export type LearnedSearch = { state?: State; library?: number; q?: string };

/** What a rule says, as a message key: a name that is or is not a title, or a preferred source. */
export function ruleSentence(rule: Pick<Rule, "kind" | "refuses" | "convention" | "part_group">): MessageKey {
  if (rule.kind === "numbering") return rule.part_group === undefined ? "learned.says.numberingUngrouped" : "learned.says.numbering";
  if (rule.kind === "alias") return "learned.says.alias";
  if (rule.kind === "provider") {
    if (rule.convention === "dated") return "learned.says.providerDated";
    if (rule.convention === "numbered") return "learned.says.providerNumbered";
    return rule.convention === "titled" ? "learned.says.providerTitled" : "learned.says.provider";
  }
  if (rule.kind === "pattern") return rule.refuses ? "learned.says.patternNot" : "learned.says.pattern";
  return rule.refuses ? "learned.says.nameNot" : "learned.says.name";
}

/** Settings > Learned: every correction Solarr keeps, to undo, and the wider rules it asks about. */
export function Learned() {
  const navigate = useNavigate();
  const search = useSearch({ strict: false }) as LearnedSearch;
  const categories = useCategories();
  const queryClient = useQueryClient();
  const set = (next: LearnedSearch) =>
    void navigate({ to: "/settings/learned", search: (old) => ({ ...old, ...next }) as never, replace: true });
  const list = useInfiniteQuery({
    queryKey: [...KEY, search.state ?? "", search.library ?? 0, search.q ?? ""],
    initialPageParam: 0,
    queryFn: ({ pageParam }) =>
      ok(api.GET("/learned-rules", {
        params: { query: { state: search.state, category_id: search.library, q: search.q || undefined, before: pageParam || undefined } },
      })),
    getNextPageParam: (last) => last.next,
  });
  const changed = () => void queryClient.invalidateQueries({ queryKey: KEY });
  const undo = useMutation({
    mutationFn: (id: number) => ok(api.DELETE("/learned-rules/{id}", { params: { path: { id } } })),
    onSuccess: changed,
  });
  const answer = useMutation({
    mutationFn: ({ id, confirm }: { id: number; confirm: boolean }) =>
      ok(api.POST("/learned-rules/{id}/answer", { params: { path: { id } }, body: { confirm } })),
    onSuccess: changed,
  });
  const rows = list.data?.pages.flatMap((page) => page.rules) ?? [];
  const scrollRef = useRef<HTMLDivElement>(null);
  const virtualizer = useVirtualizer({ count: rows.length, getScrollElement: () => scrollRef.current, estimateSize: () => ROW_HEIGHT, overscan: 8 });
  const libraryName = (id: number | undefined) =>
    id === undefined ? t("learned.everyLibrary") : categories.data?.find((category) => category.id === id)?.name ?? t("learned.goneLibrary");

  return (
    <div className="page-body flex h-full flex-col gap-3">
      <header className="flex flex-col gap-1">
        <PageHeader title={t("learned.title")} />
        <p className="text-sm text-ink-muted">{t("learned.intro")}</p>
      </header>
      <div className="flex flex-wrap gap-3">
        <label className={labelStyle}>
          {t("learned.state")}
          <select className={inputStyle} value={search.state ?? ""} onChange={(event) => set({ state: (event.target.value || undefined) as State | undefined })}>
            <option value="">{t("learned.anyState")}</option>
            {STATES.map((state) => <option key={state} value={state}>{tOr(`learned.states.${state}`, state)}</option>)}
          </select>
        </label>
        <label className={labelStyle}>
          {t("learned.library")}
          <select className={inputStyle} value={search.library ?? 0} onChange={(event) => set({ library: Number(event.target.value) || undefined })}>
            <option value={0}>{t("learned.anyLibrary")}</option>
            {categories.data?.map((category) => <option key={category.id} value={category.id}>{category.name}</option>)}
          </select>
        </label>
        <label className={labelStyle}>
          {t("learned.find")}
          <input className={inputStyle} type="search" value={search.q ?? ""} onChange={(event) => set({ q: event.target.value || undefined })} />
        </label>
      </div>
      <ReadFailed error={list.error} />
      {list.data && rows.length === 0 && (
        <p className="rounded-lg border border-border-subtle bg-surface p-3 text-sm text-ink-muted">{t("learned.none")}</p>
      )}
      <div ref={scrollRef} className="min-h-0 flex-1 overflow-y-auto">
        <ul className="relative" style={{ height: virtualizer.getTotalSize() }}>
          {virtualizer.getVirtualItems().map((item) => {
            const rule = rows[item.index];
            if (!rule) return null;
            return (
              <li
                key={rule.id}
                ref={virtualizer.measureElement}
                data-index={item.index}
                className="absolute inset-x-0 top-0 pb-2"
                style={{ transform: `translateY(${item.start}px)` }}
              >
                <div className="flex flex-wrap items-center gap-2 rounded-lg border border-border-subtle bg-surface p-3">
                  <div className="min-w-0 flex-1">
                    <p className="break-words text-sm">
                      {t(ruleSentence(rule), { name: rule.kind === "pattern" ? rule.key ?? rule.name : rule.name, title: rule.title, season: rule.part_group ?? 0, episode: rule.part ?? 0 })}
                    </p>
                    <p className="text-xs text-ink-muted">
                      {[
                        libraryName(rule.category_id),
                        tOr(`learned.origin.${rule.origin}`, rule.origin),
                        new Date(rule.created_at).toLocaleDateString(),
                        t("learned.applied", { count: rule.applied }),
                      ].join(" · ")}
                    </p>
                  </div>
                  {rule.work_id !== undefined && (
                    <Button onClick={() => void navigate({ to: "/works/$id", params: { id: String(rule.work_id) } })}>{t("learned.open")}</Button>
                  )}
                  {rule.state === "suggested" ? (
                    <>
                      <Button variant="primary" disabled={answer.isPending} onClick={() => answer.mutate({ id: rule.id, confirm: true })}>{t("learned.confirm")}</Button>
                      <Button disabled={answer.isPending} onClick={() => answer.mutate({ id: rule.id, confirm: false })}>{t("learned.refuse")}</Button>
                    </>
                  ) : (
                    <>
                      {rule.state === "refused" && <span className="text-xs text-warn">{t("learned.states.refused")}</span>}
                      <RemoveButton
                        aria-label={t("learned.undoLabel", { name: rule.name })}
                        confirm={{ title: t("learned.undoTitle"), body: t("learned.undoBody") }}
                        onClick={() => undo.mutate(rule.id)}
                        disabled={undo.isPending}
                      />
                    </>
                  )}
                </div>
              </li>
            );
          })}
        </ul>
        {list.hasNextPage && (
          <Button onClick={() => void list.fetchNextPage()} disabled={list.isFetchingNextPage}>{t("learned.more")}</Button>
        )}
      </div>
    </div>
  );
}
