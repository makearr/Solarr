import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";

import { AUTO_ROWS_KEY, useAutoRows, useStopAutoRow } from "./AutoRowDialog";

/** The rows that add by themselves and what each added, with the way back. */
export function AutoRowsDialog({ libraries, onClose }: { libraries: { category_id: number; name: string }[]; onClose: () => void }) {
  const queryClient = useQueryClient();
  const listed = useAutoRows(true);
  const stop = useStopAutoRow();
  const undo = useMutation({
    mutationFn: (id: number) => ok(api.POST("/works/{id}/remove", { params: { path: { id } }, body: { delete_files: false, exclude: false, cancel_downloads: true } })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: AUTO_ROWS_KEY }),
  });
  const rows = listed.data?.rows ?? [];
  const added = listed.data?.added ?? [];
  const nameOf = (id: number) => rows.find((row) => row.id === id)?.name ?? t("discover.auto.stoppedRow");
  return (
    <Dialog title={t("discover.auto.record")} description={t("discover.auto.recordHelp")} width="wide" onClose={onClose} closeLabel={t("action.cancel")}>
      <div className="flex flex-col gap-4 text-sm">
        {listed.isError && <p className="text-danger">{t("discover.refused")}</p>}
        {listed.data && rows.length === 0 && <p className="text-ink-muted">{t("discover.auto.noRows")}</p>}
        {rows.length > 0 && (
          <ul className="flex flex-col">
            {rows.map((row) => (
              <li key={row.id} className="flex items-center justify-between gap-3 border-b border-border-subtle py-1">
                <span>
                  {row.name}
                  <span className="ml-2 text-xs text-ink-muted">
                    {libraries.find((one) => one.category_id === row.category_id)?.name} · {t("discover.auto.limit", { count: row.per_day })}
                  </span>
                </span>
                <Button variant="ghost" onClick={() => stop.mutate(row.id!)}>{t("discover.auto.stop")}</Button>
              </li>
            ))}
          </ul>
        )}
        {added.length > 0 && (
          <ul aria-label={t("discover.auto.added")} className="flex max-h-[45vh] flex-col overflow-y-auto">
            {added.map((one) => (
              <li key={`${one.row_id}:${one.work_id}:${one.added_at}`} className="flex items-center justify-between gap-3 border-b border-border-subtle py-1">
                <span>
                  {one.held ? <Link to="/works/$id" params={{ id: String(one.work_id) }} className="text-accent">{one.title}</Link> : one.title}
                  <span className="ml-2 text-xs text-ink-muted">{nameOf(one.row_id)} · {new Date(one.added_at * 1000).toLocaleDateString()}</span>
                </span>
                {one.held ? (
                  <Button variant="ghost" disabled={undo.isPending} onClick={() => undo.mutate(one.work_id)}>{t("discover.auto.undo")}</Button>
                ) : (
                  <span className="text-xs text-ink-muted">{t("discover.auto.removed")}</span>
                )}
              </li>
            ))}
          </ul>
        )}
      </div>
    </Dialog>
  );
}
