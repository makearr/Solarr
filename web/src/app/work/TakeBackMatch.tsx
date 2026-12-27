import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Undo2 } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { useRootFolders } from "@/lib/resources";
import { problemText } from "@/lib/useNotifications";
import { Button } from "@/ui/Button";
import { useConfirm } from "@/ui/useConfirm";

type Work = components["schemas"]["WorkDetail"];

/** The folder of the work's first file as the root folder holding it and the path below that root, or nothing while the files have no known place. */
export function folderOf(paths: readonly string[], roots: readonly { id: number; path: string }[]): { rootFolderId: number; directory: string } | undefined {
  const first = paths[0];
  if (!first) return undefined;
  const root = roots.filter((one) => first.startsWith(`${one.path.replace(/\/$/, "")}/`)).sort((a, b) => b.path.length - a.path.length)[0];
  if (!root) return undefined;
  const below = first.slice(root.path.replace(/\/$/, "").length + 1);
  return { rootFolderId: root.id, directory: below.includes("/") ? below.slice(0, below.lastIndexOf("/")) : "" };
}

/** "Take back this match": the folder's files wait in Unidentified, held out of the scans, to be placed by hand. */
export function TakeBackMatch({ work }: { work: Work }) {
  const { ask, dialog } = useConfirm();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const roots = useRootFolders().data;
  const details = useQuery({
    queryKey: ["file-details", work.id],
    queryFn: () => ok(api.GET("/works/{id}/file-details", { params: { path: { id: work.id } } })),
  });
  const paths = (details.data?.files ?? []).flatMap((file) => file.paths.filter((place) => place.primary).map((place) => place.path));
  const folder = roots ? folderOf(paths, roots) : undefined;
  const takeBack = useMutation({
    mutationFn: (target: { rootFolderId: number; directory: string }) =>
      ok(api.POST("/library/unmatch", { body: { root_folder_id: target.rootFolderId, directory: target.directory, recursive: false } })),
    onSuccess: () => {
      void queryClient.invalidateQueries();
      void navigate({ to: "/review/unidentified" });
    },
  });
  if (!folder) return null;
  return (
    <>
      {dialog}
      <Button
        icon={<Undo2 aria-hidden className="size-4" />}
        disabled={takeBack.isPending}
        onClick={() =>
          ask({
            title: t("unmatch.title"),
            consequence: t("unmatch.consequence", { folder: folder.directory || "/" }),
            confirmLabel: t("unmatch.confirm"),
            run: () => takeBack.mutate(folder),
          })
        }
      >
        {t("unmatch.button")}
      </Button>
      {takeBack.isError && <span className="text-xs text-danger">{problemText(takeBack.error)}</span>}
    </>
  );
}
