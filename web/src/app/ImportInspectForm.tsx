import { useState } from "react";
import { useParams } from "@tanstack/react-router";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import type { components } from "@/api/schema";
import { useLibraryLabel } from "@/lib/libraryLabel";
import { useCategories } from "@/lib/resources";
import { inputStyle, labelStyle } from "@/ui/form";
import { PathPicker, useRecentPaths } from "./PathPicker";
import { SettingRow, Switch } from "./SettingsCard";

type ImportSession = components["schemas"]["ImportSession"];
type ImportOrigin = ImportSession["origin"];
const ORIGINS: readonly { id: ImportOrigin; label: string }[] = [
  { id: "manual", label: t("importInspect.mode.manual") },
  { id: "watched", label: t("importInspect.mode.watched") },
  { id: "adoption", label: t("importInspect.mode.adoption") },
];


export function InspectForm() {
  const libraryLabel = useLibraryLabel();
  const queryClient = useQueryClient();
  // Opened from a library's own sidebar (/library/$categoryId/import): the
  // category is already known, so the form starts on it rather than making
  // the caller pick what they just navigated from.
  const { categoryId: routeCategoryId } = useParams({ strict: false }) as { categoryId?: string };
  const [sourcePath, setSourcePath] = useState("");
  const [recentPaths, rememberPath] = useRecentPaths();
  const [origin, setOrigin] = useState<ImportOrigin>("manual");
  const [categoryId, setCategoryId] = useState<number | "">(
    routeCategoryId ? Number(routeCategoryId) : "",
  );
  // Best match routes by content; Decide later leaves every unit waiting for a library.
  const [decideLater, setDecideLater] = useState(false);
  const [preview, setPreview] = useState(false);
  // Instead of moving files: the folder itself becomes a root of the chosen library and is scanned in place.
  const [asRoot, setAsRoot] = useState(false);
  const categories = useCategories();

  const addRoot = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      if (categoryId === "") return;
      const { data: root, error: rootError } = await api.POST("/rootfolders", { body: { path: sourcePath.trim() } });
      if (rootError) throw rootError;
      await ok(api.POST("/categories/{id}/rootfolders", {
        params: { path: { id: categoryId } },
        body: { root_folder_id: root!.id },
      }));
    },
    onSuccess: () => {
      rememberPath(sourcePath);
      setSourcePath("");
      void queryClient.invalidateQueries({ queryKey: ["rootfolders"] });
      void queryClient.invalidateQueries({ queryKey: ["categories"] });
    },
  });

  const inspect = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      return await ok(api.POST("/import/inspect", {
        body: {
          source_path: sourcePath.trim(),
          origin,
          category_id: categoryId === "" ? undefined : categoryId,
          best_match: categoryId === "" && !decideLater,
          preview,
        },
      }));
    },
    onSuccess: () => {
      rememberPath(sourcePath);
      setSourcePath("");
      queryClient.invalidateQueries({ queryKey: ["import-sessions"] });
    },
  });

  return (
    <form
      className="flex flex-col gap-4 rounded-lg border border-border-subtle bg-surface p-4"
      onSubmit={(event) => {
        event.preventDefault();
        if (asRoot && categoryId !== "") addRoot.mutate();
        else inspect.mutate();
      }}
    >
      <div className="flex flex-col gap-0.5">
        <h2 className="text-sm font-medium">{t("import.importAFolder")}</h2>
        <p className="text-xs text-ink-muted">
          {t("import.pointAtADownloaded")}
        </p>
      </div>
      <div className="flex flex-wrap items-end gap-3">
        <PathPicker
          value={sourcePath}
          onChange={setSourcePath}
          recent={recentPaths}
          placeholder="/downloads/incoming/Artist - Album"
        />
        <label
          className={labelStyle}
          title={t("import.onlyFilesThatFit")}
        >
          {t("import.library")}
          <select
            className={inputStyle}
            value={decideLater ? "later" : categoryId}
            onChange={(event) => {
              const value = event.target.value;
              setDecideLater(value === "later");
              setCategoryId(value === "" || value === "later" ? "" : Number(value));
            }}
          >
            <option value="">{t("import.bestMatch")}</option>
            <option value="later">{t("import.decideLater")}</option>
            {categories.data?.map((category) => (
              <option key={category.id} value={category.id}>
                {libraryLabel(category)}
              </option>
            ))}
          </select>
        </label>
        <button
          type="submit"
          disabled={!sourcePath.trim() || inspect.isPending || addRoot.isPending}
          className="rounded-md bg-accent px-4 py-1.5 text-sm text-accent-ink disabled:opacity-50
                     focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
        >
          {inspect.isPending || addRoot.isPending ? t("importInspect.working") : asRoot && categoryId !== "" ? t("importInspect.addRoot") : t("importInspect.import")}
        </button>
      </div>
      <details className="flex flex-col gap-3">
        <summary className="cursor-pointer text-xs text-ink-muted">{t("import.options")}
          {(preview || asRoot || origin !== "manual") && <span className="text-accent"> *</span>}
        </summary>
        <div className="mt-3 flex flex-col gap-3">
          <label className={labelStyle}>
            Origin
            <select className={inputStyle} value={origin} onChange={(event) => setOrigin(event.target.value as ImportOrigin)}>
              {ORIGINS.map((entry) => (
                <option key={entry.id} value={entry.id}>
                  {entry.label}
                </option>
              ))}
            </select>
          </label>
          <SettingRow
            label={t("importInspect.preview")}
            help={t("importInspect.previewHelp")}
          >
            <Switch label={t("importInspect.preview")} checked={preview} onChange={setPreview} />
          </SettingRow>
          <SettingRow
            label={t("importInspect.asRoot")}
            help={t("importInspect.asRootHelp")}
            disabled={categoryId === ""}
          >
            <Switch
              label={t("importInspect.asRoot")}
              checked={asRoot && categoryId !== ""}
              disabled={categoryId === ""}
              onChange={setAsRoot}
            />
          </SettingRow>
        </div>
      </details>
      {addRoot.isSuccess && (
        <p className="w-full text-xs text-ink-muted">
          Added as a root folder of the library; it is being scanned where it is. See Storage → Folders.
        </p>
      )}
      {addRoot.isError && (
        <p className="w-full text-xs text-danger">
          {(addRoot.error as { detail?: string }).detail ?? t("importInspect.addRootFailed")}
        </p>
      )}
      {inspect.isSuccess && inspect.data?.already_queued && (
        <p className="w-full text-xs text-ink-muted">
          {t("import.anIdenticalImportOf")}
        </p>
      )}
      {inspect.isSuccess && !inspect.data?.already_queued && (
        <p className="w-full text-xs text-ink-muted">
          Queued. It appears below when it starts; imports run one at a time.
        </p>
      )}
      {inspect.isError && (
        <p className="w-full text-xs text-danger">
          {(inspect.error as { detail?: string }).detail ?? t("importInspect.queueFailed")}
        </p>
      )}
    </form>
  );
}
