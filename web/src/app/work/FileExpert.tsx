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
import { useConfirm } from "@/ui/useConfirm";

import { formatSize } from "./workFormat";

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
        <TranscodedLine mediaObjectId={mediaObjectId} />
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
          {place.primary && detail.paths.length > 1 && <Chip>primary</Chip>}
        </span>
      ))}
      {expert?.renames !== undefined &&
        (move ? (
          <span className="flex flex-col gap-0.5">
            <span className="text-warn">A rename would name it differently:</span>
            <span className="break-all font-mono text-ink-muted">{move.dest_rel_path}</span>
          </span>
        ) : (
          <span className="text-ink-muted">A rename would leave its name as it is.</span>
        ))}
      <span className="flex flex-wrap items-center gap-1.5">
        {detail.same_bytes > 0 && <Chip tone="warn">{detail.same_bytes} other {detail.same_bytes === 1 ? "file" : "files"} with the same bytes</Chip>}
        {detail.same_picture > 0 && <Chip tone="warn">{detail.same_picture} other {detail.same_picture === 1 ? "video" : "videos"} with the same picture</Chip>}
        {detail.same_bytes === 0 && detail.same_picture === 0 && <span className="text-ink-muted">{t("fileExpert.noDuplicateCandidates")}</span>}
      </span>
      <TranscodedLine mediaObjectId={mediaObjectId} />
      <TranscodeNow mediaObjectId={mediaObjectId} categoryId={library} />
    </span>
  );
}

/** "Converted by Solarr" under a file the conversion replaced, with the way back while the bin still holds the original.
 *  Administrators only: others get a refusal, which shows nothing. */
export function TranscodedLine({ mediaObjectId }: { mediaObjectId: number }) {
  const queryClient = useQueryClient();
  const item = useQuery({
    queryKey: ["transcode-item", mediaObjectId],
    retry: false,
    queryFn: () => ok(api.GET("/transcode/items/{media_object_id}", { params: { path: { media_object_id: mediaObjectId } } })),
  });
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
      {t("transcode.line.converted", { when, original: formatSize(data.original_size_bytes ?? 0), result: formatSize(data.result_size_bytes ?? 0) })}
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
export function TranscodeNow({ mediaObjectId, categoryId }: { mediaObjectId: number; categoryId: string | undefined }) {
  const { ask, dialog } = useConfirm();
  const queryClient = useQueryClient();
  const summary = useQuery({ queryKey: ["transcode-summary"], retry: false, queryFn: () => ok(api.GET("/transcode/summary")) });
  // The same read as the conversion line: an item that says its library folder is read-only cannot be converted.
  const item = useQuery({
    queryKey: ["transcode-item", mediaObjectId],
    retry: false,
    queryFn: () => ok(api.GET("/transcode/items/{media_object_id}", { params: { path: { media_object_id: mediaObjectId } } })),
  });
  const readOnly = item.data?.waiting === "read_only";
  const run = useMutation({
    mutationFn: () => ok(api.POST("/transcode/items/{media_object_id}/run", { params: { path: { media_object_id: mediaObjectId } } })),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ["transcode-item", mediaObjectId] });
      void queryClient.invalidateQueries({ queryKey: ["transcode-summary"] });
    },
  });
  const library = summary.data?.libraries.find((one) => String(one.category_id) === categoryId && (one.kind === "video" || one.kind === "audio"));
  if (!library) return null;
  return (
    <span className="flex flex-wrap items-center gap-2 text-xs text-ink-muted">
      {dialog}
      <Button
        disabled={run.isPending || run.isSuccess || readOnly}
        title={readOnly ? t("transcode.now.readOnly") : undefined}
        onClick={() =>
          ask({
            title: t("transcode.now.title"),
            consequence: t("transcode.now.consequence", { library: library.name }),
            confirmLabel: t("transcode.now.confirm"),
            danger: false,
            run: () => run.mutate(),
          })
        }
      >
        {t("transcode.now.button")}
      </Button>
      <TranscodeVerdict item={item.data} judged={!item.isError} />
      {readOnly && <span>{t("transcode.now.readOnly")}</span>}
      {run.isSuccess && (
        <span>
          {t("transcode.now.started")}{" "}
          <Link to="/transcode" search={{ page: "files" }} className="text-accent hover:underline">
            {t("transcode.now.follow")}
          </Link>
        </span>
      )}
      {run.isError && <span className="text-danger">{problemText(run.error)}</span>}
    </span>
  );
}
