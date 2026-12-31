import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import { useStatusLabel } from "@/lib/albumStatus";
import { t } from "@/lib/i18n";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { Button } from "@/ui/Button";
import { HelpTip } from "@/ui/HelpTip";

/** Keeps a work on this instance whatever cold storage's rules say; only there while cold storage is on.
 *  A work a paired instance keeps says so beside it. */
export function PinButton({ workId, categoryId, elsewhere }: { workId: number; categoryId?: number | string; elsewhere?: boolean }) {
  const statusLabel = useStatusLabel();
  const administrator = useIsAdministrator();
  const queryClient = useQueryClient();
  const key = ["works", workId, "pin"];
  const path = { params: { path: { id: workId } } };
  const pin = useQuery({ queryKey: key, queryFn: () => ok(api.GET("/works/{id}/pin", path)), enabled: administrator });
  const set = useMutation({
    mutationFn: (pinned: boolean) => ok(api.PUT("/works/{id}/pin", { ...path, body: { pinned } })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: key }),
  });
  const badge = elsewhere && <span className="rounded-full border border-current px-2 py-0.5 text-xs text-accent">{statusLabel("elsewhere", categoryId)}</span>;
  if (!pin.data?.cold_storage) return badge ? <span className="self-center">{badge}</span> : null;
  return (
    <span className="flex items-center gap-1 self-center">
      {badge}
      <Button aria-pressed={pin.data.pinned} disabled={set.isPending} onClick={() => set.mutate(!pin.data.pinned)}>
        {t(pin.data.pinned ? "work.pinned" : "work.pin")}
      </Button>
      <HelpTip>{t("work.pinHelp")}</HelpTip>
    </span>
  );
}
