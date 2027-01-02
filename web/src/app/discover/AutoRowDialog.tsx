import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";
import { inputStyle, labelStyle } from "@/ui/form";

import type { OwnRow } from "./pageRows";
import { PreviewList } from "./PreviewList";

type AutoRow = components["schemas"]["DiscoverAutoRow"];

export const AUTO_ROWS_KEY = ["discover-auto-rows"];

export function useAutoRows(enabled: boolean) {
  return useQuery({ queryKey: AUTO_ROWS_KEY, queryFn: () => ok(api.GET("/settings/discover/rows")), enabled });
}

export function useStopAutoRow() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (id: number) => ok(api.DELETE("/settings/discover/rows/{id}", { params: { path: { id } } })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: AUTO_ROWS_KEY }),
  });
}

// The server answers a filter's fields in its own order.
const sameFilter = (filter: object) => JSON.stringify(Object.entries(filter).sort(([a], [b]) => a.localeCompare(b)));

/** Lets one own row add its new matches to its library. Saving waits for a preview of exactly what is saved. */
export function AutoRowDialog({ row, library, stored, onClose }: { row: OwnRow; library: string; stored: AutoRow | undefined; onClose: () => void }) {
  const queryClient = useQueryClient();
  const [perDay, setPerDay] = useState(stored?.per_day ?? 3);
  const [minRating, setMinRating] = useState(stored?.min_rating ?? 0);
  const [search, setSearch] = useState(stored?.search ?? false);
  const body: AutoRow = { id: stored?.id, category_id: row.category_id, name: row.name, row_key: row.id, filter: row.filter, per_day: perDay, min_rating: minRating, search };
  const preview = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (asked: AutoRow) => ok(api.POST("/settings/discover/rows/preview", { body: asked })),
  });
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.PUT("/settings/discover/rows", { body })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: AUTO_ROWS_KEY });
      onClose();
    },
  });
  const stop = useStopAutoRow();
  const previewed = preview.data !== undefined && JSON.stringify(preview.variables) === JSON.stringify(body);
  const failed = (preview.error ?? save.error) as { detail?: string } | null;
  const changed = stored !== undefined && sameFilter(stored.filter) !== sameFilter(row.filter);
  return (
    <Dialog
      title={t("discover.auto.title", { name: row.name })}
      description={t("discover.auto.help", { library })}
      width="wide"
      onClose={onClose}
      closeLabel={t("action.cancel")}
      actions={
        <>
          {stored?.id !== undefined && <Button variant="ghost" busy={stop.isPending} onClick={() => stop.mutate(stored.id!, { onSuccess: onClose })}>{t("discover.auto.stop")}</Button>}
          <Button variant="ghost" onClick={onClose}>{t("action.cancel")}</Button>
          <Button busy={preview.isPending} onClick={() => preview.mutate(body)}>{t("discover.auto.preview")}</Button>
          <Button variant="primary" disabled={!previewed} busy={save.isPending} onClick={() => save.mutate()}>{t("discover.auto.save")}</Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        {changed && <p className="text-xs text-ink-muted">{t("discover.auto.changed")}</p>}
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <label className={labelStyle}>
            <span>{t("discover.auto.perDay")}</span>
            <input type="number" min={1} max={100} value={perDay} onChange={(event) => setPerDay(Number(event.target.value))} className={inputStyle} />
            <span className="text-xs text-ink-muted">{t("discover.auto.perDayHelp")}</span>
          </label>
          <label className={labelStyle}>
            <span>{t("discover.minRating")}</span>
            <input type="number" min={0} max={10} step={0.1} value={minRating} onChange={(event) => setMinRating(Number(event.target.value))} className={inputStyle} />
            <span className="text-xs text-ink-muted">{t("discover.auto.minRatingHelp")}</span>
          </label>
        </div>
        <label className="flex items-start gap-2 text-sm">
          <input type="checkbox" checked={search} onChange={(event) => setSearch(event.target.checked)} />
          <span className="flex flex-col">
            {t("discover.auto.search")}
            <span className="text-xs text-ink-muted">{t("discover.auto.searchHelp")}</span>
          </span>
        </label>
        {failed && <p className="text-sm text-danger">{failed.detail ?? t("discover.refused")}</p>}
        {previewed && <PreviewList data={preview.data!} empty="discover.auto.nothing" />}
      </div>
    </Dialog>
  );
}
