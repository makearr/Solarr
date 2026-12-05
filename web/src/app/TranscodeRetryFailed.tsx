import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";

/** One "Retry failed (N)" action for every Transcode tab: it retries each failed file at once, with the numbers from the summary. */
export function RetryFailed() {
  const queryClient = useQueryClient();
  const summary = useQuery({ queryKey: ["transcode-summary"], queryFn: () => ok(api.GET("/transcode/summary")), refetchInterval: 30_000 });
  const retry = useMutation({
    mutationFn: () => ok(api.POST("/transcode/items/retry", { body: { state: "failed" } })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["transcode-files"] });
      void queryClient.invalidateQueries({ queryKey: ["transcode-summary"] });
      void queryClient.invalidateQueries({ queryKey: ["transcode-overview"] });
    },
  });
  const failed = summary.data?.counts.failed ?? 0;
  if (failed === 0) return null;
  return (
    <div className="ml-auto pb-1">
      <Button busy={retry.isPending} onClick={() => retry.mutate()}>
        {t("transcode.retryAllFailed", { count: failed })}
      </Button>
    </div>
  );
}
