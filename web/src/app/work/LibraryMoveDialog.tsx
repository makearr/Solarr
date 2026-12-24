import { t } from "@/lib/i18n";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { invalidateWorkLists, useLibraries } from "@/lib/resources";
import { useLibraryLabel } from "@/lib/libraryLabel";
import { useMediaTypes } from "@/lib/useMediaTypes";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";

import { Companions } from "../Moves";
import type { BulkSelection } from "./worksFilter";
import { formatBytes } from "@/lib/format";
import { Failed } from "@/ui/Failed";

type LibraryMovePlan = components["schemas"]["LibraryMovePlan"];
type BulkLibraryMove = components["schemas"]["BulkLibraryMove"];

/** What goes: one work, or a list's selection as the bulk endpoints take it. */
export type MoveSubject = { workId: number; title: string } | { selection: BulkSelection; count: number };

/** Move or copy to another library of the same media type, or move into a library of a type that adopts the work (a film
 *  into the adult library: it leaves its own library, its files are identified there, and Moves can move it back). */
export function LibraryMoveDialog({
  subject, mediaType, fromLibraryId, initialTarget = 0, onClose, onDone,
}: { subject: MoveSubject; mediaType: string; fromLibraryId: number; initialTarget?: number; onClose: () => void; onDone: () => void }) {
  const queryClient = useQueryClient();
  const mediaTypes = useMediaTypes();
  const video = mediaTypes.find((info) => info.key === mediaType)?.video_files ?? false;
  const adopting = new Set<string>(mediaTypes.filter((info) => info.adopts_video_works && info.key !== mediaType).map((info) => info.key));
  const libraryLabel = useLibraryLabel();
  const targets = (useLibraries().data ?? []).filter(
    (library) => library.id !== fromLibraryId && (library.media_type === mediaType || (video && adopting.has(library.media_type))),
  );
  const [target, setTarget] = useState(initialTarget);
  const [chosenCopy, setCopy] = useState(false);
  const chosen = target || targets[0]?.id || 0;
  const changesType = targets.find((library) => library.id === chosen)?.media_type !== mediaType && chosen !== 0;
  const copy = chosenCopy && !changesType;
  const one = "workId" in subject;

  const plan = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (preview: boolean): Promise<LibraryMovePlan | BulkLibraryMove> => {
      if ("workId" in subject) {
        return ok(api.POST("/works/{id}/library", {
          params: { path: { id: subject.workId } },
          body: { category_id: chosen, from_category_id: fromLibraryId, copy, preview },
        }));
      }
      return ok(api.POST("/works/bulk/library", { body: { ...subject.selection, library_id: fromLibraryId, category_id: chosen, copy, preview } }));
    },
    onSuccess: (_, preview) => {
      if (preview) return;
      invalidateWorkLists(queryClient);
      void queryClient.invalidateQueries({ queryKey: ["work"] });
      void queryClient.invalidateQueries({ queryKey: ["move-jobs"] });
      onDone();
    },
  });
  const shown = plan.data && plan.variables ? plan.data : undefined;
  const single = shown && "plan" in shown ? shown : undefined;
  const bulk = shown && "works" in shown ? shown : undefined;
  const canStart = single ? !single.refusal && single.plan.refused.length === 0 : bulk ? bulk.works > 0 : false;
  const verb = copy ? t("webhooks.copy") : t("libraryMoveDialog.move");

  return (
    <Dialog
      title={one ? t("libraryMoveDialog.toAnotherLibrary", { verb }) : t("libraryMoveDialog.toAnotherLibrary2", { verb, count: subject.count })}
      description={one ? subject.title : undefined}
      width="wide"
      onClose={onClose}
      actions={
        <>
          <Button variant="ghost" onClick={onClose}>
            {t("mediaServers.cancel")}
          </Button>
          <Button disabled={!chosen} busy={plan.isPending && plan.variables} onClick={() => plan.mutate(true)}>
            {t("libraryFiles.preview")}
          </Button>
          <Button variant="primary" disabled={!canStart} busy={plan.isPending && !plan.variables} onClick={() => plan.mutate(false)}>
            {verb}
          </Button>
        </>
      }
    >
      {targets.length === 0 ? (
        <p className="text-sm text-ink-muted">{t("libraryMoveDialog.thereIsNoOther")}</p>
      ) : (
        <div className="flex flex-col gap-3 text-sm">
          <div className="flex flex-wrap items-center gap-3">
            <label className="flex items-center gap-2">
              {t("libraryMoveDialog.to")}
              <select
                value={chosen}
                onChange={(event) => { setTarget(Number(event.target.value)); plan.reset(); }}
                className="rounded-md border border-border-subtle bg-canvas px-2 py-1.5"
              >
                {targets.map((library) => (
                  <option key={library.id} value={library.id}>
                    {libraryLabel(library)}
                  </option>
                ))}
              </select>
            </label>
            <label className="flex items-center gap-1.5">
              <input type="radio" checked={!copy} onChange={() => { setCopy(false); plan.reset(); }} />
              {t("libraryMoveDialog.move")}
            </label>
            {!changesType && (
              <label className="flex items-center gap-1.5" title={t("libraryMoveDialog.theFilesArePlaced")}>
                <input type="radio" checked={copy} onChange={() => { setCopy(true); plan.reset(); }} />
                {t("webhooks.copy")}
              </label>
            )}
          </div>
          {changesType && <p className="text-ink-muted">{t("libraryMoveDialog.changesType")}</p>}
          {plan.isError && <Failed error={plan.error} className="text-danger">{t("libraryMoveDialog.thatCouldNotBe")}</Failed>}
          {single?.refusal && <p className="text-danger">{t("libraryMoveDialog.itCannotGoThereRefusal", { refusal: single.refusal })}</p>}
          {single && !single.refusal && (
            <>
              <p className="text-ink-muted">
                {single.plan.files_total === 0
                  ? t("libraryMoveDialog.noFiles")
                  : changesType
                    ? t("libraryMoveDialog.keptNames", { files: single.plan.files_total, size: formatBytes(single.plan.bytes_total) })
                    : t("libraryMoveDialog.namedByTheOtherLibrarysNaming", { files_total: single.plan.files_total, bytes_total: formatBytes(single.plan.bytes_total) })}
                {single.plan.refused[0] && <span className="text-danger">{" "}{t("libraryMoveDialog.refused", { reason: single.plan.refused[0].reason })}</span>}
              </p>
              <ul className="max-h-80 overflow-y-auto rounded-md border border-border-subtle">
                {single.plan.moves.map((move) => (
                  <li key={move.media_object_id} className="flex flex-col border-b border-border-subtle px-2 py-1 last:border-0">
                    <span className="break-all font-mono text-ink-muted">{move.source_rel_path}</span>
                    <span className="break-all font-mono">→ {move.dest_rel_path}</span>
                    <Companions move={move} />
                  </li>
                ))}
              </ul>
            </>
          )}
          {bulk && (
            <div className="flex flex-col gap-1">
              <p>
                {t("libraryMoveDialog.canGo", { works: bulk.works, files: bulk.files, bytes: formatBytes(bulk.bytes) })}
              </p>
              {bulk.refused.length > 0 && (
                <ul className="max-h-48 overflow-y-auto text-ink-muted">
                  {bulk.refused.map((refusal) => (
                    <li key={refusal.work_id}>
                      {t("libraryMoveDialog.stays", { title: refusal.title || `#${refusal.work_id}`, reason: refusal.reason })}
                    </li>
                  ))}
                </ul>
              )}
            </div>
          )}
        </div>
      )}
    </Dialog>
  );
}
