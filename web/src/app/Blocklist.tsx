import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";

import { Card } from "./SettingsCard";
import { Ban } from "lucide-react";
import { Button } from "@/ui/Button";
import { EmptyState } from "@/ui/EmptyState";
import { Message } from "@/ui/Message";
import { Failed } from "@/ui/Failed";

/** The engine's reason codes in words; a code this build does not know is shown as it is. */
const REASON_LABELS: Record<string, string> = {
  DOWNLOAD_FAILED: t("blocklist.downloadFailed"),
  STALLED: t("blocklist.stalled"),
  CORRUPT: t("blocklist.corrupt"),
  IMPORT_FAILED: t("blocklist.importFailed"),
  REJECTED_WORSE: t("blocklist.rejectedAsWorse"),
  MANUAL: t("blocklist.blockedByAPerson"),
  GONE_AT_INDEXER: t("blocklist.noLongerAtTheIndexer"),
};

/** Section 10.11's failure memory, read and reversible. A release lands here
 *  when it fails; an automatic entry ages out on its own, a manual one stays
 *  until someone removes it. Removing one only allows it to be grabbed
 *  again -- it does not grab it. */
export function Blocklist() {
  const queryClient = useQueryClient();

  const entries = useInfiniteQuery({
    queryKey: ["blocklist"],
    initialPageParam: undefined as number | undefined,
    queryFn: ({ pageParam }) => ok(api.GET("/blocklist", { params: { query: { limit: 100, after: pageParam } } })),
    getNextPageParam: (last) => last.next_cursor,
  });
  const blocked = entries.data?.pages.flatMap((page) => page.items) ?? [];

  const remove = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (id: number) => {
      await ok(api.DELETE("/blocklist/{id}", { params: { path: { id } } }));
    },
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["blocklist"] }),
  });

  return (
    <Card
      title={t("blocklist.failedReleases")}
      help={t("blocklist.releasesThatFailedAnd")}
    >
      {entries.isLoading && <Message>{t("mediaServers.loading")}</Message>}
      {entries.error !== null && <Message>{t("blocklist.theBlocklistCouldNot")}</Message>}
      {entries.data && blocked.length === 0 && (
        <EmptyState icon={<Ban aria-hidden className="size-6" />} title={t("blocklist.nothingIsBlockedFailed")} />
      )}

      {blocked.length > 0 && (
        <ul className="flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto">
          {blocked.map((entry) => (
            <li
              key={entry.id}
              className="flex items-center gap-3 rounded-md border border-border-subtle bg-surface px-3 py-2 text-sm"
            >
              <div className="min-w-0 flex-1">
                <div className="truncate font-medium">{entry.title}</div>
                <div className="truncate text-xs text-ink-muted">
                  {REASON_LABELS[entry.reason] ?? entry.reason}
                  {" · "}
                  {entry.source}
                  {entry.expires_at == null ? t("blocklist.permanent") : t("blocklist.until", { expires_at: formatDate(entry.expires_at) })}
                </div>
              </div>
              <button
                type="button"
                disabled={remove.isPending}
                onClick={() => remove.mutate(entry.id)}
                className="shrink-0 rounded-md border border-border-subtle px-2 py-1 text-xs text-ink-muted
                           enabled:hover:text-ink disabled:opacity-50"
              >
                {t("blocklist.allowAgain")}
              </button>
            </li>
          ))}
          {entries.hasNextPage && (
            <li className="self-center">
              <Button busy={entries.isFetchingNextPage} onClick={() => void entries.fetchNextPage()}>{t("discover.more")}</Button>
            </li>
          )}
        </ul>
      )}

      {remove.isError && <Failed error={remove.error}>{t("blocklist.thatCouldNotBe")}</Failed>}
    </Card>
  );
}

function formatDate(value: string): string {
  return new Date(value).toLocaleDateString();
}

export function BlocklistPage() {
  return (
    <div className="h-full overflow-y-auto">
      <h1 className="sr-only">{t("nav.blocklist")}</h1>
      <div className="flex flex-col gap-4 p-6">
        <Blocklist />
      </div>
    </div>
  );
}
