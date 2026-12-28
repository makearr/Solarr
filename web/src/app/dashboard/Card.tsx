import { Link } from "@tanstack/react-router";
import type { LucideIcon } from "lucide-react";
import type { ReactNode } from "react";

import { t } from "@/lib/i18n";

interface Titled {
  readonly icon: LucideIcon;
  readonly title: string;
  readonly to?: string;
}

/** A widget's frame: title, where it leads, and a body that scrolls when the widget is made small. */
export function Card({ icon: Icon, title, to, action, children }: Titled & { action?: ReactNode; children: ReactNode }) {
  return (
    <section aria-label={title} className="flex h-full min-h-0 flex-col gap-2 rounded-[14px] border border-border-subtle bg-surface p-4">
      <div className="flex shrink-0 items-center gap-2">
        <Icon aria-hidden className="size-4 shrink-0 text-accent" />
        <h2 className="min-w-0 flex-1 truncate text-sm font-semibold">{title}</h2>
        {action}
        {to && <Link to={to} className="shrink-0 text-xs text-accent hover:underline">{t("dashboard.viewAll")}</Link>}
      </div>
      <div className="min-h-0 flex-1 overflow-y-auto text-sm">{children}</div>
    </section>
  );
}

/** One number with its name, the whole card a link to the page that explains it, where the viewer may open one. */
export function Figure({ icon: Icon, label, value, to, tone = "text-accent" }: { icon: LucideIcon; label: string; value: string; to?: string; tone?: string }) {
  const box = "flex h-full min-w-0 items-center gap-3 max-md:min-h-[82px] rounded-[14px] border border-border-subtle bg-surface px-4";
  const body = (
    <>
      <span className={`flex size-10 shrink-0 items-center justify-center rounded-lg bg-canvas ${tone}`}>
        <Icon aria-hidden className="size-5" />
      </span>
      <span className="min-w-0">
        <span className="block truncate text-2xl leading-7 font-semibold tabular-nums">{value}</span>
        <span className="block truncate text-xs text-ink-muted">{label}</span>
      </span>
    </>
  );
  if (!to) return <div className={box}>{body}</div>;
  return <Link to={to} className={`${box} hover:border-accent focus-visible:outline-2 focus-visible:outline-accent`}>{body}</Link>;
}

/** What a widget says while it has nothing to list: still loading, failed, or empty. */
export function Status({ query, empty }: { query: { isLoading: boolean; error: unknown }; empty?: string }) {
  if (query.isLoading) return <p className="text-xs text-ink-muted">{t("dashboard.loading")}</p>;
  if (query.error != null) return <p className="text-xs text-danger">{t("dashboard.widgetFailed")}</p>;
  return empty ? <p className="text-xs text-ink-muted">{empty}</p> : null;
}

export function Bar({ share, warn }: { share: number; warn?: boolean }) {
  return (
    <span aria-hidden className="block h-1.5 w-full overflow-hidden rounded-full bg-border-subtle">
      <span className={`block h-full ${warn ? "bg-warn" : "bg-accent"}`} style={{ width: `${Math.round(Math.min(1, Math.max(0, share)) * 100)}%` }} />
    </span>
  );
}
