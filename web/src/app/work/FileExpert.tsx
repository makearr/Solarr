import { t } from "@/lib/i18n";
import { Link } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { reasonText } from "@/lib/transcodeReason";
import { isTierVisible, useTier } from "@/lib/useTier";
import { Button } from "@/ui/Button";
import { Chip } from "@/ui/Chip";
import { problemText } from "@/lib/useNotifications";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { useConfirm } from "@/ui/useConfirm";
import { formatBytes } from "@/lib/format";


/** What an expert sees beside a work's file: every path and how it was placed, whether renaming would name it
 *  differently, and whether other files may duplicate it. Nothing for lower tiers. */
export function useExpertFiles(workId: number, categoryId: string | undefined) {
  const expert = isTierVisible(useTier(), "expert");
  const details = useQuery({
    queryKey: ["file-details", workId],
    enabled: expert,
    queryFn: () => ok(api.GET("/works/{id}/file-details", { params: { path: { id: workId } } })),
  });
  // The rename preview needs manage access; where it is refused the line just says nothing about renaming.
  const renames = useQuery({
    queryKey: ["file-rename-preview", categoryId, workId],
    enabled: expert && categoryId !== undefined,
    retry: false,
    queryFn: () => ok(api.POST("/categories/{id}/rename", { params: { path: { id: Number(categoryId) } }, body: { preview: true, work_id: workId } })),
  });
  return { expert, categoryId, details: details.data?.files, renames: renames.isSuccess ? renames.data.roots.flatMap((root) => root.plan.moves) : undefined };
}

export type ExpertFiles = ReturnType<typeof useExpertFiles>;

export function ExpertFileInfo({ mediaObjectId, expert, categoryId }: { mediaObjectId: number; expert?: ExpertFiles; categoryId?: string }) {
  const library = expert?.categoryId ?? categoryId;
  const detail = expert?.expert ? expert.details?.find((entry) => entry.media_object_id === mediaObjectId) : undefined;
  const move = expert?.renames?.find((entry) => entry.media_object_id === mediaObjectId);
  // The conversion line and "Transcode now" are for administrators at every tier; the rest is the expert's.
  if (!detail) {
    return (
      <span className="mt-1 flex flex-col gap-1">
        <TranscodedLine mediaObjectId={mediaObjectId} categoryId={library} />
        <TranscodeNow mediaObjectId={mediaObjectId} categoryId={library} />
      </span>
    );
  }
  return (
    <span className="mt-1 flex flex-col gap-1 rounded-md border border-border-subtle p-2 text-xs">
      {detail.paths.map((place) => (
        <span key={place.path} className="flex flex-wrap items-center gap-1.5">
          <span className="break-all font-mono text-ink-muted">{place.path}</span>
          <Chip tone={place.link_kind === "copy" ? "neutral" : "accent"} title={t("fileExpert.howThisPathWas")}>
            {place.link_kind}
          </Chip>
          {place.primary && detail.paths.length > 1 && <Chip>{t("fileExpert.primary")}</Chip>}
        </span>
      ))}
      {expert?.renames !== undefined &&
        (move ? (
          <span className="flex flex-col gap-0.5">
            <span className="text-warn">{t("fileExpert.aRenameWouldNameIt")}</span>
            <span className="break-all font-mono text-ink-muted">{move.dest_rel_path}</span>
          </span>
        ) : (
          <span className="text-ink-muted">{t("fileExpert.aRenameWouldLeaveIts")}</span>
        ))}
      <span className="flex flex-wrap items-center gap-1.5">
        {detail.same_bytes > 0 && <Chip tone="warn">{t("fileExpert.otherWithTheSameBytes", { same_bytes: detail.same_bytes })}</Chip>}
        {detail.same_picture > 0 && <Chip tone="warn">{t("fileExpert.otherWithTheSamePicture", { same_picture: detail.same_picture })}</Chip>}
        {detail.same_bytes === 0 && detail.same_picture === 0 && <span className="text-ink-muted">{t("fileExpert.noDuplicateCandidates")}</span>}
      </span>
      <TranscodedLine mediaObjectId={mediaObjectId} categoryId={library} />
      <TranscodeNow mediaObjectId={mediaObjectId} categoryId={library} />
    </span>
  );
}

/** The conversion state of one file, asked for only where there can be one: a page lists many files, each its own request. */
function useTranscodeItem(mediaObjectId: number | undefined, categoryId: string | undefined) {
  const administrator = useIsAdministrator();
  const summary = useQuery({ queryKey: ["transcode-summary"], enabled: administrator, retry: false, queryFn: () => ok(api.GET("/transcode/summary")) });
  const library = summary.data?.libraries.find((one) => String(one.category_id) === categoryId && (one.kind === "video" || one.kind === "audio"));
  const item = useQuery({
    queryKey: ["transcode-item", mediaObjectId],
    enabled: mediaObjectId !== undefined && summary.data !== undefined && (library !== undefined || summary.data.counts.done > 0),
    retry: false,
    queryFn: () => ok(api.GET("/transcode/items/{media_object_id}", { params: { path: { media_object_id: mediaObjectId! } } })),
  });
  return { library, item };
}

/** "Converted by Solarr" under a file the conversion replaced, with the way back while the bin still holds the original.
 *  Administrators only: others get a refusal, which shows nothing. */
function TranscodedLine({ mediaObjectId, categoryId }: { mediaObjectId: number; categoryId: string | undefined }) {
  const queryClient = useQueryClient();
  const { item } = useTranscodeItem(mediaObjectId, categoryId);
  const restore = useMutation({
    mutationFn: () => ok(api.POST("/transcode/items/{media_object_id}/restore", { params: { path: { media_object_id: mediaObjectId } } })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["transcode-item", mediaObjectId] });
      void queryClient.invalidateQueries({ queryKey: ["file-details"] });
      void queryClient.invalidateQueries({ queryKey: ["work"] });
    },
  });
  const data = item.data;
  if (!data || data.state !== "done") return null;
  const when = data.finished_at ? ` ${new Date(data.finished_at).toLocaleDateString()}` : "";
  return (
    <span className="flex flex-wrap items-center gap-2 text-xs text-ink-muted">
      {t("transcode.line.converted", { when, original: formatBytes(data.original_size_bytes ?? 0), result: formatBytes(data.result_size_bytes ?? 0) })}
      {data.restorable ? (
        <>
          {data.restorable_until && t("transcode.line.until", { date: new Date(data.restorable_until).toLocaleDateString() })}
          <button type="button" className="text-accent hover:underline" disabled={restore.isPending} onClick={() => restore.mutate()}>
            {t("transcode.line.restore")}
          </button>
        </>
      ) : (
        t("transcode.line.gone")
      )}
    </span>
  );
}

/** The server's judgement of one file against its library's target, the same one the Transcode pages list; the reasons say what is out of range. */
function TranscodeVerdict({ item, judged }: { item: components["schemas"]["TranscodeItem"] | undefined; judged: boolean }) {
  if (!item && judged) return null;
  // A file the server only knows cannot be converted: the warning beside it says so instead of a verdict.
  if (item?.state === "not_needed" && item.waiting === "read_only") return null;
  const needed = item !== undefined && ["needed", "running", "failed", "blocked"].includes(item.state);
  const label = !item
    ? t("transcode.now.verdict.unjudged")
    : item.state === "done"
      ? t("transcode.now.verdict.done")
      : needed
        ? t("transcode.now.verdict.needed")
        : t("transcode.now.verdict.notNeeded");
  const why = item?.reasons.map(reasonText).join("; ");
  return (
    <span
      title={why}
      className={`rounded-full border px-2 py-0.5 ${needed ? "border-warn text-warn" : "border-border-subtle"}`}
    >
      {label}
      {needed && why ? `: ${why}` : ""}
    </span>
  );
}

/** "Transcode now" under a file of a library with an audio or video target: converts it ahead of the queue, even when it already matches.
 *  Administrators only: others get a refusal, which shows nothing. */
/** Converting one file: whether this library offers it, why it cannot run, the question before it, and what came of it. */
export function useTranscodeAction(mediaObjectId: number | undefined, categoryId: string | undefined) {
  const { ask, dialog } = useConfirm();
  const queryClient = useQueryClient();
  const { library, item } = useTranscodeItem(mediaObjectId, categoryId);
  // An item that says its library folder is read-only cannot be converted.
  const readOnly = item.data?.waiting === "read_only";
  const run = useMutation({
    mutationFn: () => ok(api.POST("/transcode/items/{media_object_id}/run", { params: { path: { media_object_id: mediaObjectId! } } })),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ["transcode-item", mediaObjectId] });
      void queryClient.invalidateQueries({ queryKey: ["transcode-summary"] });
    },
  });
  const start = () =>
    library &&
    ask({
      title: t("transcode.now.title"),
      consequence: t("transcode.now.consequence", { library: library.name }),
      confirmLabel: t("transcode.now.confirm"),
      danger: false,
      run: () => run.mutate(),
    });
  const outcome = (
    <>
      {run.isSuccess && (
        <span>
          {t("transcode.now.started")}{" "}
          <Link to="/transcoding/files" className="text-accent hover:underline">
            {t("transcode.now.follow")}
          </Link>
        </span>
      )}
      {run.isError && <span className="text-danger">{problemText(run.error)}</span>}
    </>
  );
  return {
    offered: library !== undefined && mediaObjectId !== undefined,
    blocked: readOnly ? t("transcode.now.readOnly") : undefined,
    busy: run.isPending || run.isSuccess,
    item,
    start,
    dialog,
    outcome,
  };
}

/** A file's conversion state inside a one-line row: what was done to it, or that it is out of its library's target. */
export function TranscodeBadge({ mediaObjectId, categoryId, onlyTrouble }: { mediaObjectId: number; categoryId: string | undefined; onlyTrouble?: boolean }) {
  const { item } = useTranscodeItem(mediaObjectId, categoryId);
  const data = item.data;
  const needed = data !== undefined && (onlyTrouble ? ["running", "failed", "blocked"] : ["needed", "running", "failed", "blocked"]).includes(data.state);
  return (
    <>
      <TranscodedLine mediaObjectId={mediaObjectId} categoryId={categoryId} />
      {needed && (
        <span title={data.reasons.map(reasonText).join("; ")}>
          <Chip tone="warn">{t("transcode.now.verdict.needed")}</Chip>
        </span>
      )}
    </>
  );
}

function TranscodeNow({ mediaObjectId, categoryId }: { mediaObjectId: number; categoryId: string | undefined }) {
  const transcode = useTranscodeAction(mediaObjectId, categoryId);
  if (!transcode.offered) return null;
  return (
    <span className="flex flex-wrap items-center gap-2 text-xs text-ink-muted">
      {transcode.dialog}
      <Button disabled={transcode.busy || transcode.blocked !== undefined} title={transcode.blocked} onClick={transcode.start}>
        {t("transcode.now.button")}
      </Button>
      <TranscodeVerdict item={transcode.item.data} judged={!transcode.item.isError} />
      {transcode.blocked && <span>{transcode.blocked}</span>}
      {transcode.outcome}
    </span>
  );
}
