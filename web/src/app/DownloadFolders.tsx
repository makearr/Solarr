import { t } from "@/lib/i18n";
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
          Folders your download clients write to. A watched folder is checked every five minutes:
          anything in it that has not changed for ten minutes is imported once into the library the folder
          names, and shows up under Import like any other import. A folder must name a library to be watched. Solarr only reads here, unless an import method lets it Move.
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
        !folders.isLoading && (
          <p className="rounded-lg border border-border-subtle bg-surface p-3 text-sm text-ink-muted">
            {t("downloadFolders.noDownloadFolderIs")}
          </p>
        )
      )}

      {remove.isError && <p className="text-xs text-danger">{t("downloadFolders.thatFolderCouldNot")}</p>}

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
    mutationFn: async (change: Partial<Pick<DownloadFolder, "category_id" | "watch" | "transfer_ladder">>) => {
      const next = { ...folder, ...change };
      await ok(api.PATCH("/downloadfolders/{id}", {
        params: { path: { id: folder.id } },
        body: {
          label: next.label, category_id: next.category_id ?? undefined, watch: next.watch,
          transfer_ladder: next.transfer_ladder ?? undefined,
        },
      }));
    },
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["downloadfolders"] }),
  });
  const ownLadder = folder.transfer_ladder != null;

  const contents = useQuery({
    queryKey: ["downloadfolders", folder.id, "contents"],
    enabled: expanded,
    queryFn: () => ok(api.GET("/downloadfolders/{id}/contents", {
      params: { path: { id: folder.id } },
    })),
  });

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
            unreachable
          </span>
        )}
        <RemoveButton
          aria-label={`Stop watching ${folder.path}`}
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
            disabled={update.isPending || (folder.category_id == null && !folder.watch)}
            title={folder.category_id == null ? t("downloadFolders.chooseTheLibraryThisFolder") : undefined}
            onChange={(event) => update.mutate({ watch: event.target.checked })}
          />
          {t("downloadFolders.watchForImports")}
        </label>
        <label className="flex items-center gap-1.5 text-ink-muted">
          {t("addDialog.library")}
          <select
            value={folder.category_id ?? ""}
            disabled={update.isPending}
            onChange={(event) =>
              // Without a library nothing says where a download belongs, so watching stops with it.
              update.mutate(
                event.target.value === "" ? { category_id: undefined, watch: false } : { category_id: Number(event.target.value) },
              )
            }
            className={inputStyle}
          >
            <option value="">{t("downloadFolders.noLibrary")}</option>
            {libraries.map((library) => (
              <option key={library.id} value={library.id}>
                {libraryLabel(library)}
              </option>
            ))}
          </select>
        </label>
        {folder.watch && folder.category_id == null && (
          <span className="text-warn">{t("downloadFolders.nothingIsImportedFrom")}</span>
        )}
        {update.isError && <span className="text-danger">{t("downloadFolders.theChangeWasRefused")}</span>}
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
          {!ownLadder && <span className="text-ink-muted">(unticked: the default import order)</span>}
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
          title={`Stop watching ${folder.label || folder.path}?`}
          consequence="Solarr forgets this download folder and imports nothing more from it. Nothing on disk is touched."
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
            <p className="text-xs text-ink-muted">Empty.</p>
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
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </li>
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

  const create = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      await ok(api.POST("/downloadfolders", {
        body: {
          path,
          label: label || undefined,
          category_id: categoryId ? Number(categoryId) : undefined,
        },
      }));
    },
    onSuccess: () => {
      setPath("");
      setLabel("");
      setCategoryId("");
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
          placeholder="sabnzbd"
          autoComplete="off"
          onChange={(event) => setLabel(event.target.value)}
        />
      </label>
      <label className={labelStyle}>
        {t("addDialog.library")}
        <select className={inputStyle} value={categoryId} onChange={(event) => setCategoryId(event.target.value)}>
          <option value="">{t("systemStatistics.allLibraries")}</option>
          {categories.map((category) => (
            <option key={category.id} value={category.id}>
              {libraryLabel(category)}
            </option>
          ))}
        </select>
      </label>
      <Button
        variant="primary"
        type="submit"
        disabled={!path.trim() || create.isPending}
      >
        {create.isPending ? t("addDialog.adding") : t("downloadFolders.watchFolder")}
      </Button>
      {create.isError && (
        <p className="w-full text-xs text-danger">
          {t("downloadFolders.thatPathCouldNot")}
        </p>
      )}
    </form>
  );
}
