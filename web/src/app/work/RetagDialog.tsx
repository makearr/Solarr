import { useRef, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { useVirtualizer } from "@tanstack/react-virtual";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { showToast } from "@/lib/toast";
import { problemText } from "@/lib/useNotifications";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";

import { SafeModeBanner } from "../SafeModeBanner";

type Release = components["schemas"]["RetagRelease"];
type File = components["schemas"]["RetagFile"];
type Row = { file: File; change?: File["changes"][number] };

const ROW_HEIGHT = 28;
const value = (text: string) => text.replaceAll("\u001f", "; ") || t("tagChanges.nothing");
const releaseLabel = (release: Release) =>
  [release.title, release.disambiguation, release.date, release.country, release.label, release.catalogue_number,
    t("retag.size", { count: release.tracks, discs: release.discs })].filter(Boolean).join(" · ");
const keyOf = (file: File) => `${file.media_object_id}/${file.root_folder_id}`;

/** Moves an album's files to another release's numbering and details: choose, look at every change, write. */
export function RetagDialog({ workId, title, onClose }: { workId: number; title: string; onClose: () => void }) {
  const [release, setRelease] = useState("");
  const [left, setLeft] = useState<Set<string>>(new Set());
  const releases = useQuery({
    queryKey: ["retag", workId, "releases"],
    queryFn: () => ok(api.GET("/works/{id}/retag/releases", { params: { path: { id: workId } } })),
  });
  const preview = useQuery({
    queryKey: ["retag", workId, "preview", release],
    enabled: release !== "",
    staleTime: 0,
    gcTime: 0,
    queryFn: () => ok(api.GET("/works/{id}/retag", { params: { path: { id: workId }, query: { release } } })),
  });
  const files = preview.data ?? [];
  const writable = files.filter((file) => file.skip === "" && file.changes.length > 0);
  const chosen = writable.filter((file) => !left.has(keyOf(file)));
  const rows: Row[] = files.flatMap((file) => [{ file }, ...file.changes.map((change) => ({ file, change }))]);
  const scroll = useRef<HTMLDivElement>(null);
  const virtual = useVirtualizer({ count: rows.length, getScrollElement: () => scroll.current, estimateSize: () => ROW_HEIGHT, overscan: 12 });

  const apply = useMutation({
    mutationFn: () =>
      ok(api.POST("/works/{id}/retag", {
        params: { path: { id: workId } },
        body: { release, files: chosen.map(({ media_object_id, root_folder_id, token }) => ({ media_object_id, root_folder_id, token })) },
        parseAs: "text",
      })),
    onSuccess: () => {
      showToast({ message: t("retag.queued") });
      onClose();
    },
    onError: (error) => showToast({ tone: "error", message: t("retag.failed"), detail: problemText(error) }),
  });

  return (
    <Dialog
      title={t("retag.title")}
      description={t("retag.intro", { title })}
      width="wide"
      onClose={onClose}
      actions={
        <Button busy={apply.isPending} disabled={chosen.length === 0} onClick={() => apply.mutate()}>
          {t("retag.apply", { count: chosen.length })}
        </Button>
      }
    >
      <div className="flex flex-col gap-2">
        <SafeModeBanner />
        <select aria-label={t("retag.release")} className="rounded-md border border-border-subtle bg-canvas px-2 py-1 text-sm" value={release}
          onChange={(event) => { setRelease(event.target.value); setLeft(new Set()); }}>
          <option value="">{releases.isPending ? t("retag.loading") : t("retag.release")}</option>
          {releases.data?.map((one) => <option key={one.mbid} value={one.mbid}>{releaseLabel(one)}</option>)}
        </select>
        {(releases.isError || preview.isError) && <p className="text-sm text-danger">{t("retag.failed")}</p>}
        {releases.data?.length === 0 && <p className="text-sm text-ink-muted">{t("retag.noReleases")}</p>}
        {preview.isFetching && <p className="text-sm text-ink-muted">{t("retag.reading")}</p>}
        {preview.data && writable.length === 0 && <p className="text-sm text-ink-muted">{t("retag.nothing")}</p>}
        <div ref={scroll} className="h-[min(45vh,28rem)] overflow-y-auto rounded-md border border-border-subtle" hidden={rows.length === 0}>
          <ul className="relative" style={{ height: virtual.getTotalSize() }}>
            {virtual.getVirtualItems().map((item) => {
              const row = rows[item.index];
              if (!row) return null;
              const { file, change } = row;
              const canChoose = file.skip === "" && file.changes.length > 0;
              return (
                <li key={item.key} className="absolute inset-x-0 flex items-center gap-2 px-3 text-xs" style={{ height: item.size, transform: `translateY(${item.start}px)` }}>
                  {change ? (
                    <>
                      <span className="w-40 truncate pl-6 text-ink-muted">{change.field}</span>
                      <span className="min-w-0 flex-1 truncate">{`${value(change.before)} → ${value(change.after)}`}</span>
                    </>
                  ) : (
                    <>
                      <input type="checkbox" aria-label={file.rel_path} disabled={!canChoose} checked={canChoose && !left.has(keyOf(file))}
                        onChange={(event) => setLeft((held) => {
                          const next = new Set(held);
                          if (event.target.checked) next.delete(keyOf(file));
                          else next.add(keyOf(file));
                          return next;
                        })} />
                      <span className="min-w-0 flex-1 truncate font-mono" title={file.rel_path}>{file.rel_path}</span>
                      {file.skip !== "" && <span className="text-warn">{t(`retag.skip.${file.skip}`)}</span>}
                      {file.skip === "" && file.changes.length === 0 && <span className="text-ink-muted">{t("retag.same")}</span>}
                    </>
                  )}
                </li>
              );
            })}
          </ul>
        </div>
      </div>
    </Dialog>
  );
}
