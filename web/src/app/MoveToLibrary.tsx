import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { formatBytes } from "@/lib/format";


type Move = components["schemas"]["UnidentifiedMove"];

/** Carries a queued file into a library its folder does not belong to: preview first, then one move. */
export function MoveToLibrary({ mediaObjectId, libraries, suggested, onMoved }: {
  mediaObjectId: number;
  libraries: { id: number; name: string }[];
  /** The library the file reads as, when one of them is. */
  suggested: number | undefined;
  onMoved: () => void;
}) {
  const queryClient = useQueryClient();
  const [picked, setPicked] = useState<number>();
  const categoryId = picked ?? suggested;

  const move = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (body: { category_id: number; root_folder_id?: number; preview: boolean }) =>
      ok(api.POST("/library/unidentified/{mediaObjectId}/move", { params: { path: { mediaObjectId } }, body })),
    onSuccess: (result: Move) => {
      if (!result.started) return;
      void queryClient.invalidateQueries({ queryKey: ["unidentified"] });
      onMoved();
    },
  });
  const plan = move.data;

  return (
    <section aria-label={t("moveToLibrary.title")} className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-3 text-xs">
      <div className="flex flex-wrap items-center gap-2">
        <label className="flex items-center gap-1.5 text-ink">
          {t("moveToLibrary.title")}
          <select
            value={categoryId ?? ""}
            onChange={(event) => { move.reset(); setPicked(event.target.value === "" ? undefined : Number(event.target.value)); }}
            className="rounded-md border border-border-subtle bg-surface px-2 py-0.5"
          >
            <option value="">{t("moveToLibrary.choose")}</option>
            {libraries.map((entry) => <option key={entry.id} value={entry.id}>{entry.name}</option>)}
          </select>
        </label>
        <button
          type="button"
          disabled={categoryId === undefined || move.isPending}
          onClick={() => move.mutate({ category_id: categoryId!, preview: true })}
          className="rounded-md border border-border-subtle px-2 py-0.5 text-ink-muted hover:text-ink disabled:opacity-50"
        >
          {t("moveToLibrary.preview")}
        </button>
      </div>
      {move.isError && <p className="text-danger">{(move.error as { detail?: string }).detail ?? t("moveToLibrary.failed")}</p>}
      {plan !== undefined && (
        <div className="flex flex-col gap-1.5">
          {plan.roots.length > 1 && (
            <label className="flex items-center gap-1.5 text-ink">
              {t("moveToLibrary.rootFolder")}
              <select
                value={plan.root_folder_id}
                onChange={(event) => move.mutate({ category_id: categoryId!, root_folder_id: Number(event.target.value), preview: true })}
                className="rounded-md border border-border-subtle bg-surface px-2 py-0.5"
              >
                {plan.roots.map((root) => <option key={root.id} value={root.id}>{root.path}</option>)}
              </select>
            </label>
          )}
          <p className="break-all text-ink">
            <span className="font-mono">{plan.from}</span>
            {plan.to !== "" && <> → <span className="font-mono">{plan.to}</span></>}
          </p>
          {plan.refusal !== "" ? (
            <p className="text-danger">{plan.refusal}</p>
          ) : (
            <>
              <p className="text-ink-muted">
                {formatBytes(plan.size_bytes)} · {t(plan.instant ? "moveToLibrary.instant" : "moveToLibrary.copied")}
                {plan.companions > 0 && <> · {t("moveToLibrary.companions", { count: plan.companions })}</>}
              </p>
              <button
                type="button"
                disabled={move.isPending}
                onClick={() => move.mutate({ category_id: categoryId!, root_folder_id: plan.root_folder_id, preview: false })}
                className="self-start rounded-md bg-accent-fill px-2 py-0.5 text-accent-ink disabled:opacity-50"
              >
                {t("moveToLibrary.move")}
              </button>
            </>
          )}
        </div>
      )}
    </section>
  );
}
