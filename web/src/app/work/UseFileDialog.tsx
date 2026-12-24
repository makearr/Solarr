import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Search } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { useDebouncedValue } from "../useDebouncedValue";
import { problemText } from "@/lib/useNotifications";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";

type Preview = components["schemas"]["UseFilePreview"];
type Choice = { path: string } | { media_object_id: number };

const input = "rounded-md border border-border-subtle bg-canvas px-2 py-1 text-sm text-ink";

const clock = (ms: number) => (ms > 0 ? `${Math.floor(ms / 60000)}:${String(Math.floor(ms / 1000) % 60).padStart(2, "0")}` : "?");

/** "Use a file I have": choose a file for a missing track, see it beside the track, and copy it there. */
export function UseFileDialog({
  workId,
  partId,
  title,
  categoryId,
  onClose,
}: {
  workId: number;
  partId: number;
  title: string;
  categoryId: number;
  onClose: () => void;
}) {
  const queryClient = useQueryClient();
  const [path, setPath] = useState("");
  const [typed, setTyped] = useState("");
  const [album, setAlbum] = useState<{ id: number; title: string }>();
  const [choice, setChoice] = useState<Choice>();
  const query = useDebouncedValue(typed.trim(), 300);

  const albums = useQuery({
    queryKey: ["use-file-albums", query],
    enabled: query.length >= 2,
    queryFn: () => ok(api.GET("/search", { params: { query: { q: query, media_type: "music", limit: 10 } } })),
  });
  const files = useQuery({
    queryKey: ["file-details", album?.id],
    enabled: album !== undefined,
    queryFn: () => ok(api.GET("/works/{id}/file-details", { params: { path: { id: album?.id ?? 0 } } })),
  });
  const look = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (chosen: Choice) =>
      ok(api.POST("/works/{id}/parts/{partId}/use-file", { params: { path: { id: workId, partId } }, body: { category_id: categoryId, ...chosen } })),
  });
  const place = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (preview: Preview) =>
      ok(api.POST("/works/{id}/parts/{partId}/use-file", {
        params: { path: { id: workId, partId } },
        body: { category_id: categoryId, ...(choice ?? { path: preview.path }), apply: true, anyway: preview.mismatches.length > 0 },
      })),
    onSuccess: () => void queryClient.invalidateQueries(),
  });
  const choose = (chosen: Choice) => {
    setChoice(chosen);
    place.reset();
    look.mutate(chosen);
  };
  const preview = look.data;

  return (
    <Dialog title={t("useFile.title", { title })} description={t("useFile.explain")} width="wide" onClose={onClose}>
      <div className="flex flex-col gap-3 text-sm">
        <form
          className="flex items-end gap-2"
          onSubmit={(event) => {
            event.preventDefault();
            if (path.trim() !== "") choose({ path: path.trim() });
          }}
        >
          <label className="flex min-w-0 flex-1 flex-col gap-1 text-xs text-ink-muted">
            {t("useFile.path")}
            <input value={path} onChange={(event) => setPath(event.target.value)} className={input} />
          </label>
          <Button type="submit" disabled={path.trim() === ""}>{t("useFile.look")}</Button>
        </form>
        <label className="flex flex-col gap-1 text-xs text-ink-muted">
          {t("useFile.fromLibrary")}
          <span className="relative flex items-center">
            <Search aria-hidden className="pointer-events-none absolute left-2 size-3.5" />
            <input
              value={typed}
              onChange={(event) => {
                setTyped(event.target.value);
                setAlbum(undefined);
              }}
              className={`${input} w-full pl-7`}
            />
          </span>
        </label>
        {album === undefined ? (
          <ul className="flex max-h-48 flex-col gap-1 overflow-y-auto">
            {(albums.data ?? []).map((result) => (
              <li key={result.work.id}>
                <button type="button" className="w-full rounded-md border border-border-subtle px-2 py-1 text-left hover:bg-canvas" onClick={() => setAlbum({ id: result.work.id, title: result.work.title })}>
                  {result.work.title}
                </button>
              </li>
            ))}
          </ul>
        ) : (
          <ul className="flex max-h-48 flex-col gap-1 overflow-y-auto">
            {files.data?.files.length === 0 && <li className="text-xs text-ink-muted">{t("useFile.noFiles", { title: album.title })}</li>}
            {(files.data?.files ?? []).map((file) => (
              <li key={file.media_object_id}>
                <button type="button" className="w-full break-all rounded-md border border-border-subtle px-2 py-1 text-left text-xs hover:bg-canvas" onClick={() => choose({ media_object_id: file.media_object_id })}>
                  {(file.paths.find((held) => held.primary) ?? file.paths[0])?.path}
                </button>
              </li>
            ))}
          </ul>
        )}
        <div aria-live="polite" className="flex flex-col gap-2">
          {look.isPending && <p className="text-xs text-ink-muted">{t("useFile.reading")}</p>}
          {look.isError && <p className="text-xs text-danger">{problemText(look.error)}</p>}
          {preview && !look.isPending && (
            <>
              <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-xs">
                <dt className="text-ink-muted">{t("useFile.file")}</dt>
                <dd>{preview.title} · {clock(preview.duration_ms)} · {preview.codec} {preview.bitrate_kbps > 0 ? `${preview.bitrate_kbps} kbps` : ""}</dd>
                <dt className="text-ink-muted">{t("useFile.track")}</dt>
                <dd>{preview.track_title} · {clock(preview.track_duration_ms)}</dd>
                <dt className="text-ink-muted">{t("useFile.copyTo")}</dt>
                <dd className="break-all">{preview.planned_path}</dd>
              </dl>
              {preview.mismatches.includes("track") && <p className="text-xs text-danger">{t("useFile.otherTrack")}</p>}
              {preview.mismatches.includes("length") && <p className="text-xs text-danger">{t("useFile.otherLength")}</p>}
              {!preview.recognised && <p className="text-xs text-ink-muted">{t("useFile.notRecognised")}</p>}
              {place.isSuccess ? (
                <p className="text-xs">{t("useFile.queued")}</p>
              ) : (
                <div className="flex items-center gap-3">
                  <Button onClick={() => place.mutate(preview)} disabled={place.isPending}>
                    {preview.mismatches.length > 0 ? t("useFile.anyway") : t("useFile.copy")}
                  </Button>
                  {place.isError && <span className="text-xs text-danger">{problemText(place.error)}</span>}
                </div>
              )}
            </>
          )}
        </div>
      </div>
    </Dialog>
  );
}
