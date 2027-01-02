import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useState } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, type MessageKey, type Vocabulary } from "@/lib/i18n";
import { invalidateWorkLists } from "@/lib/resources";
import { Button } from "@/ui/Button";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { Failed } from "@/ui/Failed";

type Pair = components["schemas"]["DuplicateWorkPair"];
type Filter = { media_type: string; category_id?: number; reason?: string };

/** The facts a suggested pair can be filtered by. */
const REASONS = [
  "cast", "studio", "runtime", "author", "same_year", "year", "release_date", "other_cast", "other_runtime",
  "other_studio", "other_tracks", "other_form", "disambiguated", "maker_name", "cast_as_title", "compilation",
] as const;

/** Merges every pair of the filter, a request at a time, until none is left or a request settles nothing. */
async function mergeEvery(filter: Filter) {
  for (;;) {
    const settled = await ok(api.POST("/duplicate-works/resolve", { body: { action: "merge", filter } }));
    if (settled.done === 0 || settled.remaining === 0) return settled;
  }
}

/** Works the sources list that may be one: merge them or keep them apart, one by one or the ticked ones together. */
export function DuplicateWorks({ mediaType, words, categoryId }: { mediaType: string; words: Vocabulary; categoryId?: number }) {
  const navigate = useNavigate();
  const { reason = "" } = useSearch({ strict: false }) as { reason?: string };
  const filter: Filter = { media_type: mediaType, category_id: categoryId, reason: reason || undefined };
  const queryClient = useQueryClient();
  const [ticked, setTicked] = useState<ReadonlyMap<number, Pair>>(new Map());
  const [confirming, setConfirming] = useState<Pair[]>();
  const pages = useInfiniteQuery({
    queryKey: ["duplicate-works", mediaType, categoryId, reason],
    initialPageParam: "",
    queryFn: ({ pageParam }) => ok(api.GET("/duplicate-works", { params: { query: { ...filter, after: pageParam || undefined, limit: 50 } } })),
    getNextPageParam: (page) => page.next_after,
  });
  const resolve = useMutation({
    meta: { handlesErrors: true },
    mutationFn: ({ action, pairs }: { action: "merge" | "separate"; pairs: Pair[] }) =>
      ok(api.POST("/duplicate-works/resolve", { body: { action, pairs: pairs.map(({ work_id, into_work_id }) => ({ work_id, into_work_id })) } })),
    onSuccess: () => {
      setTicked(new Map());
      setConfirming(undefined);
      void queryClient.invalidateQueries({ queryKey: ["duplicate-works"] });
      invalidateWorkLists(queryClient);
    },
  });
  const everything = useMutation({
    meta: { handlesErrors: true },
    mutationFn: mergeEvery,
    onSettled: () => {
      setTicked(new Map());
      void queryClient.invalidateQueries({ queryKey: ["duplicate-works"] });
      invalidateWorkLists(queryClient);
    },
  });
  const preview = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (over: Filter) => ok(api.POST("/duplicate-works/resolve", { body: { action: "merge", preview: true, filter: over } })),
  });
  const items = pages.data?.pages.flatMap((page) => page.items) ?? [];
  const total = pages.data?.pages[0]?.total ?? 0;
  if (items.length === 0 && !reason) return null;
  const toggle = (pair: Pair) => {
    const next = new Map(ticked);
    if (!next.delete(pair.work_id) && next.size < 200) next.set(pair.work_id, pair);
    setTicked(next);
  };
  const side = (id: number, title: string, year: number, lead: string, files: number) => (
    <span>
      <Link to="/works/$id/$tab" params={{ id: String(id), tab: "overview" }} className="font-medium underline">
        {year ? `${title} (${year})` : title}
      </Link>
      <span className="text-ink-muted">{[lead, t("duplicateWorks.files", { files })].filter(Boolean).map((fact) => ` · ${fact}`)}</span>
    </span>
  );
  return (
    <section className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-4">
      <h2 className="text-sm font-medium">{t("duplicateWorks.heading", { count: total, works: words.works ?? "" })}</h2>
      <p className="max-w-xl text-xs text-ink-muted">{t("duplicateWorks.intro", words)}</p>
      <div className="flex flex-wrap items-center gap-2 text-xs">
        <select
          aria-label={t("duplicateWorks.reasonFilter")}
          className="rounded-md border border-border-subtle bg-canvas px-1.5 py-0.5 text-ink"
          value={reason}
          onChange={(event) =>
            void navigate({ to: ".", replace: true, search: ((previous: Record<string, unknown>) => ({ ...previous, reason: event.target.value || undefined })) as never })
          }
        >
          <option value="">{t("duplicateWorks.reasonAny")}</option>
          {REASONS.map((each) => (
            <option key={each} value={each}>
              {t(`duplicateWorks.reason.${each}` as MessageKey)}
            </option>
          ))}
        </select>
        {total > 0 && (
          <Button busy={preview.isPending || everything.isPending} onClick={() => preview.mutate(filter)}>
            {t("duplicateWorks.mergeAll", { count: total })}
          </Button>
        )}
        <Button onClick={() => setTicked(new Map(items.slice(0, 200).map((pair) => [pair.work_id, pair])))}>{t("duplicateWorks.tickShown")}</Button>
        {ticked.size > 0 && (
          <>
            <span>{t("duplicateWorks.ticked", { count: ticked.size })}</span>
            <Button onClick={() => setConfirming([...ticked.values()])}>{t("work.merge.confirm")}</Button>
            <Button busy={resolve.isPending} onClick={() => resolve.mutate({ action: "separate", pairs: [...ticked.values()] })}>
              {t("duplicateWorks.separate")}
            </Button>
          </>
        )}
      </div>
      <ul className="flex flex-col divide-y divide-border-subtle text-sm">
        {items.map((pair) => (
          <li key={pair.work_id} className="flex flex-wrap items-center gap-2 py-2">
            <input type="checkbox" checked={ticked.has(pair.work_id)} onChange={() => toggle(pair)} aria-label={t("duplicateWorks.tick", { title: pair.title })} />
            <div className="flex min-w-0 flex-1 flex-col">
              {side(pair.work_id, pair.title, pair.year, pair.lead_name, pair.files)}
              <span className="flex flex-wrap gap-1">
                <span className="text-ink-muted">{t("duplicateWorks.into")}</span>
                {side(pair.into_work_id, pair.into_title, pair.into_year, pair.into_lead_name, pair.into_files)}
              </span>
              <span className="text-xs text-ink-muted">
                {[...(pair.version ? [t("duplicateWorks.reason.version")] : []), ...pair.reasons.map((reason) => t(`duplicateWorks.reason.${reason}` as MessageKey))].join(", ")}
              </span>
            </div>
            <Button onClick={() => setConfirming([pair])}>{t("work.merge.confirm")}</Button>
            <Button onClick={() => resolve.mutate({ action: "separate", pairs: [pair] })}>{t("duplicateWorks.separate")}</Button>
          </li>
        ))}
      </ul>
      {pages.hasNextPage && (
        <Button className="self-start" busy={pages.isFetchingNextPage} onClick={() => void pages.fetchNextPage()}>
          {t("duplicateWorks.more")}
        </Button>
      )}
      {resolve.isError && <Failed error={resolve.error} inline>{t("work.merge.failed")}</Failed>}
      {(preview.isError || everything.isError) && <Failed error={preview.error ?? everything.error} inline>{t("work.merge.failed")}</Failed>}
      {everything.data && everything.data.failed > 0 && <p className="text-xs text-danger">{t("duplicateWorks.failed", { count: everything.data.failed })}</p>}
      {preview.data && (
        <ConfirmDialog
          title={t("duplicateWorks.mergePairs", { count: preview.data.remaining })}
          consequence={t("mergeWorks.consequence", words)}
          confirmLabel={t("work.merge.confirm")}
          busy={everything.isPending}
          onCancel={() => preview.reset()}
          onConfirm={() => everything.mutate(filter, { onSettled: () => preview.reset() })}
        >
          <p className="text-xs text-ink-muted">{t("duplicateWorks.sample")}</p>
          <ul className="max-h-60 overflow-y-auto text-xs">
            {preview.data.sample.map((pair) => (
              <li key={pair.work_id}>
                {pair.title} {t("duplicateWorks.into")} {pair.into_title}
              </li>
            ))}
          </ul>
        </ConfirmDialog>
      )}
      {resolve.data && resolve.data.failed > 0 && <p className="text-xs text-danger">{t("duplicateWorks.failed", { count: resolve.data.failed })}</p>}
      {confirming && (
        <ConfirmDialog
          title={t("duplicateWorks.mergePairs", { count: confirming.length })}
          consequence={t("mergeWorks.consequence", words)}
          confirmLabel={t("work.merge.confirm")}
          busy={resolve.isPending}
          onCancel={() => setConfirming(undefined)}
          onConfirm={() => resolve.mutate({ action: "merge", pairs: confirming })}
        />
      )}
    </section>
  );
}
