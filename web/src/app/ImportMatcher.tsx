import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { formatPlaytime } from "@/lib/format";
import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";

import { IdentifyAs, type IdentityChoice, queryFromPath } from "./IdentifyAs";
import { assign, assignmentsOf, lengthsDiffer, pairsOf, trackKey, type Assignments } from "./importPairs";

type Unit = components["schemas"]["ImportUnit"];
type Pairing = components["schemas"]["ImportPairing"];

/** A held folder's files beside an album's tracks: drag a file onto a track, or pick the track on the file's own row,
 *  then place exactly that. */
export function ImportMatcher({ sessionId, unit, categoryId, onClose }: { sessionId: number; unit: Unit; categoryId: number; onClose: () => void }) {
  const [album, setAlbum] = useState<IdentityChoice>();
  const [fingerprint, setFingerprint] = useState(false);
  const [choosing, setChoosing] = useState(false);
  const pairing = useQuery({
    queryKey: ["import-pairing", sessionId, unit.id, album?.provider, album?.external_id, fingerprint],
    retry: false,
    // A person's re-pairing would be lost to a refetch.
    staleTime: Infinity,
    gcTime: 0,
    queryFn: () =>
      ok(api.POST("/import/sessions/{id}/units/{unitId}/pairing", {
        params: { path: { id: sessionId, unitId: unit.id } },
        body: { provider: album?.provider, external_id: album?.external_id, fingerprint },
      })),
  });
  const problem = pairing.isError ? ((pairing.error as { detail?: string }).detail ?? t("importMatcher.notRead")) : null;

  return (
    <Dialog title={t("importMatcher.title")} width="wide" onClose={onClose}>
      <div className="flex flex-col gap-3 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <span className="min-w-0 flex-1 truncate">
            {pairing.data ? `${pairing.data.artist} - ${pairing.data.title}` : (unit.rel_path || unit.file_name)}
          </span>
          <Button onClick={() => setChoosing(!choosing)}>{t("importMatcher.otherAlbum")}</Button>
          <Button onClick={() => setFingerprint(true)} disabled={fingerprint || pairing.isFetching}>{t("importMatcher.fingerprint")}</Button>
        </div>
        {choosing ? (
          <IdentifyAs
            categoryId={categoryId}
            guess={queryFromPath(`${unit.rel_path}/`)}
            busy={false}
            failed={null}
            onPlace={(choice) => {
              setAlbum(choice);
              setChoosing(false);
            }}
          />
        ) : pairing.data ? (
          <Matching key={`${pairing.data.release_id}:${fingerprint}`} sessionId={sessionId} unitId={unit.id} pairing={pairing.data} fingerprinted={fingerprint} onClose={onClose} />
        ) : (
          <p className="h-64 text-xs text-ink-muted" aria-live="polite">{problem ?? t("importMatcher.reading")}</p>
        )}
      </div>
    </Dialog>
  );
}

function Matching({ sessionId, unitId, pairing, fingerprinted, onClose }: { sessionId: number; unitId: number; pairing: Pairing; fingerprinted: boolean; onClose: () => void }) {
  const queryClient = useQueryClient();
  const [assigned, setAssigned] = useState<Assignments>(() => assignmentsOf(pairing.files));
  const pairs = pairsOf(assigned);
  const commit = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () =>
      ok(api.POST("/import/sessions/{id}/units/{unitId}/commit", {
        params: { path: { id: sessionId, unitId } },
        body: { provider: pairing.provider, external_id: pairing.external_id, release_id: pairing.release_id, pairs },
      })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["import-units", sessionId] });
      void queryClient.invalidateQueries({ queryKey: ["import-sessions"] });
      onClose();
    },
  });
  const fileOf = new Map(Object.entries(assigned).map(([path, key]) => [key, pairing.files.find((file) => file.rel_path === path)]));
  const name = (path: string) => path.slice(path.lastIndexOf("/") + 1);

  return (
    <div className="flex flex-col gap-2">
      {fingerprinted && <p className="text-xs text-ink-muted">{t("importMatcher.recognised", { count: pairing.fingerprinted, total: pairing.files.length })}</p>}
      <div className="grid max-h-[50vh] grid-cols-2 gap-3 overflow-hidden text-xs">
        <ul className="flex flex-col gap-1 overflow-y-auto" aria-label={t("importMatcher.files")}>
          {pairing.files.map((file) => (
            <li
              key={file.rel_path}
              draggable
              onDragStart={(event) => event.dataTransfer.setData("text/plain", file.rel_path)}
              className={`flex cursor-grab flex-col gap-1 rounded-md border p-2 ${assigned[file.rel_path] ? "border-border-subtle" : "border-caution"}`}
            >
              <span className="truncate font-medium" title={file.rel_path}>{name(file.rel_path)}</span>
              <span className="text-ink-muted">
                {[formatPlaytime(file.duration_ms), file.codec.toUpperCase(), file.bitrate_kbps > 0 ? t("importMatcher.kbps", { rate: file.bitrate_kbps }) : ""].filter(Boolean).join(" · ")}
              </span>
              <select
                aria-label={t("importMatcher.trackOf", { file: name(file.rel_path) })}
                value={assigned[file.rel_path] ?? ""}
                onChange={(event) => setAssigned((current) => assign(current, file.rel_path, event.target.value))}
                className="rounded-md border border-border-subtle bg-canvas px-1 py-0.5"
              >
                <option value="">{t("importMatcher.notPlaced")}</option>
                {pairing.tracks.map((track) => (
                  <option key={trackKey(track)} value={trackKey(track)}>
                    {track.disc}-{track.track} {track.title}
                  </option>
                ))}
              </select>
            </li>
          ))}
        </ul>
        <ol className="flex flex-col gap-1 overflow-y-auto" aria-label={t("importMatcher.tracks")}>
          {pairing.tracks.map((track) => {
            const file = fileOf.get(trackKey(track));
            const differs = file !== undefined && lengthsDiffer(file.duration_ms, track.duration_ms);
            return (
              <li
                key={trackKey(track)}
                onDragOver={(event) => event.preventDefault()}
                onDrop={(event) => {
                  event.preventDefault();
                  const path = event.dataTransfer.getData("text/plain");
                  if (pairing.files.some((entry) => entry.rel_path === path)) setAssigned((current) => assign(current, path, trackKey(track)));
                }}
                className={`flex flex-col gap-0.5 rounded-md border p-2 ${differs ? "border-caution" : "border-border-subtle"} ${file ? "" : "border-dashed"}`}
              >
                <span className="truncate">
                  {track.disc}-{track.track} {track.title}
                  {track.duration_ms > 0 && <span className="text-ink-muted"> · {formatPlaytime(track.duration_ms)}</span>}
                </span>
                <span className="truncate text-ink-muted">{file ? name(file.rel_path) : t("importMatcher.noFile")}</span>
                {differs && <span className="text-caution">{t("importMatcher.lengthDiffers")}</span>}
              </li>
            );
          })}
        </ol>
      </div>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="min-h-4 text-xs text-ink-muted" aria-live="polite">
          {commit.isError ? <span className="text-danger">{(commit.error as { detail?: string }).detail ?? t("importSessions.thatCouldNotBePlaced")}</span> : t("importMatcher.paired", { count: pairs.length, total: pairing.files.length })}
        </span>
        <Button onClick={() => commit.mutate()} disabled={pairs.length === 0 || commit.isPending}>
          {t("importMatcher.place", { count: pairs.length })}
        </Button>
      </div>
    </div>
  );
}
