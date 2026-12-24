import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Replace } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { useRootFolders } from "@/lib/resources";
import { problemText } from "@/lib/useNotifications";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";

import { IdentifyAs, type IdentityChoice } from "../IdentifyAs";
import { folderOf } from "./TakeBackMatch";

type Work = components["schemas"]["WorkDetail"];

/** "Fix a wrong match": say which album these files really are, by search, link or id. The folders' match is taken back
 *  and each of this work's files is placed as the album named; nothing moves on disk. */
export function FixMatch({ work, categoryId }: { work: Work; categoryId: number }) {
  const [open, setOpen] = useState(false);
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const roots = useRootFolders().data;
  const details = useQuery({
    queryKey: ["file-details", work.id],
    queryFn: () => ok(api.GET("/works/{id}/file-details", { params: { path: { id: work.id } } })),
  });
  // The files whose folder is known; each is placed on its own, so another album in the same folder is not taken along.
  const files = (details.data?.files ?? []).flatMap((file) => {
    const primary = file.paths.find((place) => place.primary);
    const folder = primary && roots ? folderOf([primary.path], roots) : undefined;
    return folder ? [{ id: file.media_object_id, folder }] : [];
  });
  const fix = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (choice: IdentityChoice) => {
      const folders = new Map(files.map((file) => [`${file.folder.rootFolderId}:${file.folder.directory}`, file.folder]));
      for (const folder of folders.values()) {
        await ok(api.POST("/library/unmatch", { body: { root_folder_id: folder.rootFolderId, directory: folder.directory, recursive: false } }));
      }
      let placed: number | undefined;
      for (const file of files) {
        const answer = await ok(api.POST("/library/unidentified/{mediaObjectId}/resolve", {
          params: { path: { mediaObjectId: file.id } },
          body: { category_id: categoryId, provider: choice.provider, external_id: choice.external_id },
        }));
        placed = answer.work_id;
      }
      return placed;
    },
    onSuccess: (placed) => {
      setOpen(false);
      void queryClient.invalidateQueries();
      if (placed !== undefined) void navigate({ to: "/works/$id", params: { id: String(placed) } });
    },
    // What was taken back and not placed waits in Unidentified.
    onError: () => void queryClient.invalidateQueries(),
  });
  if (files.length === 0 && !open) return null;
  return (
    <>
      <Button icon={<Replace aria-hidden className="size-4" />} onClick={() => setOpen(true)}>
        {t("fixMatch.button")}
      </Button>
      {open && (
        <Dialog title={t("fixMatch.title")} description={t("fixMatch.explain", { count: files.length })} width="wide" onClose={() => setOpen(false)}>
          <IdentifyAs categoryId={categoryId} guess="" busy={fix.isPending} failed={fix.isError ? problemText(fix.error) : null} onPlace={(choice) => fix.mutate(choice)} />
        </Dialog>
      )}
    </>
  );
}
