import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { api, ok } from "@/api/client";
import { t, type Vocabulary } from "@/lib/i18n";
import { invalidateWorkLists } from "@/lib/resources";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { Dialog } from "@/ui/Dialog";
import { Failed } from "@/ui/Failed";
import { inputStyle } from "@/ui/form";

import { useDebouncedValue } from "./useDebouncedValue";

export type MergeChoice = { id: number; title: string; year?: number | undefined };

const named = (work: MergeChoice) => (work.year ? `${work.title} (${work.year})` : work.title);

/** Folds the other works into the one picked to stay: what would move is read first, and each merge can be undone on
 *  the kept work's page. */
export function MergeDialog({ works, words, onClose, onMerged }: { works: MergeChoice[]; words: Vocabulary; onClose: () => void; onMerged: (keepId: number) => void }) {
  const queryClient = useQueryClient();
  const [keep, setKeep] = useState(works[0]?.id ?? 0);
  const others = works.filter((work) => work.id !== keep);
  const preview = useQuery({
    queryKey: ["work-merge-preview", keep, others.map((work) => work.id)],
    queryFn: () => Promise.all(others.map((work) => ok(api.POST("/works/{id}/merge", { params: { path: { id: work.id } }, body: { into: keep, preview: true } })))),
  });
  const merge = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      for (const work of others) await ok(api.POST("/works/{id}/merge", { params: { path: { id: work.id } }, body: { into: keep, preview: false } }));
    },
    onSuccess: () => onMerged(keep),
    // A run cut short has merged what came before it.
    onSettled: () => {
      invalidateWorkLists(queryClient, keep);
      void queryClient.invalidateQueries({ queryKey: ["work-merges", keep] });
      void queryClient.invalidateQueries({ queryKey: ["duplicate-works"] });
    },
  });
  const moved = (preview.data ?? []).reduce((sum, one) => ({ files: sum.files + one.files, downloads: sum.downloads + one.acquisitions }), { files: 0, downloads: 0 });
  return (
    <ConfirmDialog
      title={t("mergeWorks.title", words)}
      consequence={t("mergeWorks.consequence", words)}
      confirmLabel={t("work.merge.confirm")}
      busy={merge.isPending}
      disabled={!preview.data}
      onCancel={onClose}
      onConfirm={() => merge.mutate()}
    >
      <fieldset className="flex max-h-64 flex-col gap-1 overflow-y-auto text-sm">
        <legend className="mb-1 text-xs text-ink-muted">{t("mergeWorks.stays")}</legend>
        {works.map((work) => (
          <label key={work.id} className="flex items-center gap-2">
            <input type="radio" name="merge-keep" checked={keep === work.id} onChange={() => setKeep(work.id)} />
            {named(work)}
          </label>
        ))}
      </fieldset>
      {preview.data && <p className="text-xs text-ink-muted">{t("mergeWorks.moves", moved)}</p>}
      {preview.isError && <Failed error={preview.error} inline>{t("work.merge.failed")}</Failed>}
      {merge.isError && <Failed error={merge.error} inline>{t("work.merge.failed")}</Failed>}
    </ConfirmDialog>
  );
}

/** "Merge with…" on a work's page: find the other work of the library by title, then the same confirmation. */
export function MergeWith({ work, mediaType, words, onMerged }: { work: MergeChoice; mediaType: string; words: Vocabulary; onMerged: (keepId: number) => void }) {
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState("");
  const [picked, setPicked] = useState<MergeChoice>();
  const searched = useDebouncedValue(typed.trim(), 250);
  const found = useQuery({
    queryKey: ["work-merge-search", mediaType, searched],
    enabled: open && searched.length >= 2,
    queryFn: () => ok(api.GET("/works", { params: { query: { media_type: mediaType, where: JSON.stringify([{ field: "title", op: "contains", value: searched }]), limit: 20 } } })),
  });
  const close = () => {
    setOpen(false);
    setPicked(undefined);
    setTyped("");
  };
  return (
    <>
      <button type="button" className="self-start text-xs text-ink-muted underline hover:text-ink" onClick={() => setOpen(true)}>
        {t("mergeWorks.with")}
      </button>
      {open && !picked && (
        <Dialog title={t("mergeWorks.title", words)} description={t("mergeWorks.find", words)} onClose={close}>
          <input autoFocus className={inputStyle} value={typed} onChange={(event) => setTyped(event.target.value)} aria-label={t("mergeWorks.find", words)} />
          <ul className="flex max-h-64 flex-col gap-1 overflow-y-auto text-sm">
            {found.data?.items.filter((item) => item.id !== work.id).map((item) => (
              <li key={item.id}>
                <button type="button" className="text-left underline" onClick={() => setPicked({ id: item.id, title: item.title, year: item.year })}>
                  {named({ id: item.id, title: item.title, year: item.year })}
                </button>
              </li>
            ))}
          </ul>
          {found.data && found.data.items.every((item) => item.id === work.id) && <p className="text-xs text-ink-muted">{t("mergeWorks.nothing")}</p>}
        </Dialog>
      )}
      {open && picked && <MergeDialog works={[work, picked]} words={words} onClose={close} onMerged={(keepId) => { close(); onMerged(keepId); }} />}
    </>
  );
}
