import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { BadgeCheck } from "lucide-react";
import { useState } from "react";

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

const PAGES_LOOKED_AT = 10;

/** "Identify as" for a work known only by its own folder or tags, for every media type: its folder's files are taken
 *  back and placed as the work the person picks, the same way the Unidentified list places them. */
export function IdentifyUnverifiedWork({ work, categoryId }: { work: Work; categoryId: number }) {
  const [open, setOpen] = useState(false);
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const roots = useRootFolders().data;
  const details = useQuery({
    enabled: open,
    queryKey: ["file-details", work.id],
    queryFn: () => ok(api.GET("/works/{id}/file-details", { params: { path: { id: work.id } } })),
  });
  const paths = (details.data?.files ?? []).flatMap((file) => file.paths.filter((place) => place.primary).map((place) => place.path));
  const folder = roots ? folderOf(paths, roots) : undefined;

  const place = useMutation({
    mutationFn: async (choice: IdentityChoice) => {
      if (!folder) throw new Error(t("identifyUnverified.noFolder"));
      await ok(api.POST("/library/unmatch", { body: { root_folder_id: folder.rootFolderId, directory: folder.directory, recursive: false } }));
      const prefix = folder.directory === "" ? "" : `${folder.directory}/`;
      let cursor: string | undefined;
      for (let page = 0; page < PAGES_LOOKED_AT; page++) {
        const queued = await ok(api.GET("/library/unidentified", { params: { query: { category_id: categoryId, limit: 200, cursor } } }));
        const file = queued.items.find((one) => one.root_folder_id === folder.rootFolderId && one.rel_path.startsWith(prefix) && !one.rel_path.slice(prefix.length).includes("/"));
        if (file) {
          await ok(api.POST("/library/unidentified/{mediaObjectId}/resolve", {
            params: { path: { mediaObjectId: file.media_object_id } },
            body: { category_id: categoryId, provider: choice.provider, external_id: choice.external_id, group: choice.group, parts: choice.parts, whole_folder: true },
          }));
          return;
        }
        cursor = queued.next_cursor ?? undefined;
        if (!cursor) break;
      }
      throw new Error(t("identifyUnverified.notFound"));
    },
    onSuccess: () => {
      void queryClient.invalidateQueries();
      void navigate({ to: "/" });
    },
  });

  return (
    <>
      <Button icon={<BadgeCheck aria-hidden className="size-4" />} onClick={() => setOpen(true)}>
        {t("identifyUnverified.button")}
      </Button>
      {open && (
        <Dialog title={t("identifyUnverified.title")} description={work.title} width="wide" onClose={() => setOpen(false)}>
          <IdentifyAs
            categoryId={categoryId}
            guess={work.title}
            busy={place.isPending}
            failed={place.isError ? problemText(place.error) : null}
            onPlace={(choice) => place.mutate(choice)}
          />
        </Dialog>
      )}
    </>
  );
}
