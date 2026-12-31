import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { Button } from "@/ui/Button";
import { HelpTip } from "@/ui/HelpTip";

/** Keeps a work on this instance whatever cold storage's rules say; only there while cold storage is on. */
export function PinButton({ workId }: { workId: number }) {
  const administrator = useIsAdministrator();
  const queryClient = useQueryClient();
  const key = ["works", workId, "pin"];
  const path = { params: { path: { id: workId } } };
  const pin = useQuery({ queryKey: key, queryFn: () => ok(api.GET("/works/{id}/pin", path)), enabled: administrator });
  const set = useMutation({
    mutationFn: (pinned: boolean) => ok(api.PUT("/works/{id}/pin", { ...path, body: { pinned } })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: key }),
  });
  if (!pin.data?.cold_storage) return null;
  return (
    <span className="flex items-center gap-1 self-center">
      <Button aria-pressed={pin.data.pinned} disabled={set.isPending} onClick={() => set.mutate(!pin.data.pinned)}>
        {t(pin.data.pinned ? "work.pinned" : "work.pin")}
      </Button>
      <HelpTip>{t("work.pinHelp")}</HelpTip>
    </span>
  );
}
