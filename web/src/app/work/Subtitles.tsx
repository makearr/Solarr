import { useQuery } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { Chip } from "@/ui/Chip";

type Track = components["schemas"]["SubtitleTrack"];

/** What a track is, in words: its language, where it lives, and the forced and hearing-impaired marks. */
export function trackLabel(track: Track): { text: string; marks: string[] } {
  const marks = [t(track.source === "sidecar" ? "subtitles.sidecar" : "subtitles.embedded")];
  if (track.forced) marks.push(t("subtitles.forced"));
  if (track.hearing_impaired) marks.push(t("subtitles.hearingImpaired"));
  return { text: track.language?.toUpperCase() ?? t("subtitles.unknownLanguage"), marks };
}

/** The subtitles of each video file of a work, embedded and beside the file. */
export function SubtitlesPanel({ workId }: { workId: number }) {
  const subtitles = useQuery({
    queryKey: ["work-subtitles", workId],
    queryFn: () => ok(api.GET("/works/{id}/subtitles", { params: { path: { id: workId } } })),
  });
  if (subtitles.isError) return <p className="text-xs text-danger">{t("subtitles.couldNotRead")}</p>;
  const files = subtitles.data?.files ?? [];
  if (files.length === 0) return null;
  return (
    <section className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-3">
      <h2 className="text-sm font-semibold">{t("subtitles.title")}</h2>
      {files.map((file) => (
        <div key={file.media_object_id} className="flex flex-col gap-1">
          <span className="break-all font-mono text-xs text-ink-muted">{file.path}</span>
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
    </section>
  );
}
