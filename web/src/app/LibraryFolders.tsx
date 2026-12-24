import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, Plus } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { useRootFolders } from "@/lib/resources";
import { samePath } from "@/lib/paths";
import { settingHelp, settingName } from "@/lib/settingWords";
import { moveItem } from "@/lib/typeDefaults";
import { problemText } from "@/lib/useNotifications";
import { useMediaTypes } from "@/lib/useMediaTypes";
import { Button } from "@/ui/Button";
import { ReadFailed } from "@/ui/Failed";
import { RemoveButton } from "@/ui/RemoveButton";
import { addFormStyle, inputStyle, labelStyle } from "@/ui/form";

import { KindSelect } from "./LibraryKindSelect";
import { LibrarySettingControl } from "./LibrarySettingControl";
import { PathPicker } from "./PathPicker";
import { PathWarnings } from "./PathWarnings";

type Category = components["schemas"]["LibraryCategory"];
const NEW_FOLDER = "";

/** Puts a folder into a category: an existing root folder, or a new path made one first. */
export function useAttachFolder() {
  const queryClient = useQueryClient();
  const roots = useRootFolders().data ?? [];
  return async (categoryId: number, existingId: number | null, path: string, label?: string) => {
    try {
      // A path already known is used as it is, also when an earlier try made the folder but could not attach it.
      let rootId = existingId ?? roots.find((root) => samePath(root.path, path))?.id;
      if (rootId === undefined) rootId = (await ok(api.POST("/rootfolders", { body: { path: path.trim(), label: label || undefined } }))).id;
      await ok(api.POST("/categories/{id}/rootfolders", { params: { path: { id: categoryId } }, body: { root_folder_id: rootId } }));
    } finally {
      void queryClient.invalidateQueries({ queryKey: ["rootfolders"] });
      void queryClient.invalidateQueries({ queryKey: ["categories"] });
    }
  };
}

/** The folder half of both forms: pick a folder already known to Solarr, or browse for a new one. */
function FolderChoice({
  categoryId,
  existing,
  onExisting,
  path,
  onPath,
}: {
  categoryId: number | null;
  existing: string;
  onExisting: (value: string) => void;
  path: string;
  onPath: (value: string) => void;
}) {
  const roots = useRootFolders().data ?? [];
  const offered = roots.filter((root) => categoryId === null || !(root.categories ?? []).some((category) => category.id === categoryId));
  return (
    <>
      {offered.length > 0 && (
        <label className={labelStyle}>
          {t("libraryFolders.existing")}
          <select className={inputStyle} value={existing} onChange={(event) => onExisting(event.target.value)}>
            <option value={NEW_FOLDER}>{t("libraryFolders.newFolder")}</option>
            {offered.map((root) => (
              <option key={root.id} value={root.id}>
                {root.label ? `${root.label} (${root.path})` : root.path}
              </option>
            ))}
          </select>
        </label>
      )}
      {existing === NEW_FOLDER && (
        <>
          <PathPicker value={path} onChange={onPath} recent={[]} label={t("libraryFolders.path")} placeholder="/media/library" />
          {/* Held open, so a warning arriving after typing does not push the buttons below. */}
          <div className="min-h-8">
            <PathWarnings path={path} />
          </div>
        </>
      )}
    </>
  );
}

type RootFolder = components["schemas"]["RootFolder"];

const placeIn = (root: RootFolder, categoryId: number) => (root.categories ?? []).find((entry) => entry.id === categoryId);

/** A category's root folders in the order "fill in order" takes them. */
export function foldersOf(roots: readonly RootFolder[], categoryId: number): RootFolder[] {
  return roots
    .filter((root) => placeIn(root, categoryId) !== undefined)
    .sort((a, b) => (placeIn(a, categoryId)?.order ?? 0) - (placeIn(b, categoryId)?.order ?? 0) || a.id - b.id);
}

function useRootStrategy(categoryId: number, enabled: boolean) {
  const settings = useQuery({
    queryKey: ["librarySettings", categoryId],
    queryFn: () => ok(api.GET("/libraries/{id}/settings", { params: { path: { id: categoryId } } })),
    enabled,
  });
  return { definition: settings.data?.settings.find((one) => one.key === "storage.root_strategy"), error: settings.error };
}

/** Which of several root folders a new item goes to. */
function RootStrategy({ categoryId }: { categoryId: number }) {
  const queryClient = useQueryClient();
  const { definition, error } = useRootStrategy(categoryId, true);
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (value: unknown) => ok(api.PATCH("/libraries/{id}/settings", { params: { path: { id: categoryId } }, body: { values: { "storage.root_strategy": value } } })),
    onSuccess: (data) => queryClient.setQueryData(["librarySettings", categoryId], data),
  });
  if (error) return <ReadFailed error={error} />;
  if (!definition) return null;
  return (
    <div className="flex flex-col gap-1 text-xs">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{settingName(definition)}</span>
        <LibrarySettingControl definition={definition} value={save.isPending ? save.variables : definition.value} onChange={(value) => save.mutate(value)} />
      </div>
      <span className="text-ink-muted">{settingHelp(definition)}</span>
      {save.isError && <span className="text-danger">{problemText(save.error)}</span>}
    </div>
  );
}

/** A library category's folders, each removable, and a form to add another (administrators; the server checks too). */
export function LibraryFolders({ category }: { category: Category }) {
  const roots = useRootFolders().data ?? [];
  const attach = useAttachFolder();
  const queryClient = useQueryClient();
  const [existing, setExisting] = useState(NEW_FOLDER);
  const [path, setPath] = useState("");
  const mine = foldersOf(roots, category.id);

  const strategy = useRootStrategy(category.id, mine.length > 1).definition?.value;
  const shares = mine.map((root) => ({ root_folder_id: root.id, weight: placeIn(root, category.id)?.weight ?? 1 }));
  const order = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (folders: typeof shares) => ok(api.PATCH("/categories/{id}/rootfolders", { params: { path: { id: category.id } }, body: { folders } })),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: ["rootfolders"] }),
  });

  const add = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => attach(category.id, existing === NEW_FOLDER ? null : Number(existing), path),
    onSuccess: () => {
      setPath("");
      setExisting(NEW_FOLDER);
    },
  });
  const detach = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (rootFolderId: number) => {
      await ok(api.DELETE("/categories/{id}/rootfolders/{rootFolderId}", { params: { path: { id: category.id, rootFolderId } } }));
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["rootfolders"] });
      void queryClient.invalidateQueries({ queryKey: ["categories"] });
    },
  });

  return (
    <div className="flex w-full flex-col gap-2 rounded-md border border-border-subtle bg-canvas p-2.5">
      {mine.length === 0 ? (
        <p className="text-xs text-ink-muted">{t("libraryFolders.none")}</p>
      ) : (
        <>
        {mine.length > 1 && <RootStrategy categoryId={category.id} />}
        <ul className="flex flex-col gap-1">
          {mine.map((root, index) => (
            <li key={root.id} className="flex items-center gap-2 text-xs">
              {strategy === "fill_order" && (
                <>
                  <Button variant="icon" aria-label={t("libraryFolders.moveUp", { path: root.path })} disabled={index === 0 || order.isPending} onClick={() => order.mutate(moveItem(shares, index, -1))}>
                    <ArrowUp aria-hidden className="size-4" />
                  </Button>
                  <Button variant="icon" aria-label={t("libraryFolders.moveDown", { path: root.path })} disabled={index === mine.length - 1 || order.isPending} onClick={() => order.mutate(moveItem(shares, index, 1))}>
                    <ArrowDown aria-hidden className="size-4" />
                  </Button>
                </>
              )}
              {strategy === "weighted" && (
                <label className="flex items-center gap-1 text-ink-muted">
                  {t("libraryFolders.share")}
                  <input
                    key={shares[index]?.weight}
                    type="number"
                    min={1}
                    max={1000}
                    aria-label={t("libraryFolders.shareOf", { path: root.path })}
                    defaultValue={shares[index]?.weight}
                    className={`${inputStyle} w-20`}
                    onBlur={(event) => {
                      const weight = Math.min(1000, Math.max(1, Math.trunc(Number(event.target.value)) || 1));
                      event.target.value = String(weight);
                      if (weight !== shares[index]?.weight) order.mutate(shares.map((share, at) => (at === index ? { ...share, weight } : share)));
                    }}
                  />
                </label>
              )}
              <code className="min-w-0 flex-1 truncate font-mono">{root.path}</code>
              {root.read_only && <span className="text-ink-muted">{t("libraryFolders.readOnly")}</span>}
              <RemoveButton
                aria-label={t("libraryFolders.takeOutOf", { path: root.path, name: category.name })}
                confirm={{ title: t("libraryFolders.takeOut"), body: t("libraryFolders.takeOutBody", { path: root.path }) }}
                onClick={() => detach.mutate(root.id)}
                disabled={detach.isPending}
              />
            </li>
          ))}
        </ul>
        </>
      )}
      {order.isError && <p className="text-xs text-danger">{problemText(order.error)}</p>}
      <form
        className={addFormStyle}
        onSubmit={(event) => {
          event.preventDefault();
          add.mutate();
        }}
      >
        <FolderChoice categoryId={category.id} existing={existing} onExisting={setExisting} path={path} onPath={setPath} />
        <Button variant="primary" type="submit" disabled={add.isPending || (existing === NEW_FOLDER && path.trim() === "")}>
          <Plus aria-hidden className="size-3.5" />
          {add.isPending ? t("libraryFolders.adding") : t("libraryFolders.add")}
        </Button>
      </form>
      {(add.isError || detach.isError) && <p className="text-xs text-danger">{t("libraryFolders.failed")}</p>}
    </div>
  );
}

/** Lets a library hold a further media type, with its kind and where its files live. */
export function AddLibraryTypeForm({ libraryId, held, onDone }: { libraryId: number; held: readonly { media_type: string; kind?: string }[]; onDone: () => void }) {
  const queryClient = useQueryClient();
  const attach = useAttachFolder();
  // A type already held can be held again as a section, in a kind the library does not have yet.
  const takenKinds = (type: string) => held.filter((entry) => entry.media_type === type).map((entry) => entry.kind ?? "");
  const missing = useMediaTypes().filter((info) => !held.some((entry) => entry.media_type === info.key) || (info.kinds ?? []).some((kind) => !takenKinds(info.key).includes(kind.key)));
  const [picked, setPicked] = useState("");
  const [kind, setKind] = useState("");
  const [existing, setExisting] = useState(NEW_FOLDER);
  const [path, setPath] = useState("");
  const mediaType = picked || missing[0]?.key || "";
  const taken = takenKinds(mediaType);
  const firstFree = taken.length === 0 ? "" : (missing.find((info) => info.key === mediaType)?.kinds ?? []).find((candidate) => !taken.includes(candidate.key))?.key ?? "";
  const chosenKind = kind || firstFree;
  const suggestions = useQuery({
    queryKey: ["suggested-types", libraryId],
    queryFn: () => ok(api.GET("/categories/{id}/suggested-types", { params: { path: { id: libraryId } } })),
  });

  const add = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (chosen?: { type: string; kind: string }) => {
      const member = await ok(api.POST("/categories/{id}/types", {
        params: { path: { id: libraryId } },
        body: { media_type: chosen?.type ?? mediaType, kind: (chosen ? chosen.kind : chosenKind) || undefined },
      }));
      if (chosen || (existing === NEW_FOLDER && path.trim() === "")) return;
      try {
        await attach(member.id, existing === NEW_FOLDER ? null : Number(existing), path);
      } catch (error) {
        throw new Error(t("libraryFolders.typeWithoutFolder", { detail: problemText(error) }), { cause: error });
      }
    },
    onSuccess: onDone,
    onError: () => {
      setPicked("");
      setKind("");
    },
    // Also after a failure: the type may be there although its folder is not.
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ["categories"] });
      void queryClient.invalidateQueries({ queryKey: ["libraries"] });
    },
  });

  if (missing.length === 0) return <p className="text-xs text-ink-muted">{t("libraryFolders.holdsEverything")}</p>;
  return (
    <div className="flex w-full flex-col gap-2">
      {(suggestions.data ?? []).map((suggestion) => (
        <div key={suggestion.media_type} className="flex flex-wrap items-center gap-2 rounded-md border border-border-subtle bg-surface p-2 text-xs">
          <span className="min-w-0 flex-1">
            {[
              suggestion.files > 0 &&
                t("libraryFolders.suggestedFiles", { files: suggestion.files, type: missing.find((info) => info.key === suggestion.media_type)?.label ?? suggestion.media_type }),
              suggestion.works > 0 &&
                t("libraryFolders.suggested", {
                  works: suggestion.works,
                  library: suggestion.from_library,
                  type: missing.find((info) => info.key === suggestion.media_type)?.label ?? suggestion.media_type,
                }),
            ].filter(Boolean).join(" ")}
          </span>
          <Button
            type="button"
            disabled={add.isPending}
            onClick={() => {
              setPicked(suggestion.media_type);
              setKind(suggestion.kind);
              add.mutate({ type: suggestion.media_type, kind: suggestion.kind });
            }}
          >
            {t("libraryFolders.addSuggested")}
          </Button>
        </div>
      ))}
    <form
      className={`${addFormStyle} w-full rounded-md border border-border-subtle bg-canvas p-2.5`}
      onSubmit={(event) => {
        event.preventDefault();
        add.mutate(undefined);
      }}
    >
      <label className={labelStyle}>
        {t("libraryFolders.type")}
        <select
          className={inputStyle}
          value={mediaType}
          onChange={(event) => {
            setPicked(event.target.value);
            setKind("");
          }}
        >
          {missing.map((info) => (
            <option key={info.key} value={info.key}>
              {info.label}
            </option>
          ))}
        </select>
      </label>
      <KindSelect mediaType={mediaType} value={chosenKind} onChange={setKind} taken={taken} />
      <FolderChoice categoryId={null} existing={existing} onExisting={setExisting} path={path} onPath={setPath} />
      <Button variant="primary" type="submit" disabled={add.isPending || !mediaType}>
        <Plus aria-hidden className="size-3.5" />
        {add.isPending ? t("libraryFolders.adding") : t("libraryFolders.addType")}
      </Button>
      {add.isError && <p className="w-full text-xs text-danger">{problemText(add.error)}</p>}
    </form>
    </div>
  );
}
