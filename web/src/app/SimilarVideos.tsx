import { ItemPath } from "./ItemPath";
import { t } from "@/lib/i18n";
import { usePreference } from "@/lib/usePreference";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { useLibraries } from "@/lib/resources";
import { sizeOff } from "@/lib/targetCloseness";
import { Button } from "@/ui/Button";
import { Chip } from "@/ui/Chip";
import { Failed } from "@/ui/Failed";
import { inputStyle } from "@/ui/form";

import { FileThumb } from "./FileThumb";
import { PlayButton } from "./player/PlayButton";
import { TargetChip } from "./work/TargetChip";
import { fileTagChips, relativeTime } from "./work/workFormat";
import { formatBytes } from "@/lib/format";

type Group = components["schemas"]["SimilarVideoReport"]["groups"][number];
type Video = Group["videos"][number];
type Level = "exact" | "high" | "medium" | "low" | "lowest";
type Action = "link" | "recycle";

/** One library's videos, or every library's (administrators only). */
export type SimilarScope = { categoryId: number } | "everywhere";

const LEVELS: readonly { id: Level; label: string; help: string }[] = [
  { id: "exact", label: t("similarVideos.exact"), help: t("similarVideos.identicalPictureHashes") },
  { id: "high", label: t("transcode.setup.strength.strong"), help: t("similarVideos.upTo4Of64Bits") },
  { id: "medium", label: t("transcode.setup.strength.medium"), help: t("similarVideos.upTo8BitsApart") },
  { id: "low", label: t("transcode.setup.strength.low"), help: t("similarVideos.upTo10BitsApartFinds") },
  { id: "lowest", label: t("qualityProfileEditor.lowest"), help: t("similarVideos.upTo14BitsApartFinds") },
];

const extensionOf = (path: string) => (path.match(/\.[^./\\]+$/)?.[0] ?? "").toLowerCase();
const episodeTokenOf = (path: string) => path.match(/S\d+E\d+/i)?.[0]?.toUpperCase() ?? "";

/** Names of two episodes of one series outweigh a picture match (shared openings hash alike); two series' numbers differ by nature. */
export const namesOtherEpisodes = (videos: readonly Pick<Video, "path" | "work_id">[]) => {
  const tokensByWork = new Map<number, Set<string>>();
  for (const video of videos) {
    const token = episodeTokenOf(video.path);
    if (token === "") continue;
    const tokens = tokensByWork.get(video.work_id) ?? new Set<string>();
    tokens.add(token);
    tokensByWork.set(video.work_id, tokens);
  }
  return [...tokensByWork.values()].some((tokens) => tokens.size > 1);
};

const formatDuration = (ms: number) => {
  const seconds = Math.round(ms / 1000);
  return `${Math.floor(seconds / 3600)}:${String(Math.floor((seconds % 3600) / 60)).padStart(2, "0")}:${String(seconds % 60).padStart(2, "0")}`;
};

/** Merging links the dropped file to the kept one: the same library, and a file of the same kind to link to. */
const mergeable = (video: Video, keep: Video) => video.category_id === keep.category_id && extensionOf(video.path) === extensionOf(keep.path);

/** How far a file is from the library's target, either way; a file with no target to judge by is furthest. */
const distanceFromTarget = (video: Video) => (video.file.target_size_pct == null ? Number.POSITIVE_INFINITY : sizeOff(video.file.target_size_pct));

/** The file to keep unasked: the one closest to its library's target, the larger on a tie (and the largest when no target judges). */
export function closestToTarget(videos: readonly Video[]): Video {
  return videos.reduce((best, video) => {
    const [here, there] = [distanceFromTarget(video), distanceFromTarget(best)];
    return here < there || (here === there && video.size_bytes > best.size_bytes) ? video : best;
  });
}

/** How many of the 64 bits of the two videos' picture hashes differ. */
export function bitsApart(first: string, second: string): number {
  let rest = BigInt(`0x${first}`) ^ BigInt(`0x${second}`);
  let count = 0;
  while (rest > 0n) {
    count += Number(rest & 1n);
    rest >>= 1n;
  }
  return count;
}

const nameOf = (path: string) => path.slice(path.lastIndexOf("/") + 1);

type Pending = { drops: Video[]; action: Action };

function GroupCard({ group, scope, libraryName }: { group: Group; scope: SimilarScope; libraryName: (id: number) => string }) {
  const queryClient = useQueryClient();
  const [kept, setKept] = useState<ReadonlySet<number>>(() => new Set([closestToTarget(group.videos).media_object_id]));
  const [pending, setPending] = useState<Pending | null>(null);
  const keptVideos = group.videos.filter((video) => kept.has(video.media_object_id));
  // The file merges link to, and the one the bits apart are counted from: the kept file nearest the target.
  const primary = keptVideos.length > 0 ? closestToTarget(keptVideos) : undefined;
  const unkept = group.videos.filter((video) => !kept.has(video.media_object_id));
  const actionOf = (video: Video, action: Action): Action => (action === "link" && primary && mergeable(video, primary) ? "link" : "recycle");
  const apply = useMutation({
    meta: { handlesErrors: true },
    mutationFn: ({ drops, action }: Pending) => {
      const resolved = drops.map((video) => ({ media_object_id: video.media_object_id, action: actionOf(video, action) }));
      // Only a merge needs a file that stays; deleting works with none.
      const body = { keep_media_object_id: resolved.some((drop) => drop.action === "link") ? primary?.media_object_id : undefined, drop: resolved };
      return scope === "everywhere"
        ? ok(api.POST("/duplicates/similar-videos/resolve", { body }))
        : ok(api.POST("/categories/{id}/duplicates/resolve", { params: { path: { id: scope.categoryId } }, body }));
    },
    onSuccess: () => {
      setPending(null);
      void queryClient.invalidateQueries({ queryKey: ["similar-videos"] });
    },
  });
  const done = apply.data;
  const toggle = (video: Video) => {
    // What waits for a yes was asked about the files as they were ticked before.
    setPending(null);
    setKept((current) => {
      const next = new Set(current);
      if (!next.delete(video.media_object_id)) next.add(video.media_object_id);
      return next;
    });
  };
  const freed = unkept.reduce((total, video) => total + video.size_bytes, 0);
  const linking = pending?.drops.filter((video) => actionOf(video, pending.action) === "link") ?? [];
  const deleting = pending?.drops.filter((video) => actionOf(video, pending.action) === "recycle") ?? [];
  return (
    <li className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-3 text-xs">
      <div className="flex flex-wrap items-baseline gap-x-3">
        <span className="font-medium">{t("similarVideos.filesAtMostOf64Bits", { count: group.videos.length, max_distance: group.max_distance })}</span>
        <span className="ml-auto text-ink-muted">{t("similarVideos.freesUpTo", { freed: formatBytes(freed) })}</span>
      </div>
      {group.videos.map((video) => {
        const isKept = kept.has(video.media_object_id);
        const bits = primary && primary.media_object_id !== video.media_object_id ? bitsApart(primary.mean_hash, video.mean_hash) : undefined;
        const canMerge = primary !== undefined && !isKept && mergeable(video, primary);
        return (
          <div key={video.media_object_id} className={`flex gap-2 rounded-md border px-2.5 py-1.5 ${isKept ? "border-accent bg-accent/5" : "border-border-subtle"}`}>
            <FileThumb mediaObjectId={video.media_object_id} kind="sheet" />
            <div className="flex min-w-0 flex-1 flex-col gap-1">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
              <label className="flex items-center gap-1.5">
                <input type="checkbox" checked={isKept} onChange={() => toggle(video)} aria-label={t("similarVideos.keep", { work_title: video.work_title || nameOf(video.path) })} />
                <span className="font-medium">{isKept ? t("duplicates.keep") : t("similarVideos.notKept")}</span>
              </label>
              {video.work_id > 0 ? (
                <Link
                  to="/library/$categoryId/works/$workId"
                  params={{ categoryId: String(video.category_id), workId: String(video.work_id) }}
                  className="text-sm font-medium hover:underline"
                  title={t("similarVideos.openItInIts")}
                >
                  {video.work_title || nameOf(video.path)}
                </Link>
              ) : (
                <span className="text-sm font-medium">{nameOf(video.path)}</span>
              )}
              <PlayButton extension={video.file.extension} item={{ mediaObjectId: video.media_object_id, title: video.work_title || nameOf(video.path), durationMs: video.duration_ms || undefined, file: video.file }} />
              {scope === "everywhere" && <Chip>{libraryName(video.category_id)}</Chip>}
              {bits !== undefined && <Chip title={t("similarVideos.bitsOfThe64")}>{t("similarVideos.apart", { bits })}</Chip>}
              {video.duration_ms > 0 && <span className="text-ink-muted">{formatDuration(video.duration_ms)}</span>}
            </div>
            <div className="flex flex-wrap items-center gap-1">
              {fileTagChips(video.file).map((chip) => (
                <Chip key={chip.text} tone={chip.tone} title={chip.title}>{chip.text}</Chip>
              ))}
              <TargetChip file={video.file} />
            </div>
            <ItemPath workId={video.work_id} path={video.path} className="break-all font-mono text-ink-muted" />
            {video.path_count > 1 && <span className="text-warn">{t("similarVideos.linkedAt", { count: video.path_count })}</span>}
            {!done && (
              <div className="flex flex-wrap gap-2">
                {!isKept && (
                  <Button
                    disabled={!canMerge}
                    title={canMerge ? undefined : primary ? t("similarVideos.mergeScope") : t("similarVideos.keepAtLeastOneFile")}
                    onClick={() => setPending({ drops: [video], action: "link" })}
                  >
                    {t("similarVideos.mergeIntoTheKept")}
                  </Button>
                )}
                <Button onClick={() => setPending({ drops: [video], action: "recycle" })}>{t("tags.delete")}</Button>
              </div>
            )}
            </div>
          </div>
        );
      })}
      {namesOtherEpisodes(group.videos) && <p className="text-warn">{t("similarVideos.theseFileNamesSay")}</p>}
      {primary === undefined && !done && <p className="text-ink-muted">{t("similarVideos.tickAFileTo")}</p>}
      {done ? (
        <p className="text-ok">
          {t("similarVideos.doneMergedDeleted", { linked: done.linked, recycled: done.recycled })}
          {done.problems.map((problem) => (
            <span key={problem} className="block text-warn">{problem}</span>
          ))}
        </p>
      ) : pending ? (
        <div className="flex flex-col gap-2 rounded-md border border-warn p-2">
          {linking.length > 0 && (
            <p>
              <span className="font-medium">{t("similarVideos.merge")}</span>{" "}{t("similarVideos.isKeptLocationBecomeAHardlink", { path: nameOf((primary as Video).path), valueCount: linking.length })}
              {linking.map((video) => (
                <span key={video.media_object_id} className="block break-all font-mono text-ink-muted">{video.path}</span>
              ))}
            </p>
          )}
          {deleting.length > 0 && (
            <p>
              <span className="font-medium text-warn">{t("similarVideos.delete")}</span>{" "}{t("similarVideos.movedToTheRecycleBinRestorable", { valueCount: deleting.length })}
              {deleting.map((video) => (
                <span key={video.media_object_id} className="block break-all font-mono text-ink-muted">{video.path}</span>
              ))}
            </p>
          )}
          <div className="flex gap-2">
            <Button onClick={() => apply.mutate(pending)} disabled={apply.isPending}>{apply.isPending ? t("importInspect.working") : t("similarVideos.confirm")}</Button>
            <Button onClick={() => setPending(null)}>{t("mediaServers.cancel")}</Button>
          </div>
        </div>
      ) : (
        <div className="flex flex-wrap gap-2">
          {primary && unkept.length > 1 && (
            <>
              <Button onClick={() => setPending({ drops: unkept, action: "link" })}>{t("similarVideos.mergeAllTheOthersInto")}</Button>
              <Button onClick={() => setPending({ drops: unkept, action: "recycle" })}>{t("similarVideos.deleteAllTheOthers")}</Button>
            </>
          )}
          <Button onClick={() => setPending({ drops: group.videos, action: "recycle" })}>{t("similarVideos.deleteAllVideosFiles", { videos: group.videos.length })}</Button>
        </div>
      )}
      {apply.isError && <Failed error={apply.error}>{t("similarVideos.thatCouldNotBeDone")}</Failed>}
    </li>
  );
}

/** Videos that look like one cut in several encodes, by perceptual hash, with the similarity chosen as in Stash. The
 *  user picks which file stays; the others are merged into it or deleted. */
export function SimilarVideos({ scope }: { scope: SimilarScope }) {
  const search = useSearch({ strict: false }) as { level?: string; library?: string };
  const navigate = useNavigate();
  // The choice is kept for next time.
  const [preferred, setPreferred] = usePreference<Level>("similar-videos.level", "high");
  const known = (value: string | undefined): value is Level => LEVELS.some((entry) => entry.id === value);
  const level: Level = known(search.level) ? search.level : known(preferred) ? preferred : "high";
  const libraries = useLibraries();
  const report = useQuery({
    queryKey: ["similar-videos", scope === "everywhere" ? "everywhere" : scope.categoryId, level],
    refetchOnMount: "always",
    // The first comparison is a queued job; look again until it has stored its groups.
    refetchInterval: (query) => (query.state.data?.computed_at === 0 ? 5000 : false),
    queryFn: () =>
      scope === "everywhere"
        ? ok(api.GET("/duplicates/similar-videos", { params: { query: { level } } }))
        : ok(api.GET("/categories/{id}/similar-videos", { params: { path: { id: scope.categoryId }, query: { level } } })),
  });
  const refresh = useMutation({
    mutationFn: () => ok(api.POST("/duplicates/similar-videos/refresh")),
  });
  const libraryName = (id: number) => libraries.data?.find((library) => library.id === id)?.name ?? `Library ${id}`;
  const data = report.data;
  // Libraries that hold a file of some group, with how many groups touch each; "All" is every library's groups.
  const groupsByLibrary = new Map<number, number>();
  for (const group of data?.groups ?? []) {
    for (const id of new Set(group.videos.map((video) => video.category_id))) groupsByLibrary.set(id, (groupsByLibrary.get(id) ?? 0) + 1);
  }
  const chosenLibrary = scope === "everywhere" && search.library && groupsByLibrary.has(Number(search.library)) ? Number(search.library) : undefined;
  const shown = (data?.groups ?? []).filter((group) => chosenLibrary === undefined || group.videos.some((video) => video.category_id === chosenLibrary));
  return (
    <section className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-4">
      <div className="flex flex-wrap items-center gap-3">
        <h2 className="text-sm font-medium">{t("similarVideos.title")}</h2>
        {scope === "everywhere" && (
          <label className="ml-auto flex items-center gap-1.5 text-xs text-ink-muted">
            {t("addDialog.library")}
            <select
              aria-label={t("addDialog.library")}
              className={inputStyle}
              value={chosenLibrary ?? ""}
              onChange={(event) => void navigate({ to: ".", search: (previous: object) => ({ ...previous, library: event.target.value || undefined }), replace: true })}
            >
              <option value="">{t("similarVideos.all")}</option>
              {[...groupsByLibrary].map(([id, count]) => (
                <option key={id} value={id}>{libraryName(id)} ({count})</option>
              ))}
            </select>
          </label>
        )}
        <label className={`${scope === "everywhere" ? "" : "ml-auto "}flex min-w-0 items-center gap-1.5 text-xs text-ink-muted max-sm:w-full`}>
          {t("similarVideos.similarity")}
          <select
            aria-label={t("similarVideos.similarity")}
            className={`${inputStyle} min-w-0 max-sm:flex-1`}
            value={level}
            onChange={(event) => {
              setPreferred(event.target.value as Level);
              void navigate({ to: ".", search: (previous: object) => ({ ...previous, level: event.target.value }), replace: true });
            }}
          >
            {LEVELS.map((entry) => (
              <option key={entry.id} value={entry.id}>{entry.label} — {entry.help}</option>
            ))}
          </select>
        </label>
      </div>
      <p className="max-w-xl text-xs text-ink-muted">
        {t("similarVideos.intro", { scope: scope === "everywhere" ? ", in any library" : "" })}{data?.limited ? ` ${t("similarVideos.limited")}` : ""}
      </p>
      {data && (
        <p className="flex flex-wrap items-center gap-2 text-xs text-ink-muted">
          {data.computed_at === 0 ? t("similarVideos.comparingTheVideosForThe") : t("similarVideos.comparedTheComparisonRunsEveryNight", { computed_at: relativeTime(data.computed_at) })}
          {scope === "everywhere" && (
            <Button busy={refresh.isPending} disabled={refresh.isSuccess} onClick={() => refresh.mutate()}>
              {refresh.isSuccess ? t("similarVideos.queuedReloadInA") : t("similarVideos.compareAgainNow")}
            </Button>
          )}
        </p>
      )}
      {data && !data.hashing_enabled && (
        <p className="text-xs text-warn">
          {t("similarVideos.hashingOff")}{scope === "everywhere" ? "" : ` ${t("similarVideos.hashingOffAdmin")}`}
        </p>
      )}
      {report.isLoading && <p className="text-xs text-ink-muted">{t("duplicates.looking")}</p>}
      {report.isError && <p className="text-xs text-danger">{t("duplicates.theReportCouldNot")}</p>}
      {data && shown.length === 0 && <p className="text-xs text-ink-muted">{t("similarVideos.noSimilarVideosFound")}</p>}
      {data && shown.length > 0 && (
        <ul className="flex flex-col gap-3">
          {shown.map((group) => (
            <GroupCard key={group.videos.map((video) => video.media_object_id).join("-")} group={group} scope={scope} libraryName={libraryName} />
          ))}
        </ul>
      )}
    </section>
  );
}
