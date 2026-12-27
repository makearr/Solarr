import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { useNow } from "@/lib/useNow";
import { Link } from "@tanstack/react-router";
import { EmptyState } from "@/ui/EmptyState";
import { Failed } from "@/ui/Failed";
import { PageHeader } from "@/ui/PageHeader";
import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, Bell, CheckCircle2, XCircle , BellOff } from "lucide-react";
import { useEffect, useState } from "react";
import { t } from "@/lib/i18n";

import { api, ok } from "@/api/client";
import { useIsAdministrator } from "@/lib/useAdministrator";
import { healthMessage } from "@/lib/healthMessage";
import { isTierVisible, useTier } from "@/lib/useTier";

import { pageTier } from "./sections";

const SEEN_KEY = "solarr.notifications.seen";
const SEEN_EVENT = "solarr:notifications-seen";
const RECENT_IN_BELL = 5;
const WEEK_MS = 7 * 24 * 60 * 60 * 1000;

/** Looking at the notifications clears the bell; the list itself keeps what it showed. */
function markSeen(): void {
  try {
    localStorage.setItem(SEEN_KEY, String(Date.now()));
    window.dispatchEvent(new Event(SEEN_EVENT));
  } catch {
    // A per-browser convenience; losing it costs a badge that stays.
  }
}

function readSeen(): number {
  try {
    return Number(localStorage.getItem(SEEN_KEY)) || 0;
  } catch {
    return 0;
  }
}

/** What needs attention: the instance's standing warnings (D9), and the last week's failed downloads and
 *  imports, newer than what this browser has seen. The warnings go away when their cause does. */
function useNotificationCentre() {
  const tier = useTier();
  const now = useNow();
  // The instance checks are the administrator's; anyone else gets only their own failed downloads.
  const administrator = useIsAdministrator();
  const health = useQuery({
    queryKey: ["system-health"],
    queryFn: () => ok(api.GET("/system/health")),
    refetchInterval: 60_000,
    enabled: administrator,
  });
  const history = useQuery({
    queryKey: ["history", "notifications"],
    queryFn: async () => {
      const { data, error } = await api.GET("/history", { params: { query: { limit: 100, outcomes: true } } });
      if (error) throw error;
      return data.items;
    },
    refetchInterval: 60_000,
  });
  const warnings = (health.data ?? []).filter((check) => check.link == null || isTierVisible(tier, pageTier(check.link)));
  const cutoff = now - WEEK_MS;
  const events = (history.data ?? []).filter((item) => new Date(item.at).getTime() >= cutoff);
  return { warnings, events, loading: health.isLoading || history.isLoading, healthError: health.error, historyError: history.error };
}

/** The header's bell: a count of standing warnings plus failures this browser has not looked at yet. */
export function NotificationBell() {
  const { warnings, events } = useNotificationCentre();
  const [seen, setSeen] = useState(readSeen);
  useEffect(() => {
    const update = () => setSeen(readSeen());
    window.addEventListener(SEEN_EVENT, update);
    window.addEventListener("storage", update);
    return () => {
      window.removeEventListener(SEEN_EVENT, update);
      window.removeEventListener("storage", update);
    };
  }, []);
  const fresh = events.filter((item) => item.kind === "failed" && new Date(item.at).getTime() > seen).length;
  const count = warnings.length + fresh;
  const itemStyle = "flex cursor-default items-start gap-2 rounded px-2 py-1.5 outline-none data-[highlighted]:bg-canvas";
  const label = count > 0 ? t("notifications.bellCount", { count }) : t("notifications.bell");
  return (
    <DropdownMenu.Root onOpenChange={(open) => open && markSeen()}>
      <DropdownMenu.Trigger
        aria-label={label}
        className="relative shrink-0 rounded-md p-1.5 text-ink-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
      >
        <Bell aria-hidden className="size-4" />
        {count > 0 && (
          <span className="absolute -right-0.5 -top-0.5 min-w-4 rounded-full bg-danger px-1 text-center text-[0.625rem] leading-4 text-white dark:text-black">
            {count}
          </span>
        )}
      </DropdownMenu.Trigger>
      <DropdownMenu.Portal>
        <DropdownMenu.Content align="end" sideOffset={4} className="z-50 w-96 max-w-[calc(100vw-2rem)] rounded-md border border-border-subtle bg-surface p-1 text-sm shadow-lg">
          {warnings.length === 0 && events.length === 0 && (
            <div className="px-2 py-3 text-center text-ink-muted">{t("notifications.bellNothing")}</div>
          )}
          {warnings.slice(0, RECENT_IN_BELL).map((check) => (
            <DropdownMenu.Item key={`${check.id}:${check.message}`} asChild>
              <Link to={check.link ?? "/activity/notifications"} className={itemStyle}>
                {check.severity === "error"
                  ? <XCircle aria-hidden className="mt-0.5 size-4 shrink-0 text-danger" />
                  : <AlertTriangle aria-hidden className="mt-0.5 size-4 shrink-0 text-ink-muted" />}
                <span className="min-w-0 flex-1">{healthMessage(check)}</span>
              </Link>
            </DropdownMenu.Item>
          ))}
          {events.slice(0, RECENT_IN_BELL).map((item) => (
            <DropdownMenu.Item key={item.id} asChild>
              <Link to="/activity/history" className={itemStyle}>
                {item.kind === "failed"
                  ? <XCircle aria-hidden className="mt-0.5 size-4 shrink-0 text-danger" />
                  : <CheckCircle2 aria-hidden className="mt-0.5 size-4 shrink-0 text-ok" />}
                <span className="min-w-0 flex-1 truncate">
                  {item.kind === "failed" ? t("blocklist.downloadFailed") : item.kind === "imported" ? t("notifications.imported") : item.kind}: {item.work_title ?? item.release_title}
                </span>
              </Link>
            </DropdownMenu.Item>
          ))}
          <DropdownMenu.Separator className="my-1 h-px bg-border-subtle" />
          <DropdownMenu.Item asChild>
            <Link to="/activity/notifications" className={`${itemStyle} text-accent`}>{t("notifications.seeAll")}</Link>
          </DropdownMenu.Item>
        </DropdownMenu.Content>
      </DropdownMenu.Portal>
    </DropdownMenu.Root>
  );
}

export function Notifications() {
  const { warnings, events, loading, healthError, historyError } = useNotificationCentre();
  const [seen] = useState(readSeen);
  // Opening the centre is looking at it: the bell clears, the list keeps what it showed.
  useEffect(() => {
    const timer = window.setTimeout(markSeen, 1500);
    return () => window.clearTimeout(timer);
  }, []);

  return (
    <div className="mx-auto flex h-full max-w-3xl flex-col gap-6 overflow-y-auto p-6">
      <header className="flex flex-col gap-1">
        <PageHeader title={t("notifications.bell")} />
        <p className="text-sm text-ink-muted">
          {t("notifications.whatNeedsYourAttentionWarnings")}
        </p>
      </header>

      <section className="flex flex-col gap-2">
        <h2 className="text-sm font-medium">{t("notifications.warnings")}</h2>
        {loading && <p className="text-sm text-ink-muted">{t("mediaServers.loading")}</p>}
        {healthError !== null && <Failed error={healthError}>{t("notifications.checksFailed")}</Failed>}
        {!loading && healthError === null && warnings.length === 0 && (
          <p className="flex items-center gap-2 text-sm text-ink-muted">
            <CheckCircle2 aria-hidden className="size-4 text-ok" />
            {t("notifications.noProblems")}
          </p>
        )}
        <ul className="flex flex-col gap-1">
          {warnings.map((check) => (
            <li
              key={`${check.id}:${check.message}`}
              className="flex items-start gap-2 rounded-md border border-border-subtle bg-surface px-3 py-2 text-sm"
            >
              {check.severity === "error" ? (
                <XCircle aria-hidden className="mt-0.5 size-4 shrink-0 text-danger" />
              ) : (
                <AlertTriangle aria-hidden className="mt-0.5 size-4 shrink-0 text-ink-muted" />
              )}
              <span className="flex-1">{healthMessage(check)}</span>
              {check.link != null && (
                <Link to={check.link} className="shrink-0 text-xs text-accent hover:underline">
                  {t("notifications.fix")}
                </Link>
              )}
            </li>
          ))}
        </ul>
      </section>

      <section className="flex flex-col gap-2">
        <h2 className="text-sm font-medium">{t("notifications.lastWeek")}</h2>
        {historyError !== null && <Failed error={historyError}>{t("history.readFailed")}</Failed>}
        {!loading && historyError === null && events.length === 0 && <EmptyState icon={<BellOff aria-hidden className="size-6" />} title={t("notifications.noEvents")} />}
        <ul className="flex flex-col gap-1">
          {events.map((item) => (
            <li
              key={item.id}
              className={`flex items-start gap-2 rounded-md border bg-surface px-3 py-2 text-sm ${
                item.kind === "failed" && new Date(item.at).getTime() > seen ? "border-danger" : "border-border-subtle"
              }`}
            >
              {item.kind === "failed" ? (
                <XCircle aria-hidden className="mt-0.5 size-4 shrink-0 text-danger" />
              ) : (
                <CheckCircle2 aria-hidden className="mt-0.5 size-4 shrink-0 text-ok" />
              )}
              <span className="min-w-0 flex-1">
                <span className="block truncate">
                  {item.kind === "failed" ? t("blocklist.downloadFailed") : item.kind === "imported" ? t("notifications.imported") : item.kind}:{" "}
                  {item.work_id != null ? (
                    <Link to="/works/$id" params={{ id: String(item.work_id) }} className="hover:underline">
                      {item.work_title ?? item.release_title}
                    </Link>
                  ) : (
                    (item.work_title ?? item.release_title)
                  )}
                  {item.artist ? ` - ${item.artist}` : ""}
                </span>
                {item.detail && <span className="block truncate text-xs text-ink-muted">{item.detail}</span>}
              </span>
              <span className="shrink-0 text-xs text-ink-muted">{new Date(item.at).toLocaleString()}</span>
            </li>
          ))}
        </ul>
        <Link to="/activity/history" className="w-fit text-xs text-accent hover:underline">
          {t("notifications.allHistory")}
        </Link>
      </section>
    </div>
  );
}
