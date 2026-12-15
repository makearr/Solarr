import { useState } from "react";
import { useWhenChanged } from "@/lib/useWhenChanged";
import { PageHeader } from "@/ui/PageHeader";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { t } from "@/lib/i18n";

import { api, ok } from "@/api/client";
import { inputStyle } from "@/ui/form";

import { formatBytes } from "./Queue";
import { SaveBar } from "./SettingsCard";
import { useConfirm } from "@/ui/useConfirm";

const GB = 1024 * 1024 * 1024;

/** The recycle bin's age and space bounds, one set for every library and applied to each root folder's bin. */
export function RecycleBin() {
  const { ask, dialog } = useConfirm();
  const queryClient = useQueryClient();
  const limits = useQuery({
    queryKey: ["recycleBinLimits"],
    queryFn: () => ok(api.GET("/recyclebin")),
  });
  const [maxGB, setMaxGB] = useState(0);
  const [percent, setPercent] = useState(0);
  const [minFreeGB, setMinFreeGB] = useState(0);
  const [minFreePercent, setMinFreePercent] = useState(0);
  const [ageDays, setAgeDays] = useState(30);
  useWhenChanged([limits.data], () => {
    if (!limits.data) return;
    setMaxGB(Math.round(limits.data.max_bytes / GB));
    setPercent(limits.data.max_percent_of_root);
    setMinFreeGB(Math.round((limits.data.min_free_bytes ?? 0) / GB));
    setMinFreePercent(limits.data.min_free_percent ?? 0);
    setAgeDays(limits.data.max_age_days ?? 30);
  });

  const contents = useQuery({
    queryKey: ["recycleBinEntries"],
    queryFn: () => ok(api.GET("/recyclebin/entries")),
  });
  const empty = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/recyclebin/empty")),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["recycleBinEntries"] }),
  });

  // The field shows whole GB; a limit set to something finer is kept unless the field itself was changed.
  const storedBytes = limits.data?.max_bytes ?? 0;
  const maxBytes = maxGB === Math.round(storedBytes / GB) ? storedBytes : maxGB * GB;
  const storedMinFree = limits.data?.min_free_bytes ?? 0;
  const minFreeBytes = minFreeGB === Math.round(storedMinFree / GB) ? storedMinFree : minFreeGB * GB;
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.PATCH("/recyclebin", {
      body: { max_bytes: maxBytes, max_percent_of_root: percent, min_free_bytes: minFreeBytes, min_free_percent: minFreePercent, max_age_days: ageDays },
    })),
    onSuccess: (data) => queryClient.setQueryData(["recycleBinLimits"], data),
  });

  if (!limits.data) return <p className="p-6 text-sm text-ink-muted">{limits.isError ? "The limits could not be read." : "Loading…"}</p>;
  const dirty =
    maxBytes !== limits.data.max_bytes ||
    percent !== limits.data.max_percent_of_root ||
    minFreeBytes !== storedMinFree ||
    minFreePercent !== (limits.data.min_free_percent ?? 0) ||
    ageDays !== (limits.data.max_age_days ?? 30);

  return (
    <div className="mx-auto flex max-w-3xl flex-col gap-3 p-6">
      {dialog}
      <PageHeader title={t("pageTitle.recycleBin")} />
      <p className="text-xs text-ink-muted">
        Nothing Solarr removes is deleted at once: it goes to its root folder&apos;s recycle bin and is removed after
        the days set below, or sooner, oldest first, once a limit below is passed. Every limit applies to each root folder&apos;s bin on its own.
      </p>
      <section className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-surface p-4 text-sm">
        <label className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <span className="w-56 shrink-0">{t("recycleBin.keepFor")}</span>
          <input type="number" min={0} max={3650} value={ageDays} onChange={(event) => setAgeDays(Math.max(0, Number(event.target.value)))} className={`${inputStyle} w-24`} />
          <span className="text-xs text-ink-muted">{t("recycleBin.keepForHelp")}</span>
        </label>
        <label className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <span className="w-56 shrink-0">{t("recycleBin.perRootBytes")}</span>
          <input type="number" min={0} value={maxGB} onChange={(event) => setMaxGB(Math.max(0, Number(event.target.value)))} className={`${inputStyle} w-24`} />
          <span className="text-xs text-ink-muted">GB; 0 is no limit.</span>
        </label>
        <label className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <span className="w-56 shrink-0">One root folder&apos;s recycle bin</span>
          <input type="number" min={0} max={100} value={percent} onChange={(event) => setPercent(Number(event.target.value))} className={`${inputStyle} w-24`} />
          <span className="text-xs text-ink-muted">% of the root folder; 0 is no limit.</span>
        </label>
        <p className="text-xs text-ink-muted">Or by what the root folder has left: its bin is emptied, oldest first, while the root has less free space than the larger of these. 0 is no floor.</p>
        <label className="flex flex-wrap items-center gap-x-3 gap-y-1">
          <span className="w-56 shrink-0">{t("recycleBin.keepFreeOnA")}</span>
          <input type="number" min={0} value={minFreeGB} onChange={(event) => setMinFreeGB(Math.max(0, Number(event.target.value)))} className={`${inputStyle} w-24`} />
          <span className="text-xs text-ink-muted">GB</span>
          <input type="number" min={0} max={100} value={minFreePercent} onChange={(event) => setMinFreePercent(Number(event.target.value))} className={`${inputStyle} w-24`} />
          <span className="text-xs text-ink-muted">% of the root folder</span>
        </label>
      </section>
      <SaveBar dirty={dirty} busy={save.isPending} onSave={() => save.mutate()} sticky={false} error={save.isError ? t("recycleBin.thatWasNotSaved") : null} />
      <section className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-4 text-sm">
        <div className="flex flex-wrap items-center gap-3">
          <h2 className="font-medium">
            {contents.data ? t("recycleBin.inBinCounted", { count: contents.data.total_entries, size: formatBytes(contents.data.total_bytes) }) : t("recycleBin.inBin")}
          </h2>
          <button
            type="button"
            disabled={!contents.data?.total_entries || empty.isPending}
            onClick={() =>
              ask({
                title: "Empty the recycle bin?",
                consequence: "Everything in it is removed for good. This cannot be undone.",
                confirmLabel: "Empty recycle bin",
                run: () => empty.mutate(),
              })
            }
            className="ml-auto rounded-md border border-danger px-3 py-1 text-xs text-danger disabled:opacity-50"
          >
            {empty.isPending ? "Emptying…" : "Empty recycle bin"}
          </button>
        </div>
        {empty.isError && <p className="text-xs text-danger">The bin could not be emptied (administrators only).</p>}
        {empty.data && (
          <p className="text-xs text-ink-muted">
            Removed {empty.data.removed} files, {formatBytes(empty.data.freed_bytes)}
            {empty.data.failed > 0 ? `; ${empty.data.failed} could not be removed` : ""}.
          </p>
        )}
        {contents.data && contents.data.entries.length === 0 && <p className="text-xs text-ink-muted">{t("recycleBin.theRecycleBinIs")}</p>}
        {contents.data && contents.data.entries.length > 0 && (
          <ul className="flex flex-col divide-y divide-border-subtle text-xs">
            {contents.data.entries.map((entry) => (
              <li key={entry.id} className="flex flex-wrap items-baseline gap-x-3 py-1.5">
                <span className="min-w-0 flex-1 break-all" title={entry.original_path}>{entry.original_path}</span>
                <span className="text-ink-muted">{entry.reason.replace("_", " ")}</span>
                <span className="w-20 text-right tabular-nums">{formatBytes(entry.size_bytes)}</span>
                <span className="w-44 text-right text-ink-muted">
                  removed for good {new Date(entry.expires_at * 1000).toLocaleDateString()}
                </span>
              </li>
            ))}
          </ul>
        )}
        {contents.data && contents.data.total_entries > contents.data.entries.length && (
          <p className="text-xs text-ink-muted">{t("recycleBin.showingNewest", { count: contents.data.entries.length })}</p>
        )}
      </section>
    </div>
  );
}
