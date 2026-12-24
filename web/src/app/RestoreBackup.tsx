import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, fetchRaw, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, type MessageKey } from "@/lib/i18n";
import { uploadInChunks } from "@/lib/uploadInChunks";
import { Button } from "@/ui/Button";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { Failed } from "@/ui/Failed";

import { Card } from "./SettingsCard";

type Preview = components["schemas"]["RestorePreview"];

const KEY_WORDS: Record<Preview["key"], MessageKey> = {
  same: "restore.key.same",
  from_backup: "restore.key.from_backup",
  different: "restore.key.different",
  unknown: "restore.key.unknown",
};

/** A backup file taken back in: uploaded, checked, previewed, and swapped in at the next start. */
export function RestoreBackup() {
  const queryClient = useQueryClient();
  const status = useQuery({ queryKey: ["restore"], queryFn: () => ok(api.GET("/system/restore")) });
  const [sent, setSent] = useState<number>();
  const [accepted, setAccepted] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const refresh = () => queryClient.invalidateQueries({ queryKey: ["restore"] });

  const upload = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (file: File) => {
      setAccepted(false);
      await uploadInChunks(file, (offset, chunk) =>
        fetchRaw(`/system/restore/upload?offset=${offset}`, { method: "PUT", headers: { "Content-Type": "application/octet-stream" }, body: chunk }), setSent);
      await ok(api.POST("/system/restore/check", {}));
    },
    onSettled: () => {
      setSent(undefined);
      void refresh();
    },
  });
  const schedule = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/system/restore", { body: { accept_unreadable_secrets: accepted } })),
    onSettled: () => {
      setConfirming(false);
      void refresh();
    },
  });
  const cancel = useMutation({ mutationFn: () => ok(api.DELETE("/system/restore", {})), onSettled: () => void refresh() });

  const preview = status.data?.preview;
  const last = status.data?.last;
  const unreadable = preview !== undefined && (preview.key === "different" || preview.key === "unknown");
  return (
    <Card title={t("restore.title")} help={t("restore.help")}>
      <div className="flex flex-wrap items-center gap-2">
        <input
          type="file"
          accept=".zst,.tar.zst"
          aria-label={t("restore.file")}
          disabled={upload.isPending || status.data?.pending === true}
          onChange={(event) => {
            const file = event.target.files?.[0];
            if (file) upload.mutate(file);
            event.target.value = "";
          }}
          className="text-xs"
        />
      </div>
      {/* One line held open: progress and failures arrive while the pointer is on the card. */}
      <p className="min-h-5 text-xs text-ink-muted" role="status">
        {upload.isPending && (sent === undefined || sent >= 1 ? t("restore.checking") : t("restore.uploading", { percent: Math.floor(sent * 100) }))}
        {upload.isError && <Failed error={upload.error} inline>{t("restore.uploadFailed")}</Failed>}
        {schedule.isError && <Failed error={schedule.error} inline>{t("restore.scheduleFailed")}</Failed>}
      </p>
      {last && status.data?.pending === false && !preview && (
        <div className="flex flex-col gap-1 text-sm">
          <p>
            {last.taken_at
              ? t("restore.done", { at: new Date(last.at).toLocaleString(), when: new Date(last.taken_at).toLocaleString() })
              : t("restore.doneUnknown", { at: new Date(last.at).toLocaleString() })}
          </p>
          <p className="text-xs text-ink-muted">{t("restore.kept", { folder: last.kept })}</p>
          {last.search_held && <p className="text-xs text-warn">{t("restore.held")}</p>}
        </div>
      )}
      {status.data?.pending === true && (
        <div className="flex flex-col gap-2 text-sm">
          <p className="text-warn">{t("restore.pending")}</p>
          <Button onClick={() => cancel.mutate()} className="self-start">{t("restore.cancel")}</Button>
        </div>
      )}
      {preview && status.data?.pending === false && preview.databases.length === 0 && (
        <div className="flex flex-col gap-2 text-sm">
          <p className="text-danger">{t("restore.notABackup")}</p>
          {preview.problems.map((problem) => <p key={problem} className="text-xs text-ink-muted">{problem}</p>)}
          <Button variant="ghost" onClick={() => cancel.mutate()} className="self-start">{t("restore.discard")}</Button>
        </div>
      )}
      {preview && status.data?.pending === false && preview.databases.length > 0 && (
        <div className="flex flex-col gap-2 text-sm">
          <p>
            {preview.taken_at
              ? t("restore.from", { when: new Date(preview.taken_at).toLocaleString(), version: preview.version ?? "" })
              : t("restore.fromUnknown")}
          </p>
          <p className="text-xs text-ink-muted">{t("restore.replaces", { databases: preview.databases.map((one) => one.name).join(", ") })}</p>
          <p className={unreadable ? "text-xs text-warn" : "text-xs text-ink-muted"}>{t(KEY_WORDS[preview.key])}</p>
          {preview.problems.map((problem) => <p key={problem} className="text-xs text-danger">{problem}</p>)}
          {unreadable && preview.problems.length === 0 && (
            <label className="flex items-center gap-1.5 text-xs">
              <input type="checkbox" checked={accepted} onChange={(event) => setAccepted(event.target.checked)} />
              {t("restore.accept")}
            </label>
          )}
          <div className="flex gap-2">
            <Button variant="danger" disabled={preview.problems.length > 0 || (unreadable && !accepted)} onClick={() => setConfirming(true)}>
              {t("restore.restore")}
            </Button>
            <Button variant="ghost" onClick={() => cancel.mutate()}>{t("restore.discard")}</Button>
          </div>
        </div>
      )}
      {confirming && (
        <ConfirmDialog
          title={t("restore.restore")}
          consequence={t("restore.consequence")}
          confirmLabel={t("restore.restore")}
          danger
          busy={schedule.isPending}
          onConfirm={() => schedule.mutate()}
          onCancel={() => setConfirming(false)}
        />
      )}
    </Card>
  );
}
