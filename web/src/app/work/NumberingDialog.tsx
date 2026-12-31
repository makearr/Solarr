import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";
import { ReadFailed } from "@/ui/Failed";
import { labelStyle } from "@/ui/form";

import { RenameList } from "../RenamePlanner";

type Plan = components["schemas"]["NumberingPlan"];

/** The lists a work can be numbered by, when it has more than one; nothing otherwise. */
export function useNumberingChoices(workId: number, enabled: boolean) {
  return useQuery({
    queryKey: ["work-numbering", workId],
    enabled,
    queryFn: async () => {
      const { data, error, response } = await api.GET("/works/{id}/numbering", { params: { path: { id: workId } } });
      if (error) throw error;
      return response.status === 204 ? null : (data ?? null);
    },
  });
}

/** Sonarr's and Medusa's DVD order, as SickGear switches a show's list: preview every episode that moves and every file renamed with it, then apply both. */
export function NumberingDialog({ workId, title, onClose }: { workId: number; title: string; onClose: () => void }) {
  const queryClient = useQueryClient();
  const numbering = useNumberingChoices(workId, true);
  const [basis, setBasis] = useState<string>();
  const chosen = basis ?? numbering.data?.current ?? "";
  const [keepFiles, setKeepFiles] = useState(false);
  const change = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (preview: boolean) => ok(api.POST("/works/{id}/numbering", { params: { path: { id: workId } }, body: { basis: chosen, preview, keep_files: keepFiles } })),
    onSuccess: (_, preview) => {
      if (preview) return;
      void queryClient.invalidateQueries({ queryKey: ["work", workId] });
      void queryClient.invalidateQueries({ queryKey: ["work-numbering", workId] });
    },
  });
  const preview: Plan | undefined = change.variables === true ? change.data : undefined;
  const applied = change.variables === false && change.isSuccess ? change.data : undefined;
  return (
    <Dialog title={t("numbering.title")} description={title} width="wide" onClose={onClose}>
      {numbering.data ? (
        <div className="flex flex-col gap-3 text-sm">
          <label className={labelStyle}>
            {t("numbering.by")}
            <select
              className="rounded-md border border-border-subtle bg-canvas px-2 py-1.5 text-sm text-ink"
              value={chosen}
              onChange={(event) => {
                setBasis(event.target.value);
                change.reset();
              }}
            >
              {numbering.data.choices.map((choice) => (
                <option key={choice.key} value={choice.key}>
                  {choice.label}
                </option>
              ))}
            </select>
          </label>
          {preview && <PlanView plan={preview} />}
          {preview && preview.blocked.length === 0 && (
            <>
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={keepFiles} onChange={(event) => setKeepFiles(event.target.checked)} />
                {t("numbering.keepFiles")}
              </label>
              {!keepFiles && <Renames plan={preview} />}
            </>
          )}
          {applied && <Applied plan={applied} keptFiles={keepFiles} />}
          {change.isError && <p className="text-danger">{(change.error as { detail?: string }).detail ?? t("numbering.failed")}</p>}
          <div className="flex gap-2">
            <Button busy={change.isPending && change.variables === true} onClick={() => change.mutate(true)} disabled={chosen === numbering.data.current}>
              {t("numbering.preview")}
            </Button>
            {preview && preview.blocked.length === 0 && (
              <Button variant="primary" busy={change.isPending && change.variables === false} onClick={() => change.mutate(false)}>
                {t("numbering.apply")}
              </Button>
            )}
          </div>
        </div>
      ) : numbering.isError ? (
        <ReadFailed error={numbering.error} />
      ) : (
        <p className="text-sm text-ink-muted">{numbering.isLoading ? t("work.loading") : t("numbering.none")}</p>
      )}
    </Dialog>
  );
}

// What the engine renames: every planned move it did not refuse.
const renamed = (plan: Plan) => {
  const refused = new Set(plan.renames.roots.flatMap((root) => root.plan.refused.map((entry) => entry.media_object_id)));
  return plan.renames.roots.flatMap((root) => root.plan.moves).filter((move) => !refused.has(move.media_object_id));
};

function Refusals({ plan }: { plan: Plan }) {
  const refused = plan.renames.roots.flatMap((root) => root.plan.refused);
  return (
    <>
      {plan.rename_off && <p className="text-warn">{t("numbering.renameOff")}</p>}
      {refused.length > 0 && <p className="text-warn">{t("renamePlanner.leftAlone", { count: refused.length, reason: refused[0]?.reason ?? "" })}</p>}
    </>
  );
}

function Renames({ plan }: { plan: Plan }) {
  const moves = renamed(plan);
  return (
    <>
      <p>{moves.length === 0 ? t("numbering.noRenames") : t("numbering.renames", { count: moves.length })}</p>
      {moves.length > 0 && <RenameList moves={moves} />}
      <Refusals plan={plan} />
    </>
  );
}

function Applied({ plan, keptFiles }: { plan: Plan; keptFiles: boolean }) {
  const count = renamed(plan).length;
  return (
    <>
      <p className="text-ok">{keptFiles ? t("numbering.appliedKept") : t("numbering.applied")}</p>
      {count > 0 && (
        <p>
          {t("renamePlanner.renamingMovesFilesProgressIs", { moves: count })}
          <Link to="/storage" className="text-accent hover:underline">
            {t("renamePlanner.storageFolders")}
          </Link>
          .
        </p>
      )}
      {!keptFiles && <Refusals plan={plan} />}
    </>
  );
}

const names = (moves: Plan["moves"]) => moves.map((move) => (move.to ? `${move.from} → ${move.to} ${move.title}` : `${move.from} ${move.title}`)).join(", ");

function PlanView({ plan }: { plan: Plan }) {
  return (
    <div className="flex flex-col gap-2">
      <p className="text-ink-muted">{t("numbering.summary", { moves: plan.moves.length, unchanged: plan.unchanged, new: plan.new })}</p>
      {plan.moves.length > 0 && (
        <ul className="max-h-72 overflow-y-auto rounded-md border border-border-subtle text-xs">
          {plan.moves.map((move, index) => (
            <li key={index} className="flex gap-3 border-b border-border-subtle px-2 py-1 last:border-0">
              <span className="w-16 shrink-0 font-mono">{move.from}</span>
              <span aria-hidden>→</span>
              <span className="w-16 shrink-0 font-mono">{move.to}</span>
              <span className="truncate">{move.title}</span>
              {move.has_file && <span className="ml-auto shrink-0 text-ok">{t("numbering.hasFile")}</span>}
            </li>
          ))}
        </ul>
      )}
      {plan.set_aside.length > 0 && (
        <p className="text-warn">{t("numbering.setAside", { count: plan.set_aside.length, list: plan.set_aside.map((move) => move.from).join(", ") })}</p>
      )}
      {plan.unmatched.length > 0 && (
        <p className="text-ink-muted">{t("numbering.unmatched", { count: plan.unmatched.length, list: names(plan.unmatched) })}</p>
      )}
      {plan.doubtful.length > 0 && <p className="text-warn">{t("numbering.doubtful", { count: plan.doubtful.length, list: names(plan.doubtful) })}</p>}
      {plan.blocked.length > 0 && <p className="text-danger">{t("numbering.blocked", { list: names(plan.blocked) })}</p>}
    </div>
  );
}
