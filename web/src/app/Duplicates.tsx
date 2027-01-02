import { ItemPath } from "./ItemPath";
import { tr } from "@/lib/i18nRich";
import { PageHeader } from "@/ui/PageHeader";
import * as Dialog from "@radix-ui/react-dialog";
import { useParams } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { type Vocabulary, t, vocabularyOf } from "@/lib/i18n";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { invalidateWorkLists } from "@/lib/resources";
import { useAllPages } from "@/lib/pages";
import { useLibrary } from "@/lib/useLibrary";
import { useMediaTypes } from "@/lib/useMediaTypes";
import { Button } from "@/ui/Button";

import { DuplicateWorks } from "./DuplicateWorks";
import { SimilarVideos } from "./SimilarVideos";
import { Copy } from "lucide-react";
import { EmptyState } from "@/ui/EmptyState";
import { formatBytes, formatPlaytime } from "@/lib/format";
import { Failed } from "@/ui/Failed";
import { useFreshDuplicateFigure } from "./useFreshDuplicateFigure";

const skipReasons: Record<string, string> = {
  missing: "not found on disk",
  "size-changed": "changed since the scan",
  "other-filesystem": "on another filesystem",
  "no-method": "the filesystem allows neither a reflink nor a hardlink",
};

/** Identical copies a library holds at two paths can share one file. The plan is read first; the button queues the run,
 *  which compares every byte again before swapping a path for the link. */
function IdenticalCopies({ categoryId }: { categoryId: number }) {
  const queryClient = useQueryClient();
  const [queued, setQueued] = useState(false);
  const plan = useQuery({
    queryKey: ["links", categoryId],
    queryFn: () => ok(api.GET("/categories/{id}/links", { params: { path: { id: categoryId } } })),
  });
  const start = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      await ok(api.POST("/categories/{id}/links", { params: { path: { id: categoryId } } }));
    },
    onSuccess: () => {
      setQueued(true);
      void queryClient.invalidateQueries({ queryKey: ["links", categoryId] });
    },
  });
  const data = plan.data;
  if (!data) return null;
  if (data.total === 0 && data.skipped.length === 0) return null;
  return (
    <section className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-4">
      <h2 className="text-sm font-medium">{t("duplicates.identicalFiles")}</h2>
      <p className="max-w-xl text-xs text-ink-muted">
        {t("duplicates.theSameBytesStoredAt")}
      </p>
      {data.total > 0 ? (
        <p className="text-sm">
          {t("duplicates.canShareBytesFreeing", { total: data.total })}{" "}
          <span className="font-medium">{formatBytes(data.reclaimable_bytes)}</span>.
        </p>
      ) : (
        <p className="text-sm text-ink-muted">{t("duplicates.nothingLeftToLink")}</p>
      )}
      {data.skipped.length > 0 && (
        <ul className="text-xs text-ink-muted">
          {data.skipped.map((skip) => (
            <li key={skip.reason}>
              {t("duplicates.leftAlone", { count: skip.count, value: skipReasons[skip.reason] ?? skip.reason })}
            </li>
          ))}
        </ul>
      )}
      {data.links.length > 0 && (
        <details className="text-xs">
          <summary className="cursor-pointer text-ink-muted">{t("duplicates.show", { which: data.links.length < data.total ? t("duplicates.theFirst", { count: data.links.length }) : t("duplicates.them") })}</summary>
          <ul className="mt-1 flex flex-col gap-1">
            {data.links.map((link) => (
              <li key={link.replace} className="break-all font-mono text-ink-muted">
                {link.replace} → {link.keep} ({link.method})
              </li>
            ))}
          </ul>
        </details>
      )}
      {data.total > 0 && (
        <div className="flex items-center gap-3">
          <Button
            variant="primary"
            type="button"
            disabled={start.isPending || queued}
            onClick={() => start.mutate()}
          >
            {queued ? t("importLists.queued") : t("duplicates.linkIdenticalFiles")}
          </Button>
          {start.isError && <Failed error={start.error} inline>{t("duplicates.notQueuedThisNeedsManage")}</Failed>}
          {queued && <span className="text-xs text-ink-muted">{t("duplicates.runningInTheBackgroundSee")}</span>}
        </div>
      )}
    </section>
  );
}

type Group = components["schemas"]["DuplicateReport"]["groups"][number];
type Copy = Group["copies"][number];
type Action = "link" | "recycle";

const extensionOf = (path: string) => (path.match(/\.[^./\\]+$/)?.[0] ?? "").toLowerCase();

/** A copy can be linked to the kept one only when the kept copy has a file of the same kind to link to. */
function linkable(copy: Copy, keep: Copy): boolean {
  const kept = new Set(keep.paths.map(extensionOf));
  return copy.paths.every((path) => kept.has(extensionOf(path)));
}

/** One part held more than once: pick the copy to keep (the library's choice is ticked first), say what becomes of each
 *  other copy, and confirm. Nothing is removed without the dialog. */
function GroupCard({ group, categoryId, words, onDone }: { group: Group; categoryId: number; words: Vocabulary; onDone: () => void }) {
  const initialKeep = Math.max(0, group.copies.findIndex((copy) => copy.keep));
  const [keepIndex, setKeepIndex] = useState(initialKeep);
  const [actions, setActions] = useState<Record<number, Action>>({});
  const [confirming, setConfirming] = useState(false);
  const keep = (group.copies[keepIndex] ?? group.copies[0]) as Copy;
  const others = group.copies.filter((_, index) => index !== keepIndex);
  const actionFor = (copy: Copy): Action => {
    const chosen = actions[copy.media_object_id];
    if (chosen === "link" && !linkable(copy, keep)) return "recycle";
    return chosen ?? (linkable(copy, keep) ? "link" : "recycle");
  };
  const apply = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/categories/{id}/duplicates/resolve", {
      params: { path: { id: categoryId } },
      body: { keep_media_object_id: keep.media_object_id, drop: others.map((copy) => ({ media_object_id: copy.media_object_id, action: actionFor(copy) })) },
    })),
  });
  const freed = others.reduce((total, copy) => total + copy.size_bytes, 0);
  const done = apply.data;

  return (
    <li className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-3">
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-0.5">
        <span className="text-sm font-medium">{group.title}</span>
        <span className="text-xs text-ink-muted">{group.artist}</span>
        <span className="ml-auto text-xs text-ink-muted">{t("duplicates.freesUpTo", { freed: formatBytes(freed) })}</span>
      </div>
      <ul className="flex flex-col gap-1.5">
        {group.copies.map((copy, index) => (
          <li
            key={copy.media_object_id}
            className={`flex flex-col gap-0.5 rounded-md border px-2.5 py-1.5 text-xs ${index === keepIndex ? "border-accent bg-accent/5" : "border-border-subtle"}`}
          >
            <div className="flex flex-wrap items-center gap-x-3 gap-y-0.5">
              <label className="flex items-center gap-1.5">
                <input type="radio" name={`keep-${group.copies[0]?.media_object_id}`} checked={index === keepIndex} onChange={() => setKeepIndex(index)} />
                <span className="font-medium">{index === keepIndex ? t("duplicates.keepThisOne") : t("duplicates.keep")}</span>
              </label>
              <span className="rounded-full border border-border-subtle px-1.5 uppercase">{copy.audio_codec || "?"}</span>
              <span>{copy.lossless ? t("duplicates.lossless") : copy.bitrate_kbps > 0 ? t("duplicates.kbit", { bitrate_kbps: copy.bitrate_kbps }) : t("duplicates.bitrateUnknown")}</span>
              <span className="text-ink-muted">{formatBytes(copy.size_bytes)}</span>
              <span className="text-ink-muted">{formatPlaytime(copy.duration_ms)}</span>
              <span className="text-ink-muted">{t("duplicates.on", { album: copy.album })}</span>
              {index !== keepIndex && (
                <label className="ml-auto flex items-center gap-1.5 text-ink-muted">
                  {t("duplicates.instead")}
                  <select
                    value={actionFor(copy)}
                    onChange={(event) => setActions({ ...actions, [copy.media_object_id]: event.target.value as Action })}
                    className="rounded-md border border-border-subtle bg-canvas px-1.5 py-0.5 text-ink"
                  >
                    <option value="link" disabled={!linkable(copy, keep)}>
                      {t("duplicates.linkToTheKeptFile")}
                    </option>
                    <option value="recycle">{t("duplicates.moveToTheRecycle")}</option>
                  </select>
                </label>
              )}
            </div>
            <span className="break-all font-mono text-ink-muted">
              {copy.paths.map((path, index) => <span key={path}>{index > 0 && "  =  "}<ItemPath workId={copy.work_id} path={path} /></span>)}
            </span>
          </li>
        ))}
      </ul>
      <p className="text-xs text-ink-muted">{t("duplicates.librarySChoiceKeepReason", { keep_reason: group.keep_reason })}</p>
      {done ? (
        <p className="text-xs text-ok">
          {t("duplicates.doneLinkedRecycled", { linked: done.linked, recycled: done.recycled })}
          {done.problems.map((problem) => (
            <span key={problem} className="block text-warn">
              {problem}
            </span>
          ))}
        </p>
      ) : (
        <div className="flex items-center gap-3">
          <button type="button" onClick={() => setConfirming(true)} className="rounded-md bg-accent-fill px-3 py-1 text-xs text-accent-ink">
            {t("duplicates.keepThisCopyDealWith")}
          </button>
          {apply.isError && <Failed error={apply.error} inline>{t("duplicates.thatCouldNotBeDone")}</Failed>}
        </div>
      )}
      <Dialog.Root open={confirming} onOpenChange={setConfirming}>
        <Dialog.Portal>
          <Dialog.Overlay className="fixed inset-0 z-40 bg-black/40" />
          <Dialog.Content className="fixed left-1/2 top-1/2 z-50 flex w-[min(36rem,92vw)] -translate-x-1/2 -translate-y-1/2 flex-col gap-3 rounded-lg border border-border-subtle bg-canvas p-4">
            <Dialog.Title className="text-sm font-medium">
              {t("duplicates.keepOneCopy", { title: group.title })}
            </Dialog.Title>
            <Dialog.Description className="text-xs text-ink-muted">
              {t("duplicates.kept", { value: keep.paths[0] ?? "" })}
            </Dialog.Description>
            <ul className="flex flex-col gap-1 text-xs">
              {others.map((copy) => (
                <li key={copy.media_object_id} className="flex flex-col">
                  <span className={actionFor(copy) === "recycle" ? "font-medium text-warn" : "font-medium"}>
                    {actionFor(copy) === "recycle"
                      ? t("duplicates.movedToTheRecycleBinRestorable", { work: words.work ?? "", part: words.part ?? "" })
                      : t("duplicates.linkExplain")}
                  </span>
                  <span className="flex flex-col break-all font-mono text-ink-muted">
                    {copy.paths.map((path) => <ItemPath key={path} workId={copy.work_id} path={path} />)}
                  </span>
                </li>
              ))}
            </ul>
            <div className="flex justify-end gap-2">
              <Dialog.Close className="rounded-md border border-border-subtle px-3 py-1 text-xs text-ink-muted hover:text-ink">{t("mediaServers.cancel")}</Dialog.Close>
              <button
                type="button"
                disabled={apply.isPending}
                onClick={() =>
                  apply.mutate(undefined, {
                    onSuccess: () => {
                      setConfirming(false);
                      onDone();
                    },
                  })
                }
                className="rounded-md bg-accent-fill px-3 py-1 text-xs text-accent-ink disabled:opacity-50"
              >
                {apply.isPending ? t("importInspect.working") : t("duplicates.yesDoIt")}
              </button>
            </div>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
    </li>
  );
}

/** How many groups are added each time the end of the list comes into view. */
const GROUPS_PER_STEP = 20;

/** Groups drawn a step at a time as the end comes into view; drawn cards stay mounted, so a choice or a result made in
 *  one survives scrolling. */
function GroupList({ groups, render }: { groups: Group[]; render: (group: Group) => React.ReactNode }) {
  const [shown, setShown] = useState(GROUPS_PER_STEP);
  const sentinel = useRef<HTMLLIElement>(null);
  useEffect(() => {
    const element = sentinel.current;
    if (!element) return;
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((entry) => entry.isIntersecting)) setShown((count) => count + GROUPS_PER_STEP);
    });
    observer.observe(element);
    return () => observer.disconnect();
  }, [shown, groups.length]);
  return (
    <ul className="flex flex-col gap-2">
      {groups.slice(0, shown).map(render)}
      {shown < groups.length && <li ref={sentinel} className="h-8" aria-hidden />}
    </ul>
  );
}

export function Duplicates() {
  const { categoryId } = useParams({ strict: false }) as { categoryId?: string };
  return <DuplicatesBody categoryId={categoryId} />;
}

/** Parts this library holds more than once, not found by their bytes: for music by audio fingerprint (artist, title and length until a file is fingerprinted), so a flac
 *  and a 96 kbit mp3 of one song are one track twice; otherwise two files on one part. Choose the copy to keep.
 *  `embedded` drops the page header and padding for a section of Manage > Files. */
export function DuplicatesBody({ categoryId, embedded = false }: { categoryId?: string; embedded?: boolean }) {
  const library = useLibrary(categoryId);
  const info = useMediaTypes().find((type) => type.key === library?.media_type);
  const words = vocabularyOf(info);
  const queryClient = useQueryClient();
  const administrator = useIsAdministrator();
  const report = useAllPages(
    ["duplicates", categoryId],
    (cursor) => ok(api.GET("/categories/{id}/duplicates", { params: { path: { id: Number(categoryId) }, query: { cursor, limit: 200 } } })),
    categoryId !== undefined,
    {
      // Read afresh on every visit: a resolved group stays on screen as "Done", so the cached report still offers it.
      refetchOnMount: "always",
      // The server answers from its last scan and runs a new one in the background: ask again until it is done.
      refetchInterval: (first) => (first?.checking ? 4000 : false),
    },
  );
  const data = report.pages?.[0];
  useFreshDuplicateFigure(data?.checking ? undefined : data?.checked_at);
  const groups = report.pages?.flatMap((page) => page.groups) ?? [];
  return (
    <div className={embedded ? "flex flex-col gap-4 p-3" : "flex flex-col gap-4 p-6"}>
      <header className="flex flex-col gap-1">
        {!embedded && <PageHeader title={t("files.tab.duplicates")} />}
        <p className="text-sm text-ink-muted">
          {info?.duplicates_by_name
            ? t("duplicates.introByName", { work: words.work ?? "" })
            : t("duplicates.introByFile", { part: words.part ?? "" })}{" "}
          {t("duplicates.introRest", { work: words.work ?? "", part: words.part ?? "" })}
        </p>
      </header>
      {!embedded && administrator && library && <DuplicateWorks mediaType={library.media_type} words={words} categoryId={library.id} />}
      {categoryId !== undefined && <IdenticalCopies categoryId={Number(categoryId)} />}
      {categoryId !== undefined && info?.video_files === true && <SimilarVideos scope={{ categoryId: Number(categoryId) }} />}
      {report.isLoading && <p className="text-sm text-ink-muted">{t("duplicates.looking")}</p>}
      {data && data.checking && data.checked_at === undefined && <p className="text-sm text-ink-muted">{t("duplicates.firstScan")}</p>}
      {data && data.checked_at !== undefined && (
        <p className="text-xs text-ink-muted">
          {t("libraryCheck.checkedAt", { time: new Date(data.checked_at).toLocaleString() })}
          {data.checking && ` ${t("duplicates.scanningAgain")}`}
        </p>
      )}
      {report.isError && !report.isLoading && <p className="text-sm text-danger">{t("duplicates.theReportCouldNot")}</p>}
      {data && data.files_pending > 0 && (
        <p className="text-xs text-ink-muted">{t("duplicates.fingerprintPending", { pending: data.files_pending, total: data.files_total })}</p>
      )}
      {data && !(data.checking && data.checked_at === undefined) && data.total === 0 && <EmptyState icon={<Copy aria-hidden className="size-6" />} title={t("duplicates.noDuplicateFound", { parts: words.parts ?? "" })} />}
      {data && data.total > 0 && (
        <>
          <p className="text-sm">
            {t("duplicates.heldMoreThanOnce", { count: data.total, value: (data.total === 1 ? words.part : words.parts) ?? "" })}{" "}
            {tr("duplicates.reclaimable", { size: <span className="font-medium">{formatBytes(data.reclaimable_bytes)}</span> })}
          </p>
          <GroupList
            groups={groups}
            render={(group) => (
              <GroupCard
                key={group.copies.map((copy) => copy.media_object_id).join("-")}
                group={group}
                categoryId={Number(categoryId)}
                words={words}
                onDone={() => {
                  void queryClient.invalidateQueries({ queryKey: ["links", Number(categoryId)] });
                  // A recycled copy can leave a part missing.
                  invalidateWorkLists(queryClient);
                }}
              />
            )}
          />
        </>
      )}
    </div>
  );
}

