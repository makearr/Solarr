import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Replace } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { problemText } from "@/lib/useNotifications";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";

import { IdentifyAs, type IdentityChoice } from "../IdentifyAs";

type Work = components["schemas"]["WorkDetail"];

/** "Fix a wrong match": say which album these files really are, by search, link or id. The server reads that album
 *  first and then moves this work's files onto it; nothing moves on disk. */
export function FixMatch({ work, categoryId }: { work: Work; categoryId: number }) {
  const [open, setOpen] = useState(false);
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const details = useQuery({
    queryKey: ["file-details", work.id],
    queryFn: () => ok(api.GET("/works/{id}/file-details", { params: { path: { id: work.id } } })),
  });
  const files = details.data?.files ?? [];
  const fix = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (choice: IdentityChoice) =>
      (await ok(api.POST("/works/{id}/rematch", {
        params: { path: { id: work.id } },
        body: { category_id: categoryId, provider: choice.provider, external_id: choice.external_id },
      }))).work_id,
    onSuccess: (placed) => {
      setOpen(false);
      void queryClient.invalidateQueries();
      void navigate({ to: "/works/$id", params: { id: String(placed) } });
    },
  });
  if (files.length === 0 && !open) return null;
  return (
    <>
      <Button icon={<Replace aria-hidden className="size-4" />} onClick={() => setOpen(true)}>
        {t("fixMatch.button")}
      </Button>
      {open && (
        <Dialog title={t("fixMatch.title")} description={t("fixMatch.explain", { count: files.length })} width="wide" onClose={() => setOpen(false)}>
          <IdentifyAs categoryId={categoryId} catalogueLinks guess="" busy={fix.isPending} failed={fix.isError ? problemText(fix.error) : null} onPlace={(choice) => fix.mutate(choice)} />
        </Dialog>
      )}
    </>
  );
}
