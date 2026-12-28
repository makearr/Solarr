import { useQuery } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { formatBytes } from "@/lib/format";
import { t } from "@/lib/i18n";
import { useQualityProfiles, useRootFolders } from "@/lib/resources";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { useLibrary } from "@/lib/useLibrary";

import { titleFolder } from "./panelSelection";

type Detail = components["schemas"]["WorkDetail"];

/** The title's own folder, from where its first files lie. */
function useTitleFolder(work: Detail, root: string | undefined): string | undefined {
  const group = work.groups?.find((entry) => entry.present_count > 0);
  const parts = useQuery({
    queryKey: ["work", work.id, "folder", group?.ref],
    enabled: group !== undefined,
    queryFn: () => ok(api.GET("/works/{id}/parts", { params: { path: { id: work.id }, query: { limit: 20, ...(group?.ref ? { group: group.ref } : {}) } } })),
  });
  const file = work.files?.find((entry) => entry.path)?.path ?? parts.data?.items.find((part) => part.file?.path)?.file?.path;
  return titleFolder(file, root, (work.groups ?? []).some((entry) => entry.ref !== ""));
}

/** The facts of one title, as its page and the detail panel list them. */
export function useWorkDetails(work: Detail, categoryId: string | undefined, listed?: { monitored?: boolean; size_bytes?: number }): [string, string][] {
  const administrator = useIsAdministrator();
  const library = useLibrary(categoryId ?? "");
  // Profile and folder are the edit dialog's read, which only an editor may make.
  const editable = work.can_request && (administrator || library?.permission === "manage");
  const edit = useQuery({ queryKey: ["work-edit", work.id], enabled: editable, queryFn: () => ok(api.GET("/works/{id}/edit", { params: { path: { id: work.id } } })) });
  const profiles = useQualityProfiles();
  const roots = useRootFolders();
  const folder = useTitleFolder(work, roots.data?.find((root) => root.id === edit.data?.root_folder_ids?.[0])?.path);
  const profile = edit.data && (profiles.data?.find((entry) => entry.id === edit.data.profile_id)?.name ?? t("workPanel.libraryProfile"));
  const monitored = work.groups?.some((group) => group.monitored) ?? listed?.monitored ?? false;
  const size = listed?.size_bytes ?? (work.files ?? []).reduce((sum, file) => sum + (file.size_bytes ?? 0), 0);
  const rows: [string, string | undefined][] = [
    [t("franchise.monitored"), monitored ? t("searching.yes") : t("searching.no")],
    [t("addDialog.profile"), profile],
    [t("transcode.files.size"), size ? formatBytes(size) : undefined],
    [t("workPanel.folder"), folder],
  ];
  return rows.filter((row): row is [string, string] => row[1] !== undefined);
}
