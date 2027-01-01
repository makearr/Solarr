import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, type MessageKey } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { Failed, ReadFailed } from "@/ui/Failed";
import { Chip } from "@/ui/Chip";
import { Dialog } from "@/ui/Dialog";
import { inputStyle, labelStyle } from "@/ui/form";
import { showToast } from "@/lib/toast";
import { problemText } from "@/lib/useNotifications";

type Track = components["schemas"]["SubtitleTrack"];

/** What a track is, in words: its language, where it lives, and the forced and hearing-impaired marks. */
export function trackLabel(track: Track): { text: string; marks: string[] } {
  const marks = [t(track.source === "sidecar" ? "subtitles.sidecar" : "subtitles.embedded")];
  if (track.forced) marks.push(t("subtitles.forced"));
  if (track.hearing_impaired) marks.push(t("subtitles.hearingImpaired"));
  if (track.sync_offset_ms) marks.push(t("subtitles.moved", { seconds: `${track.sync_offset_ms > 0 ? "+" : ""}${(track.sync_offset_ms / 1000).toFixed(1)}` }));
  return { text: track.language?.toUpperCase() ?? t("subtitles.unknownLanguage"), marks };
}

/** The subtitles of each video file of a work, embedded and beside the file. */
export function SubtitlesPanel({ workId }: { workId: number }) {
  const [searching, setSearching] = useState<number | null>(null);
  const subtitles = useQuery({
    queryKey: ["work-subtitles", workId],
    queryFn: () => ok(api.GET("/works/{id}/subtitles", { params: { path: { id: workId } } })),
  });
  if (subtitles.isError) return <ReadFailed error={subtitles.error} />;
  const files = subtitles.data?.files ?? [];
  if (files.length === 0) return null;
  return (
    <section className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-3">
      <h2 className="text-sm font-semibold">{t("subtitles.title")}</h2>
      {files.map((file) => (
        <div key={file.media_object_id} className="flex flex-col gap-1">
          <span className="flex items-center gap-2">
            <span className="min-w-0 flex-1 break-all font-mono text-xs text-ink-muted">{file.path}</span>
            <Button variant="ghost" onClick={() => setSearching(file.media_object_id)}>
              {t("subtitleSearch.open")}
            </Button>
          </span>
          <span className="flex flex-wrap gap-1">
            {file.tracks.length === 0 && <span className="text-xs text-ink-muted">{t("subtitles.none")}</span>}
            {file.tracks.map((track, index) => {
              const label = trackLabel(track);
              return (
                <Chip key={index} title={track.file_name ?? track.format}>
                  {label.text} · {label.marks.join(", ")}
                </Chip>
              );
            })}
          </span>
        </div>
      ))}
      {searching !== null && <SubtitleSearchDialog workId={workId} mediaObjectId={searching} onClose={() => setSearching(null)} />}
    </section>
  );
}

const HEARING_RULE = {
  keep: "subtitleSearch.hearingKeep", drop: "subtitleSearch.hearingDrop", prefer: "subtitleSearch.hearingPrefer", fallback: "subtitleSearch.hearingFallback",
} as const;
type HearingRule = keyof typeof HEARING_RULE;

type Candidate = components["schemas"]["SubtitleCandidate"];

/** Manual search: ask every provider for one language, see each candidate's score broken into parts, download or block one. */
export function SubtitleSearchDialog({ workId, mediaObjectId, onClose }: { workId: number; mediaObjectId: number; onClose: () => void }) {
  const queryClient = useQueryClient();
  const [language, setLanguage] = useState("en");
  const [forced, setForced] = useState(false);
  const [hearing, setHearing] = useState<"" | HearingRule>("");
  const [asked, setAsked] = useState<{ language: string; forced: boolean; hearing: "" | HearingRule } | null>(null);
  const search = useQuery({
    queryKey: ["subtitle-search", workId, mediaObjectId, asked],
    enabled: asked !== null,
    queryFn: () =>
      ok(api.GET("/works/{id}/subtitles/search", { params: { path: { id: workId }, query: { media_object_id: mediaObjectId, language: asked?.language ?? "", forced: asked?.forced, hearing_impaired: asked?.hearing || undefined } } })),
  });
  const choice = (candidate: Candidate) => ({
    media_object_id: mediaObjectId,
    provider: candidate.provider,
    id: candidate.id,
    language: candidate.language,
    forced: candidate.forced,
    hearing_impaired: candidate.hearing_impaired,
  });
  const download = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (candidate: Candidate) => ok(api.POST("/works/{id}/subtitles/download", { params: { path: { id: workId } }, body: choice(candidate) })),
    onSuccess: () => {
      showToast({ tone: "success", message: t("subtitleSearch.done") });
      void queryClient.invalidateQueries({ queryKey: ["work-subtitles", workId] });
    },
    onError: (error) => showToast({ tone: "error", message: (error as { status?: number }).status === 409 ? t("subtitleSearch.taken") : problemText(error) }),
  });
  const block = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (candidate: Candidate) => ok(api.POST("/works/{id}/subtitles/block", { params: { path: { id: workId } }, body: choice(candidate) })),
    onSuccess: () => {
      showToast({ tone: "success", message: t("subtitleSearch.blocked") });
      void search.refetch();
    },
    onError: (error) => showToast({ tone: "error", message: problemText(error) }),
  });
  return (
    <Dialog title={t("subtitleSearch.title")} width="wide" onClose={onClose}>
      <div className="flex flex-wrap items-end gap-3">
        <label className={labelStyle}>
          {t("subtitleSearch.language")}
          <input className={`${inputStyle} w-24`} maxLength={2} value={language} onChange={(event) => setLanguage(event.target.value.toLowerCase())} />
        </label>
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={forced} onChange={(event) => setForced(event.target.checked)} />
          {t("subtitleSearch.forced")}
        </label>
        <label className={labelStyle}>
          {t("subtitleSearch.hearing")}
          <select className={inputStyle} value={hearing} onChange={(event) => setHearing(event.target.value as typeof hearing)}>
            <option value="">{t("subtitleSearch.hearingLibrary")}</option>
            {Object.entries(HEARING_RULE).map(([rule, label]) => (
              <option key={rule} value={rule}>{t(label)}</option>
            ))}
          </select>
        </label>
        <Button busy={search.isFetching} disabled={!/^[a-z]{2}$/.test(language)} onClick={() => setAsked({ language, forced, hearing })}>
          {t("subtitleSearch.search")}
        </Button>
      </div>
      {search.isError && <Failed error={search.error} className="mt-2 text-xs text-danger">{t("subtitleSearch.error")}</Failed>}
      {search.data && <p className="mt-2 text-xs text-ink-muted">{t("subtitleSearch.ruleUsed", { rule: t(HEARING_RULE[search.data.hearing_impaired_rule]) })}</p>}
      {search.data && search.data.failed_providers.length > 0 && (
        <p className="mt-2 text-xs text-ink-muted">{t("subtitleSearch.failed", { providers: search.data.failed_providers.join(", ") })}</p>
      )}
      {search.data && search.data.candidates.length === 0 && <p className="mt-2 text-xs text-ink-muted">{t("subtitleSearch.none")}</p>}
      <ul className="mt-2 flex flex-col gap-2">
        {search.data?.candidates.map((candidate) => (
          <li key={`${candidate.provider}/${candidate.id}`} className="flex flex-col gap-1 rounded-md border border-border-subtle p-2">
            <div className="flex flex-wrap items-center gap-2 text-xs">
              <span className="font-medium">{candidate.provider}</span>
              <span>{candidate.language.toUpperCase()}</span>
              {candidate.hash_match && <Chip>{t("subtitleSearch.hash")}</Chip>}
              {candidate.hearing_impaired && <Chip>{t("subtitles.hearingImpaired")}</Chip>}
              {candidate.forced && <Chip>{t("subtitles.forced")}</Chip>}
              {candidate.rejected ? <Chip>{t(`subtitleSearch.rejected.${candidate.rejected}` as MessageKey)}</Chip> : <Chip>{t("subtitleSearch.score", { score: candidate.score })}</Chip>}
              <span className="text-ink-muted">{t("subtitleSearch.downloads", { count: candidate.downloads })}</span>
              <span className="ml-auto flex gap-1">
                <Button disabled={!!candidate.rejected || download.isPending} onClick={() => download.mutate(candidate)}>
                  {t("subtitleSearch.download")}
                </Button>
                <Button variant="ghost" disabled={candidate.rejected === "blocked" || block.isPending} onClick={() => block.mutate(candidate)}>
                  {t("subtitleSearch.block")}
                </Button>
              </span>
            </div>
            {candidate.release && <span className="break-all font-mono text-xs text-ink-muted">{candidate.release}</span>}
            {!candidate.rejected && (
              <span className="text-xs text-ink-muted">
                {candidate.components.map((part) => `${t(`subtitleSearch.component.${part.name}` as MessageKey)} ${part.points > 0 ? "+" : ""}${part.points}`).join(" · ")}
              </span>
            )}
          </li>
        ))}
      </ul>
    </Dialog>
  );
}
