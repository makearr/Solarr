import { useRef, useState } from "react";
import { Archive } from "lucide-react";
import { EmptyState } from "@/ui/EmptyState";
import { PageHeader } from "@/ui/PageHeader";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { t } from "@/lib/i18n";

import { api, fetchRaw, ok } from "@/api/client";
import { saveDownload } from "@/lib/saveDownload";
import type { components } from "@/api/schema";
import { Button } from "@/ui/Button";
import { ConfirmDialog } from "@/ui/ConfirmDialog";

import { RestoreBackup } from "./RestoreBackup";
import { Card } from "./SettingsCard";
import { Message } from "@/ui/Message";
import { formatBytes } from "@/lib/format";
import { Failed } from "@/ui/Failed";

type ImportWarning = components["schemas"]["SettingsImportWarning"];

/** ADR-15's database backups, read from disk, and the settings document (F9) to download and
 *  restore, and a whole backup taken back in. */
export function Backups() {
  const queryClient = useQueryClient();

  const files = useQuery({
    queryKey: ["backups"],
    queryFn: () => ok(api.GET("/system/backups")),
  });

  const runNow = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      await ok(api.POST("/system/backups", {}));
    },
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["backups"] }),
  });

  const [confirmingClear, setConfirmingClear] = useState(false);
  const clear = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/database/backups/clear", {})),
    onSuccess: () => {
      setConfirmingClear(false);
      void queryClient.invalidateQueries({ queryKey: ["backups"] });
      void queryClient.invalidateQueries({ queryKey: ["database"] });
    },
  });
  const download = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (withKey: boolean) => {
      const response = await fetchRaw(withKey ? "/system/backups/latest" : "/system/backups/latest-without-key");
      if (!response.ok) throw new Error(`download answered ${response.status}`);
      saveDownload(await response.blob(), /filename="?([^";]+)"?/.exec(response.headers.get("Content-Disposition") ?? "")?.[1] ?? "solarr-backup.tar.zst");
    },
  });

  const groups = groupByDatabase(files.data ?? []);
  // Only a complete backup is downloaded, never one database's own copy.
  const downloadable = groups.some((group) => group.database === "");

  return (
    <div className="flex flex-col gap-4 p-6">
      <PageHeader title={t("backups.backups")} />
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="primary" busy={runNow.isPending} busyLabel={t("backups.backingUp")} onClick={() => runNow.mutate()}>
          {t("backups.backupNow")}
        </Button>
        <Button variant="secondary" busy={download.isPending} busyLabel="Preparing…" disabled={!downloadable} onClick={() => download.mutate(true)}>
          {t("backups.download")}
        </Button>
        <Button variant="secondary" disabled={download.isPending || !downloadable} onClick={() => download.mutate(false)}>
          {t("backups.downloadWithoutKey")}
        </Button>
        <Button variant="danger" disabled={(files.data?.length ?? 0) < 2} onClick={() => setConfirmingClear(true)}>
          {t("backups.deleteOld")}
        </Button>
        {download.isError && <Failed error={download.error} inline>{t("backups.downloadFailed")}</Failed>}
        {clear.isError && <Failed error={clear.error} inline>{t("databaseSettings.theNewestBackupDid")}</Failed>}
        {clear.isSuccess && <span className="text-xs text-ink-muted">{t("backups.deleted", { removed: clear.data.removed, kept: clear.data.kept })}</span>}
      </div>
      {confirmingClear && (
        <ConfirmDialog
          title={t("backups.deleteOld")}
          consequence={t("databaseSettings.checksThatTheNewest")}
          confirmLabel={t("backups.deleteOld")}
          danger
          busy={clear.isPending}
          onConfirm={() => clear.mutate()}
          onCancel={() => setConfirmingClear(false)}
        />
      )}
      <p className="max-w-[70ch] text-xs text-ink-muted">{t("backups.keyWarning")}</p>
      <div className="grid items-start gap-4 [grid-template-columns:repeat(auto-fill,minmax(min(100%,420px),1fr))]">
      <SettingsDocument />
      <RestoreBackup />

      <Card
        title={t("backups.databaseBackups")}
        help={t("backups.takenAutomaticallyAndBeforeEvery")}
      >
        {files.isLoading && <Message>{t("mediaServers.loading")}</Message>}
        {files.error !== null && <Message>{t("backups.theBackupDirectoryCould")}</Message>}
        {files.data && files.data.length === 0 && <EmptyState icon={<Archive aria-hidden className="size-6" />} title={t("backups.noBackupsYet")} />}
        {groups.map((group) => (
          <BackupGroup key={group.database} group={group} />
        ))}
        {runNow.isError && <Failed error={runNow.error}>{t("backups.theBackupDidNot")}</Failed>}
      </Card>
      </div>
    </div>
  );
}

type BackupFile = components["schemas"]["BackupFile"];

/** The database a backup file belongs to: its name up to ".db" ("library.db.rotation.2026-…" is library). */
function groupByDatabase(files: readonly BackupFile[]): { database: string; files: BackupFile[] }[] {
  const groups = new Map<string, BackupFile[]>();
  for (const file of files) {
    const database = file.name.includes(".db") ? file.name.slice(0, file.name.indexOf(".db")) : "";
    groups.set(database, [...(groups.get(database) ?? []), file]);
  }
  return [...groups.entries()].map(([database, grouped]) => ({ database, files: grouped }));
}

const newestShown = 4;

function BackupGroup({ group }: { group: { database: string; files: BackupFile[] } }) {
  const [all, setAll] = useState(false);
  const shown = all ? group.files : group.files.slice(0, newestShown);
  return (
    <div className="flex flex-col gap-1.5 border-t border-border-subtle pt-3 first:border-t-0 first:pt-0">
      <div className="flex items-baseline gap-2">
        <h3 className="text-sm font-medium">{group.database || t("backups.complete")}</h3>
        <span className="text-xs text-ink-muted">
          {t("backups.newest", { count: group.files.length, value2: new Date(group.files[0]!.taken_at).toLocaleString() })}
        </span>
      </div>
      <ul className="flex flex-col gap-1">
        {shown.map((file) => (
          <li key={file.name} className="flex flex-wrap items-center gap-x-3 gap-y-0.5 rounded-md border border-border-subtle px-3 py-1.5 text-xs sm:flex-nowrap">
            <span className="w-full min-w-0 truncate font-mono sm:w-auto sm:flex-1">{file.name}</span>
            {file.pre_migration === true && <span className="shrink-0 text-ink-muted">{t("backups.beforeAMigration")}</span>}
            <span className="shrink-0 text-ink-muted">{formatBytes(file.size_bytes)}</span>
            <span className="shrink-0 text-ink-muted">{new Date(file.taken_at).toLocaleString()}</span>
          </li>
        ))}
      </ul>
      {group.files.length > newestShown && (
        <button type="button" onClick={() => setAll(!all)} className="self-start text-xs text-accent hover:underline">
          {all ? t("backups.showFewer") : t("backups.showAll", { count: group.files.length })}
        </button>
      )}
    </div>
  );
}

/** Download the settings as YAML, or restore a document: it merges on top of what is there and
 *  applies entirely or not at all, every problem reported at once. */
function SettingsDocument() {
  const queryClient = useQueryClient();
  const input = useRef<HTMLInputElement>(null);
  const [chosen, setChosen] = useState<File | null>(null);

  const download = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      const response = await fetchRaw("/settings/export");
      if (!response.ok) throw new Error(`export answered ${response.status}`);
      saveDownload(await response.blob(), `solarr-settings-${new Date().toISOString().slice(0, 10)}.yml`);
    },
  });

  const restore = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (file: File): Promise<ImportWarning[]> => {
      const response = await fetchRaw("/settings/import", {
        method: "POST",
        headers: { "Content-Type": "application/yaml" },
        body: await file.text(),
      });
      const body = (await response.json()) as { warnings?: ImportWarning[]; detail?: string };
      if (!response.ok) throw new Error(body.detail ?? `restore answered ${response.status}`);
      return body.warnings ?? [];
    },
    onSuccess: () => {
      setChosen(null);
      if (input.current) input.current.value = "";
      // A restored settings document replaces every kind of setting, so nothing cached is safe.
      void queryClient.invalidateQueries();
    },
  });

  return (
    <Card
      title={t("backups.settingsFile")}
      help={t("backups.librariesRootFoldersProfiles")}
    >
      <div className="flex flex-wrap items-center gap-2 text-xs">
        <button
          type="button"
          disabled={download.isPending}
          onClick={() => download.mutate()}
          className="rounded-md border border-border-subtle px-3 py-1 text-ink-muted enabled:hover:text-ink disabled:opacity-50"
        >{t("backups.downloadSettings")}</button>
        <label className="flex items-center gap-2">
          <span className="text-ink">{t("backups.restoreFrom")}</span>
          <input
            ref={input}
            type="file"
            accept=".yml,.yaml,application/yaml,text/yaml"
            onChange={(event) => {
              restore.reset();
              setChosen(event.target.files?.[0] ?? null);
            }}
            className="text-ink-muted file:mr-2 file:rounded-md file:border file:border-border-subtle
                       file:bg-canvas file:px-2 file:py-1 file:text-ink"
          />
        </label>
      </div>
      {chosen && (
        <div className="flex flex-wrap items-center gap-2 rounded-md border border-border-subtle p-2">
          <span className="text-ink-muted">
            {t("backups.applyChosenOnTopOf", { chosen: chosen.name })}
          </span>
          <button
            type="button"
            disabled={restore.isPending}
            onClick={() => restore.mutate(chosen)}
            className="rounded-md bg-accent-fill px-3 py-1 text-accent-ink disabled:opacity-50"
          >
            {restore.isPending ? t("backups.restoring") : t("discover.restore")}
          </button>
        </div>
      )}
      {restore.isSuccess && (
        <div className="flex flex-col gap-1">
          <p className="text-ink">{t("backups.restored")}</p>
          {restore.data.length > 0 && (
            <ul className="flex flex-col gap-0.5 text-warn">
              {restore.data.map((warning) => (
                <li key={warning.path}>
                  <span className="font-mono">{warning.path}</span>: {warning.message}
                  {warning.suggestion && t("backups.didYouMean", { suggestion: warning.suggestion })}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
      {restore.isError && <pre className="whitespace-pre-wrap font-mono text-danger">{restore.error.message}</pre>}
      {download.isError && <Failed error={download.error}>{t("backups.theSettingsCouldNot")}</Failed>}
    </Card>
  );
}

