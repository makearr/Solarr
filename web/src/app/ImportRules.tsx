import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, HelpCircle } from "lucide-react";
import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import type { components } from "@/api/schema";
import { useImportSettings } from "@/lib/resources";

/** Lidarr's own "rename tracks" switch, at the import boundary: on, a file
 *  is named by the library's template; off, it keeps the name it arrived
 *  with. The folder structure comes from the template either way. */
function RenameOnImportControl() {
  const queryClient = useQueryClient();
  const settings = useImportSettings();

  const update = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (rename: boolean) => {
      await ok(api.PATCH("/import/settings", {
        body: {
          auto_commit_confidence: settings.data?.auto_commit_confidence ?? 0.9,
          rename_on_import: rename,
        },
      }));
    },
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["import-settings"] }),
  });

  if (!settings.data) return null;
  const rename = settings.data.rename_on_import ?? true;

  return (
    <fieldset className="flex flex-col gap-1 border-0 p-0 text-xs">
      <legend className="mb-1 p-0 text-sm font-medium text-ink">{t("libraryNaming.naming")}</legend>
      <label className="flex items-start gap-2">
        <input
          type="checkbox"
          className="mt-0.5"
          checked={rename}
          disabled={update.isPending}
          onChange={(event) => update.mutate(event.target.checked)}
        />
        <span className="flex flex-col">
          <span className="text-ink">{t("import.renameOnImport")}</span>
          <span className="text-[0.6875rem] text-ink-muted">
            {t("importRules.offKeepsEachFileS")}
          </span>
        </span>
      </label>
      {update.isError && <p className="text-danger">{t("downloadFolders.thatCouldNotBe")}</p>}
    </fieldset>
  );
}

const GIB = 1024 ** 3;

/** The most an archive may unpack to; a bigger release is held and says why. */
function LargestArchiveControl() {
  const queryClient = useQueryClient();
  const settings = useImportSettings();
  const [draft, setDraft] = useState<string | null>(null);

  const update = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (gib: number) => {
      await ok(api.PATCH("/import/settings", {
        body: {
          auto_commit_confidence: settings.data?.auto_commit_confidence ?? 0.9,
          max_archive_bytes: Math.round(gib * GIB),
        },
      }));
    },
    onSuccess: () => {
      setDraft(null);
      void queryClient.invalidateQueries({ queryKey: ["import-settings"] });
    },
  });

  if (!settings.data) return null;
  const current = (settings.data.max_archive_bytes ?? 20 * GIB) / GIB;
  const shown = draft ?? String(Math.round(current * 100) / 100);

  return (
    <fieldset className="flex flex-col gap-1 border-0 p-0 text-xs">
      <legend className="mb-1 p-0 text-sm font-medium text-ink">{t("import.archivesLegend")}</legend>
      <label className="flex items-center gap-2">
        <span className="text-ink">{t("import.largestArchive")}</span>
        <input
          type="number"
          min={1}
          max={2048}
          step="any"
          className="w-20 rounded border border-border-subtle bg-surface px-1 py-0.5"
          value={shown}
          disabled={update.isPending}
          onChange={(event) => setDraft(event.target.value)}
          onBlur={() => {
            const gib = Number(shown);
            if (draft !== null && Number.isFinite(gib) && gib !== current) update.mutate(gib);
            else setDraft(null);
          }}
        />
        <span className="text-ink-muted">GiB</span>
      </label>
      <span className="text-[0.6875rem] text-ink-muted">
        {t("import.largestArchiveHelp")}
      </span>
      {update.isError && <p className="text-danger">{t("import.largestArchiveFailed")}</p>}
    </fieldset>
  );
}

/** How long finished imports, downloads and move jobs are kept before the daily clean-up. */
function HistoryKeepControl() {
  const queryClient = useQueryClient();
  const settings = useImportSettings();
  const [draft, setDraft] = useState<string | null>(null);

  const update = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (days: number) => {
      await ok(api.PATCH("/import/settings", {
        body: { auto_commit_confidence: settings.data?.auto_commit_confidence ?? 0.9, history_keep_days: days },
      }));
    },
    onSuccess: () => {
      setDraft(null);
      void queryClient.invalidateQueries({ queryKey: ["import-settings"] });
    },
  });

  if (!settings.data) return null;
  const current = settings.data.history_keep_days ?? 90;
  const shown = draft ?? String(current);

  return (
    <fieldset className="flex flex-col gap-1 border-0 p-0 text-xs">
      <legend className="mb-1 p-0 text-sm font-medium text-ink">{t("import.historyLegend")}</legend>
      <label className="flex items-center gap-2">
        <span className="text-ink">{t("import.historyKeep")}</span>
        <input
          type="number"
          min={7}
          max={3650}
          step={1}
          className="w-20 rounded border border-border-subtle bg-surface px-1 py-0.5"
          value={shown}
          disabled={update.isPending}
          onChange={(event) => setDraft(event.target.value)}
          onBlur={() => {
            const days = Number(shown);
            if (draft !== null && Number.isInteger(days) && days !== current) update.mutate(days);
            else setDraft(null);
          }}
        />
        <span className="text-ink-muted">{t("import.historyDays")}</span>
      </label>
      <span className="text-[0.6875rem] text-ink-muted">{t("import.historyHelp")}</span>
      {update.isError && <p className="text-danger">{t("import.historyFailed")}</p>}
    </fieldset>
  );
}

/** The section 11.4 table's own five named levels for
 *  import.auto_commit_confidence -- a fixed vocabulary, not derived from
 *  anything the API returns. */
// What clears each level on the calibrated scale (documentation/music-identification.md).
const THRESHOLD_LEVELS: readonly { value: number; label: string; description: string }[] = [
  { value: 0.97, label: t("importRules.onlyWhatTheFilesSay"), description: t("importRules.releaseAndReleaseGroupIds") },
  { value: 0.95, label: t("importRules.nearCertain"), description: t("importRules.theAbovePlusAnAlmost") },
  { value: 0.9, label: t("importRules.confident"), description: t("importRules.theAbovePlusCloseTracklist") },
  { value: 0.85, label: t("setup.quality.balanced"), description: t("importRules.everyAcceptedTracklistMatchAnd") },
  { value: 0.8, label: t("importRules.trusting"), description: t("importRules.theAbovePlusFilesTagged") },
];

function ThresholdControl() {
  const queryClient = useQueryClient();
  const settings = useImportSettings();

  const update = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (value: number) => {
      await ok(api.PATCH("/import/settings", {
        body: { auto_commit_confidence: value },
      }));
    },
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["import-settings"] }),
  });

  if (!settings.data) return null;
  const current = settings.data.auto_commit_confidence;

  return (
    <fieldset className="flex flex-col gap-1 border-0 p-0 text-xs">
      <legend className="mb-1 p-0 text-sm font-medium text-ink">{t("importRules.identificationConfidence")}</legend>
      {THRESHOLD_LEVELS.map((level) => (
        <label key={level.value} className="flex items-start gap-2">
          <input
            type="radio"
            name="threshold"
            className="mt-0.5"
            checked={current === level.value}
            disabled={update.isPending}
            onChange={() => update.mutate(level.value)}
          />
          <span className="flex flex-col">
            <span className="text-ink">
              {level.label} <span className="text-ink-muted">({level.value})</span>
            </span>
            <span className="text-[0.6875rem] text-ink-muted">{level.description}</span>
          </span>
        </label>
      ))}
      {update.isError && <p className="text-danger">{t("downloadFolders.thatCouldNotBe")}</p>}
    </fieldset>
  );
}

export type TransferMethod = components["schemas"]["TransferMethod"];

/** What each transfer method actually does on disk, in the terms someone
 *  choosing between them needs: whether it costs disk space, whether the
 *  source survives, and whether the library keeps depending on it. */
const TRANSFER_METHODS: readonly {
  id: TransferMethod;
  label: string;
  summary: string;
  detail: string;
}[] = [
  {
    id: "reflink",
    label: t("importRules.reflink"),
    summary: t("importRules.cloneSharingDiskBlocks"),
    detail:
      "Copy-on-write clone. Costs almost no extra disk space, because both files share the " +
      "same blocks until one is changed, and the two are fully independent afterwards. " +
      "Needs a filesystem that supports it (XFS with reflink, Btrfs, ZFS 2.2+). Be aware " +
      "that a reflink looks exactly like an ordinary copy: it has its own inode, a link " +
      "count of 1, and du reports its full size.",
  },
  {
    id: "hardlink",
    label: t("importRules.hardlink"),
    summary: t("importRules.aSecondNameForThe"),
    detail:
      "Adds a second directory entry pointing at the same bytes, so it costs no extra disk " +
      "space at all. Both names are equal: deleting one leaves the other working. Only " +
      "possible within a single filesystem. This is the usual choice when the download " +
      "folder and the library sit on the same disk and the source must stay put, such as " +
      "a torrent that is still seeding.",
  },
  {
    id: "move",
    label: t("libraryMoveDialog.move"),
    summary: t("importRules.relocateTheFileThe"),
    detail:
      "Renames the file into the library, or copies it and deletes the source when a rename " +
      "is not possible across filesystems. The source no longer exists afterwards, so never " +
      "choose this for files something else still needs, such as a seeding torrent. A move " +
      "almost always succeeds, so any method listed below it is only reached if you remove " +
      "or reorder it.",
  },
  {
    id: "copy",
    label: t("webhooks.copy"),
    summary: t("importRules.independentBytesFullDiskCost"),
    detail:
      "Writes a completely independent second copy and verifies it against the source. " +
      "Uses as much extra disk space as the file itself, and works everywhere. The copy is " +
      "checked byte for byte before the import is accepted.",
  },
  {
    id: "symlink",
    label: t("importRules.symlink"),
    summary: t("importRules.aPointerToTheSource"),
    detail:
      "Leaves the library holding a pointer to the original file rather than any bytes of " +
      "its own. Costs no space, but the library entry breaks the moment the source is " +
      "moved or deleted, so it is a poor fit for anything under a download-cleanup policy.",
  },
];

/** The import transfer ladder: methods are tried top to bottom until one
 *  succeeds. Order is the whole point, so it is edited as a list rather than
 *  picked as a single value -- which method actually placed a file is
 *  invisible on disk, so the choice has to be stated here. */
export function TransferLadderControl() {
  const queryClient = useQueryClient();

  const settings = useImportSettings();

  const update = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (ladder: TransferMethod[]) => {
      await ok(api.PATCH("/import/settings", {
        body: {
          auto_commit_confidence: settings.data?.auto_commit_confidence ?? 0.9,
          transfer_ladder: ladder,
        },
      }));
    },
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["import-settings"] }),
  });

  if (!settings.data) return null;
  return (
    <TransferLadderEditor
      ladder={(settings.data.transfer_ladder ?? []) as TransferMethod[]}
      busy={update.isPending}
      failed={update.isError}
      onChange={(ladder) => update.mutate(ladder)}
    />
  );
}

/** Edits one import method order; the Import screen's and each download folder's use it. */
export function TransferLadderEditor({
  ladder,
  busy,
  failed,
  onChange,
}: {
  ladder: TransferMethod[];
  busy: boolean;
  failed: boolean;
  onChange: (ladder: TransferMethod[]) => void;
}) {
  const [explaining, setExplaining] = useState(false);
  const disabled = TRANSFER_METHODS.filter((method) => !ladder.includes(method.id));

  const move = (index: number, delta: number) => {
    const target = index + delta;
    const moving = ladder[index];
    const displaced = ladder[target];
    if (moving === undefined || displaced === undefined) return;
    const next = [...ladder];
    next[index] = displaced;
    next[target] = moving;
    onChange(next);
  };

  const label = (id: TransferMethod) =>
    TRANSFER_METHODS.find((method) => method.id === id)?.label ?? id;

  return (
    <fieldset className="flex flex-col gap-1 border-0 p-0 text-xs">
      <legend className="mb-1 flex items-center gap-1 p-0 text-sm font-medium text-ink">
        {t("importRules.importMethod")}
        <button
          type="button"
          className="rounded p-0.5 text-ink-muted hover:text-ink"
          aria-label={t("importRules.whatDoTheImportMethods")}
          onClick={() => setExplaining(true)}
        >
          <HelpCircle size={12} />
        </button>
      </legend>

      {ladder.map((id, index) => (
        <div key={id} className="flex items-center gap-1">
          <input
            type="checkbox"
            checked
            disabled={busy || ladder.length === 1}
            aria-label={t("importRules.use", { id: label(id) })}
            onChange={() => onChange(ladder.filter((entry) => entry !== id))}
          />
          <span className="w-4 text-ink-muted">{index + 1}.</span>
          <span className="flex-1 text-ink">{label(id)}</span>
          <button
            type="button"
            className="rounded p-0.5 text-ink-muted hover:text-ink disabled:opacity-30"
            disabled={index === 0 || busy}
            aria-label={t("importRules.moveUp", { id: label(id) })}
            onClick={() => move(index, -1)}
          >
            <ArrowUp size={12} />
          </button>
          <button
            type="button"
            className="rounded p-0.5 text-ink-muted hover:text-ink disabled:opacity-30"
            disabled={index === ladder.length - 1 || busy}
            aria-label={t("importRules.moveDown", { id: label(id) })}
            onClick={() => move(index, 1)}
          >
            <ArrowDown size={12} />
          </button>
        </div>
      ))}

      {disabled.length > 0 && (
        <div className="mt-1 flex flex-col gap-1 border-t border-border-subtle pt-2">
          {disabled.map((method) => (
            <div key={method.id} className="flex items-center gap-1">
              <input
                type="checkbox"
                checked={false}
                disabled={busy}
                aria-label={t("importRules.use2", { label: method.label })}
                onChange={() => onChange([...ladder, method.id])}
              />
              <span className="w-4" />
              <span className="flex-1 text-ink-muted">{method.label}</span>
            </div>
          ))}
        </div>
      )}

      {failed && <p className="text-danger">{t("downloadFolders.thatCouldNotBe")}</p>}
      {explaining && <TransferMethodHelp onClose={() => setExplaining(false)} />}
    </fieldset>
  );
}

/** The one explanation for all five methods, shown only when asked for. A
 *  plain overlay rather than a Radix dialog: no primitive is installed yet and
 *  one panel does not earn the dependency. */
function TransferMethodHelp({ onClose }: { onClose: () => void }) {
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [onClose]);

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/50 p-4"
      onClick={onClose}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby="transfer-help-title"
        className="max-h-[80vh] w-full max-w-lg overflow-y-auto rounded-lg border border-border-subtle bg-surface p-4 text-xs shadow-lg"
        onClick={(event) => event.stopPropagation()}
      >
        <div className="flex items-start justify-between gap-2">
          <h2 id="transfer-help-title" className="text-sm text-ink">
            {t("importRules.transferMethods")}
          </h2>
          <button
            type="button"
            className="rounded px-2 py-0.5 text-ink-muted hover:text-ink"
            onClick={onClose}
          >
            {t("action.close")}
          </button>
        </div>
        <p className="pt-2 text-ink-muted">
          {t("import.eachMethodIsTried")}
        </p>
        <dl className="flex flex-col gap-3 pt-3">
          {TRANSFER_METHODS.map((method) => (
            <div key={method.id}>
              <dt className="text-ink">
                {method.label}
                <span className="pl-1 text-ink-muted">{method.summary}</span>
              </dt>
              <dd className="pt-0.5 leading-relaxed text-ink-muted">{method.detail}</dd>
            </div>
          ))}
        </dl>
        <p className="pt-3 leading-relaxed text-ink-muted">
          {t("import.methodsBelowCopy")}
        </p>
      </div>
    </div>
  );
}

/** The rules every import is judged by, folded away: they are set once, the import form above is the daily path. */
export function ImportRules() {
  return (
    <details className="group rounded-lg border border-border-subtle bg-surface p-4">
      <summary className="flex cursor-pointer flex-col gap-0.5">
        <span className="text-sm font-medium">{t("import.howImportsAreJudged")}</span>
        <span className="text-xs text-ink-muted">{t("import.theseApplyToEvery")}</span>
      </summary>
      <div className="mt-4 grid gap-6 md:grid-cols-2 xl:grid-cols-4">
        <ThresholdControl />
        <TransferLadderControl />
        <div className="flex flex-col gap-6">
          <RenameOnImportControl />
          <LargestArchiveControl />
          <HistoryKeepControl />
        </div>
      </div>
    </details>
  );
}
