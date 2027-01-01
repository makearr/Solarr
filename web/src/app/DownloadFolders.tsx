import { plural, t } from "@/lib/i18n";
import { PathPicker } from "./PathPicker";
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronDown, ChevronRight, Download, File, Folder } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { useCategories, useDownloadFolders, useImportSettings } from "@/lib/resources";
import { useLibraryLabel } from "@/lib/libraryLabel";
import { Button } from "@/ui/Button";
import { RemoveButton } from "@/ui/RemoveButton";
import { ConfirmDialog } from "@/ui/ConfirmDialog";
import { inputStyle, labelStyle, addFormStyle } from "@/ui/form";

import { TransferLadderEditor, type TransferMethod } from "./Import";
import { Failed } from "@/ui/Failed";

type DownloadFolder = components["schemas"]["DownloadFolder"];
type LibraryCategory = components["schemas"]["LibraryCategory"];

/** The folders upstream download clients write to (todo 4.18). Watched: every entry that has settled for ten minutes
 *  is imported once, into the folder's library, by its import method. Part of Storage -> Folders (2026-10-23). */
export function DownloadFolderSection() {
  const queryClient = useQueryClient();
  const [expanded, setExpanded] = useState<number | null>(null);

  const folders = useDownloadFolders();

  const categories = useCategories();

  const invalidate = () => queryClient.invalidateQueries({ queryKey: ["downloadfolders"] });

  const remove = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (id: number) => {
      await ok(api.DELETE("/downloadfolders/{id}", { params: { path: { id } } }));
    },
    onSuccess: invalidate,
  });

  return (
    <section className="flex flex-col gap-3">
      <header className="flex flex-col gap-0.5">
        <h2 className="text-sm font-semibold">{t("downloadFolders.downloadFolders")}</h2>
        <p className="text-xs leading-relaxed text-ink-muted">
          {t("downloadFolders.foldersYourDownloadClientsWrite")}
        </p>
      </header>

      {folders.isLoading && <p className="text-sm text-ink-muted">{t("mediaServers.loading")}</p>}
      {folders.error !== null && <p className="text-sm text-danger">{t("downloadFolders.downloadFoldersCouldNot")}</p>}

      {folders.data && folders.data.length > 0 ? (
        <ul className="flex flex-col gap-2">
          {folders.data.map((folder) => (
            <DownloadFolderCard
              key={folder.id}
              folder={folder}
              libraries={categories.data ?? []}
              expanded={expanded === folder.id}
              onToggleExpanded={() => setExpanded(expanded === folder.id ? null : folder.id)}
              onRemove={() => remove.mutate(folder.id)}
              busy={remove.isPending}
            />
          ))}
        </ul>
      ) : (
        folders.data && (
          <p className="rounded-lg border border-border-subtle bg-surface p-3 text-sm text-ink-muted">
            {t("downloadFolders.noDownloadFolderIs")}
          </p>
        )
      )}

      {remove.isError && <Failed error={remove.error}>{t("downloadFolders.thatFolderCouldNot")}</Failed>}

      <AddDownloadFolder categories={categories.data ?? []} onAdded={invalidate} />
    </section>
  );
}

function DownloadFolderCard({
  folder,
  libraries,
  expanded,
  onToggleExpanded,
  onRemove,
  busy,
}: {
  folder: DownloadFolder;
  libraries: LibraryCategory[];
  expanded: boolean;
  onToggleExpanded: () => void;
  onRemove: () => void;
  busy: boolean;
}) {
  const libraryLabel = useLibraryLabel();
  const queryClient = useQueryClient();
  const [confirmingRemove, setConfirmingRemove] = useState(false);
  const importSettings = useImportSettings();
  const update = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (change: Partial<Pick<DownloadFolder, "category_id" | "watch" | "transfer_ladder" | "best_match" | "add_unknown" | "monitor">>) => {
      const next = { ...folder, ...change };
      await ok(api.PATCH("/downloadfolders/{id}", {
        params: { path: { id: folder.id } },
        body: {
          label: next.label, category_id: next.category_id ?? undefined, watch: next.watch,
          transfer_ladder: next.transfer_ladder ?? undefined,
          best_match: next.best_match ?? false, add_unknown: next.add_unknown, monitor: next.monitor,
        },
      }));
    },
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["downloadfolders"] }),
  });
  const ownLadder = folder.transfer_ladder != null;
  const routed = folder.best_match === true || folder.category_id != null;

  const contents = useQuery({
    queryKey: ["downloadfolders", folder.id, "contents"],
    // A watched folder is read folded too, so that its row can say what is waiting.
    enabled: expanded || folder.watch,
    queryFn: () => ok(api.GET("/downloadfolders/{id}/contents", {
      params: { path: { id: folder.id } },
    })),
  });

  const waiting = folder.watch ? (contents.data?.filter((entry) => entry.unfinished_file).length ?? 0) : 0;

  return (
    <li className="flex flex-col gap-1.5 rounded-lg border border-border-subtle bg-surface px-3 py-2">
      <div className="flex flex-wrap items-center gap-2">
        <button
          type="button"
          aria-label={expanded ? t("downloadFolders.collapseContents") : t("downloadFolders.showContents")}
          onClick={onToggleExpanded}
          className="p-0.5 text-ink-muted hover:text-ink focus-visible:outline-2
                     focus-visible:outline-offset-2 focus-visible:outline-accent"
        >
          {expanded ? <ChevronDown className="size-3.5" /> : <ChevronRight className="size-3.5" />}
        </button>
        <Download aria-hidden className="size-4 shrink-0 text-ink-muted" />
        <span className="text-sm font-medium">{folder.label || folder.path}</span>
        {folder.label && <span className="truncate font-mono text-xs text-ink-muted">{folder.path}</span>}
        {!folder.readable && (
          <span
            className="rounded-full border border-warn px-1.5 py-px text-[0.6875rem] text-warn"
            title={folder.readable_reason}
          >
            {t("downloadFolders.unreachable")}
          </span>
        )}
        {!expanded && waiting > 0 && (
          <span className="text-xs text-warn">{t("downloadFolders.waitingUnfinished", { count: waiting, entries: plural(waiting, "entry", "entries") })}</span>
        )}
        <RemoveButton
          aria-label={t("downloadFolders.stopWatching", { path: folder.path })}
          confirm={null}
          onClick={() => setConfirmingRemove(true)}
          disabled={busy}
          className="ml-auto shrink-0"
        />
      </div>

      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-xs">
        <label className="flex items-center gap-1.5">
          <input
            type="checkbox"
            checked={folder.watch}
            disabled={update.isPending || (!routed && !folder.watch)}
            title={routed ? undefined : t("downloadFolders.chooseTheLibraryThisFolder")}
            onChange={(event) => update.mutate({ watch: event.target.checked })}
          />
          {t("downloadFolders.watchForImports")}
        </label>
        <label className="flex items-center gap-1.5 text-ink-muted">
          {t("addDialog.library")}
          <select
            value={folder.best_match ? "best" : (folder.category_id ?? "")}
            disabled={update.isPending}
            onChange={(event) => {
              const value = event.target.value;
              // Without a library or Best match nothing says where a download belongs, so watching stops with it.
              update.mutate(
                value === "" ? { category_id: undefined, best_match: false, watch: false }
                  : value === "best" ? { category_id: undefined, best_match: true }
                    : { category_id: Number(value), best_match: false },
              );
            }}
            className={inputStyle}
          >
            <option value="">{t("downloadFolders.noLibrary")}</option>
            <option value="best">{t("downloadFolders.bestMatch")}</option>
            {libraries.map((library) => (
              <option key={library.id} value={library.id}>
                {libraryLabel(library)}
              </option>
            ))}
          </select>
        </label>
        <FolderItemOptions
          addUnknown={folder.add_unknown}
          monitor={folder.monitor}
          disabled={update.isPending}
          onChange={(change) => update.mutate(change)}
        />
        {folder.watch && !routed && (
          <span className="text-warn">{t("downloadFolders.nothingIsImportedFrom")}</span>
        )}
        {update.isError && <Failed error={update.error} inline className="text-danger">{t("downloadFolders.theChangeWasRefused")}</Failed>}
        <label className="flex items-center gap-1.5">
          <input
            type="checkbox"
            checked={ownLadder}
            disabled={update.isPending || !importSettings.data}
            onChange={(event) =>
              update.mutate({
                transfer_ladder: event.target.checked
                  ? ((importSettings.data?.transfer_ladder ?? []) as TransferMethod[])
                  : undefined,
              })
            }
          />
          {t("downloadFolders.customMethod")}
          {!ownLadder && <span className="text-ink-muted">{t("downloadFolders.untickedTheDefaultImportOrder")}</span>}
        </label>
      </div>
      {ownLadder && (
        <TransferLadderEditor
          ladder={folder.transfer_ladder as TransferMethod[]}
          busy={update.isPending}
          failed={update.isError}
          onChange={(ladder) => update.mutate({ transfer_ladder: ladder })}
        />
      )}
      {update.isError && !ownLadder && <p className="text-xs text-danger">{t("downloadFolders.thatCouldNotBe")}</p>}

      {confirmingRemove && (
        <ConfirmDialog
          title={t("downloadFolders.stopWatching2", { label: folder.label || folder.path })}
          consequence={t("downloadFolders.solarrForgetsThisDownloadFolderAnd")}
          confirmLabel={t("mediaServers.removePair")}
          danger
          onConfirm={() => {
            setConfirmingRemove(false);
            onRemove();
          }}
          onCancel={() => setConfirmingRemove(false)}
        />
      )}

      {expanded && (
        <div className="border-t border-border-subtle pt-2">
          {contents.isLoading && <p className="text-xs text-ink-muted">{t("downloadFolders.reading")}</p>}
          {contents.error !== null && <p className="text-xs text-danger">{t("downloadFolders.contentsCouldNotBe")}</p>}
          {contents.data && contents.data.length === 0 && (
            <p className="text-xs text-ink-muted">{t("downloadFolders.empty")}</p>
          )}
          {contents.data && contents.data.length > 0 && (
            <ul className="flex flex-col gap-1">
              {contents.data.map((entry) => (
                <li key={entry.name} className="flex items-center gap-1.5 text-xs text-ink-muted">
                  {entry.is_dir ? (
                    <Folder aria-hidden className="size-3.5 shrink-0" />
                  ) : (
                    <File aria-hidden className="size-3.5 shrink-0" />
                  )}
                  <span className="truncate font-mono">{entry.name}</span>
                  {folder.watch && entry.unfinished_file && (
                    <span className="truncate text-warn">{t("downloadFolders.heldUnfinished", { file: entry.unfinished_file })}</span>
                  )}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </li>
  );
}

/** What a folder does with an item no library holds yet, and what it monitors on one it adds. */
function FolderItemOptions({
  addUnknown,
  monitor,
  disabled,
  onChange,
}: {
  addUnknown: boolean | undefined;
  monitor: DownloadFolder["monitor"];
  disabled: boolean;
  onChange: (change: Pick<DownloadFolder, "add_unknown" | "monitor">) => void;
}) {
  return (
    <>
      <label className="flex items-center gap-1.5 text-ink-muted" title={t("downloadFolders.addUnknownHelp")}>
        {t("downloadFolders.addUnknownItems")}
        <select
          className={inputStyle}
          disabled={disabled}
          value={addUnknown === undefined ? "" : String(addUnknown)}
          onChange={(event) => onChange({ add_unknown: event.target.value === "" ? undefined : event.target.value === "true", monitor })}
        >
          <option value="">{t("downloadFolders.asTheImportSetting")}</option>
          <option value="true">{t("downloadFolders.yes")}</option>
          <option value="false">{t("downloadFolders.no")}</option>
        </select>
      </label>
      <label className="flex items-center gap-1.5 text-ink-muted" title={t("downloadFolders.monitorAddedHelp")}>
        {t("downloadFolders.monitorAddedItems")}
        <select
          className={inputStyle}
          disabled={disabled}
          value={monitor ?? "none"}
          onChange={(event) => onChange({ add_unknown: addUnknown, monitor: event.target.value as DownloadFolder["monitor"] })}
        >
          <option value="none">{t("downloadFolders.monitorNone")}</option>
          <option value="all">{t("downloadFolders.monitorAll")}</option>
          <option value="future">{t("downloadFolders.monitorFuture")}</option>
          <option value="library">{t("downloadFolders.monitorLibrary")}</option>
        </select>
      </label>
    </>
  );
}

function AddDownloadFolder({
  categories,
  onAdded,
}: {
  categories: readonly { id: number; name: string }[];
  onAdded: () => void;
}) {
  const libraryLabel = useLibraryLabel();
  const [path, setPath] = useState("");
  const [label, setLabel] = useState("");
  const [categoryId, setCategoryId] = useState("");
  const [options, setOptions] = useState<Pick<DownloadFolder, "add_unknown" | "monitor">>({});

  const create = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      await ok(api.POST("/downloadfolders", {
        body: {
          path,
          label: label || undefined,
          category_id: categoryId && categoryId !== "best" ? Number(categoryId) : undefined,
          best_match: categoryId === "best",
          watch: categoryId !== "",
          ...options,
        },
      }));
    },
    onSuccess: () => {
      setPath("");
      setLabel("");
      setCategoryId("");
      setOptions({});
      onAdded();
    },
  });

  return (
    <form
      className={addFormStyle}
      onSubmit={(event) => {
        event.preventDefault();
        create.mutate();
      }}
    >
      <PathPicker value={path} onChange={setPath} recent={[]} label={t("diskSettings.path")} placeholder="/downloads/sabnzbd" />
      <label className="flex min-w-32 flex-col gap-1 text-xs text-ink-muted">
        {t("downloadFolders.label")}
        <input
          className={inputStyle}
          value={label}
          placeholder={t("downloadFolders.sabnzbd")}
          autoComplete="off"
          onChange={(event) => setLabel(event.target.value)}
        />
      </label>
      <label className={labelStyle}>
        {t("addDialog.library")}
        <select className={inputStyle} value={categoryId} onChange={(event) => setCategoryId(event.target.value)}>
          <option value="">{t("downloadFolders.noLibrary")}</option>
          <option value="best">{t("downloadFolders.bestMatch")}</option>
          {categories.map((category) => (
            <option key={category.id} value={category.id}>
              {libraryLabel(category)}
            </option>
          ))}
        </select>
      </label>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-xs">
        <FolderItemOptions
          addUnknown={options.add_unknown}
          monitor={options.monitor}
          disabled={create.isPending}
          onChange={setOptions}
        />
      </div>
      <Button
        variant="primary"
        type="submit"
        disabled={!path.trim() || create.isPending}
      >
        {create.isPending ? t("addDialog.adding") : t("downloadFolders.watchFolder")}
      </Button>
      {create.isError && <Failed error={create.error} className="w-full text-xs text-danger">{t("downloadFolders.thatPathCouldNot")}</Failed>}
    </form>
  );
}
