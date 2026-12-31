import { t } from "@/lib/i18n";
import { type ReactNode, useEffect, useState } from "react";
import { Link } from "@tanstack/react-router";
import { useMutation } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { Button } from "@/ui/Button";

import { Companions } from "./Moves";

type LibraryRenamePlan = components["schemas"]["LibraryRenamePlan"];

type Moves = LibraryRenamePlan["roots"][number]["plan"]["moves"];

/** Each file's old name struck through over its new one. */
export function RenameList({ moves }: { moves: Moves }) {
  return (
    <ul className="max-h-80 overflow-y-auto rounded-md border border-border-subtle text-xs">
      {moves.map((move) => (
        <li key={move.media_object_id} className="flex flex-col border-b border-border-subtle px-2 py-1 last:border-0">
          <span className="break-all font-mono text-ink-muted line-through">{move.source_rel_path}</span>
          <span className="break-all font-mono">{move.dest_rel_path}</span>
          <Companions move={move} />
        </li>
      ))}
    </ul>
  );
}

/** A preview of every file of a library, or of one of its works, whose name would change, then the rename. */
export function RenamePlanner({
  title,
  categoryId,
  workId,
  unsaved = false,
  previewAtOnce = false,
}: {
  title?: ReactNode;
  categoryId: number;
  workId?: number;
  unsaved?: boolean;
  previewAtOnce?: boolean;
}) {
  const [plan, setPlan] = useState<LibraryRenamePlan | undefined>();
  const run = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (preview: boolean) => ok(api.POST("/categories/{id}/rename", {
      params: { path: { id: categoryId } },
      body: { preview, work_id: workId },
    })),
    onSuccess: (data) => setPlan(data),
  });

  const { mutate } = run;
  useEffect(() => {
    if (previewAtOnce) mutate(true);
  }, [previewAtOnce, mutate]);

  const moves = plan?.roots.flatMap((root) => root.plan.moves) ?? [];
  const refused = plan?.roots.flatMap((root) => root.plan.refused) ?? [];
  const refusedIDs = new Set(refused.map((entry) => entry.media_object_id));
  const runnable = moves.filter((move) => !refusedIDs.has(move.media_object_id));
  const started = plan?.roots.some((root) => root.plan.accepted) ?? false;

  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center gap-2">
        {title}
        <button
          type="button"
          disabled={unsaved || run.isPending}
          title={unsaved ? t("renamePlanner.saveTheNamingFirst") : t("renamePlanner.showEveryFileWhoseName")}
          onClick={() => run.mutate(true)}
          className="ml-auto rounded-md border border-border-subtle px-3 py-1.5 text-sm text-ink-muted
                     hover:text-ink disabled:opacity-50"
        >
          {run.isPending && run.variables ? t("libraryCheck.checking") : t("renamePlanner.previewRenames")}
        </button>
      </div>
      {unsaved && <p className="text-xs text-ink-muted">{t("renamePlanner.saveTheNamingFirstThe")}</p>}
      {run.isError && <p className="text-xs text-danger">{(run.error as { detail?: string }).detail ?? t("renamePlanner.theRenameCouldNotBe")}</p>}

      {plan && started && (
        <p className="text-sm">
          {t("renamePlanner.renamingMovesFilesProgressIs", { moves: moves.length })}
          <Link to="/storage" className="text-accent hover:underline">
            {t("renamePlanner.storageFolders")}
          </Link>
          .
        </p>
      )}
      {plan && !started && moves.length === 0 && refused.length === 0 && (
        <p className="text-sm text-ink-muted">{t("renamePlanner.allNamed")}</p>
      )}
      {plan && !started && moves.length > 0 && (
        <>
          <p className="text-sm">
            {t("renamePlanner.wouldBeRenamed", { count: moves.length })}
          </p>
          <RenameList moves={moves} />
          <div>
            <Button
              variant="primary"
              type="button"
              disabled={run.isPending || runnable.length === 0}
              onClick={() => run.mutate(false)}
            >
              {run.isPending && !run.variables ? t("renamePlanner.starting") : t("renamePlanner.rename", { count: runnable.length })}
            </Button>
          </div>
        </>
      )}
      {plan && refused.length > 0 && (
        <p className="text-xs text-warn">
          {t("renamePlanner.leftAlone", { count: refused.length, reason: refused[0]?.reason ?? "" })}
        </p>
      )}
    </div>
  );
}
