import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Inbox } from "lucide-react";
import { EmptyState } from "@/ui/EmptyState";
import { useState } from "react";
import { t } from "@/lib/i18n";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { useIsAdministrator } from "@/lib/useAdministrator";

import { Card } from "./SettingsCard";

type RequestView = components["schemas"]["RequestView"];

const STATE_LABEL: Record<RequestView["state"], string> = {
  PENDING: t("requests.waitingForApproval"),
  APPROVED: t("requests.approved"),
  DECLINED: t("requests.declined"),
  FULFILLED: t("peopleIndex.added"),
};

/** What people asked to have added. An administrator sees everyone's and decides the waiting ones; anyone else sees
 *  their own and how each was answered. */
export function Requests() {
  const queryClient = useQueryClient();
  const administrator = useIsAdministrator();
  const requests = useQuery({
    queryKey: ["requests"],
    queryFn: () => ok(api.GET("/requests", { params: { query: { limit: 200 } } })),
  });
  const decided = () => void queryClient.invalidateQueries({ queryKey: ["requests"] });
  const approve = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (id: number) => ok(api.POST("/requests/{id}/approve", { params: { path: { id } } })),
    onSuccess: () => {
      decided();
      void queryClient.invalidateQueries({ queryKey: ["works"] });
    },
  });
  const decline = useMutation({
    meta: { handlesErrors: true },
    mutationFn: ({ id, reason }: { id: number; reason: string }) =>
      ok(api.POST("/requests/{id}/decline", { params: { path: { id } }, body: { reason } })),
    onSuccess: () => {
      decided();
      setDeclining(undefined);
    },
  });
  const [declining, setDeclining] = useState<number>();
  const [reason, setReason] = useState("");
  const items = requests.data?.items ?? [];
  const waiting = items.filter((entry) => entry.state === "PENDING");

  return (
    <div className="page-body">
      <h1 className="sr-only">{t("providerDefs.testRequests")}</h1>
    <Card
      title={t("providerDefs.testRequests")}
      help={
        administrator
          ? t("requests.adminHelp")
          : t("requests.whatYouAskedForAnd")
      }
    >
      {requests.isLoading && <p className="text-sm text-ink-muted">{t("mediaServers.loading")}</p>}
      {requests.error !== null && <p className="text-sm text-ink-muted">{t("requests.readFailed")}</p>}
      {requests.data && items.length === 0 && (
        <EmptyState icon={<Inbox aria-hidden className="size-6" />} title={t("requests.empty")} hint={t("requests.emptyHint")} action={<Link to="/add" className="rounded-md bg-accent-fill px-3 py-1.5 text-sm text-accent-ink">{t("addAnywhere.addToLibrary")}</Link>} />
      )}
      {administrator && waiting.length > 0 && (
        <p className="text-xs text-ink-muted">{t("requests.waitingForADecision", { count: waiting.length })}</p>
      )}
      <ul className="flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto">
        {items.map((entry) => (
          <li key={entry.id} className="flex flex-col gap-2 rounded-md border border-border-subtle bg-surface px-3 py-2 text-sm">
            <div className="flex items-center gap-3">
              <div className="min-w-0 flex-1">
                <div className="truncate font-medium">{entry.title}</div>
                <div className="truncate text-xs text-ink-muted">
                  {[
                    administrator ? `by ${entry.username}` : undefined,
                    entry.media_type,
                    entry.kind,
                    entry.monitor_option ? `monitor ${entry.monitor_option}` : undefined,
                    entry.specials ? "with specials" : undefined,
                    new Date(entry.created_at).toLocaleDateString(),
                    STATE_LABEL[entry.state],
                    entry.decline_reason ? `“${entry.decline_reason}”` : undefined,
                  ]
                    .filter(Boolean)
                    .join(" · ")}
                </div>
              </div>
              {administrator && entry.state === "PENDING" && (
                <div className="flex shrink-0 gap-2">
                  <button
                    type="button"
                    disabled={approve.isPending}
                    onClick={() => approve.mutate(entry.id)}
                    className="rounded-md border border-border-subtle px-2 py-1 text-xs enabled:hover:text-accent disabled:opacity-50"
                  >
                    {t("requests.approve")}
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      setDeclining(declining === entry.id ? undefined : entry.id);
                      setReason("");
                    }}
                    className="rounded-md border border-border-subtle px-2 py-1 text-xs text-ink-muted hover:text-ink"
                  >
                    {t("requests.decline")}
                  </button>
                </div>
              )}
            </div>
            {declining === entry.id && (
              <form
                className="flex items-center gap-2"
                onSubmit={(event) => {
                  event.preventDefault();
                  decline.mutate({ id: entry.id, reason });
                }}
              >
                <input
                  autoFocus
                  value={reason}
                  onChange={(event) => setReason(event.target.value)}
                  placeholder={t("requests.reasonShownToTheRequester")}
                  aria-label={t("requests.declineReason")}
                  className="min-w-0 flex-1 rounded-md border border-border-subtle bg-canvas px-2 py-1 text-xs"
                />
                <button type="submit" disabled={decline.isPending} className="rounded-md border border-border-subtle px-2 py-1 text-xs disabled:opacity-50">
                  {t("requests.decline2")}
                </button>
              </form>
            )}
          </li>
        ))}
      </ul>
      {(approve.isError || decline.isError) && (
        <p className="text-xs text-danger">{((approve.error ?? decline.error) as { detail?: string }).detail ?? t("requests.thatCouldNotBeDecided")}</p>
      )}
    </Card>
    </div>
  );
}
