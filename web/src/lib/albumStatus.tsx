import { useQuery } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";

type PersonWork = components["schemas"]["PersonWork"];
export type AlbumStatus = PersonWork["status"];

// One colour vocabulary for every place an album is listed (2026-09-19):
// red incomplete, purple downloading, yellow not released yet, green
// complete, grey unverified (D6), accent kept by a paired instance. The server decides which one; nothing here re-derives it.
const FILL: Record<AlbumStatus, string> = {
  complete: "bg-ok",
  incomplete: "bg-danger",
  downloading: "bg-busy",
  unreleased: "bg-warn",
  unverified: "bg-ink-muted",
  elsewhere: "bg-accent",
};

const TEXT: Record<AlbumStatus, string> = {
  complete: "text-ok",
  incomplete: "text-danger",
  downloading: "text-busy",
  unreleased: "text-warn",
  unverified: "text-ink-muted",
  elsewhere: "text-accent",
};

const LABEL: Record<AlbumStatus, string> = {
  complete: t("albumStatus.complete"),
  incomplete: t("albumStatus.missing"),
  downloading: t("albumStatus.downloading"),
  unreleased: t("albumStatus.notReleasedYet"),
  unverified: t("albumStatus.unverified"),
  elsewhere: t("albumStatus.elsewhereUnnamed"),
};

export function albumStatusLabel(status: AlbumStatus): string {
  return LABEL[status];
}

/** The instance that keeps a library's titles elsewhere: the library's holder, or the only one there is. */
export function useHolderName(): (categoryId?: number | string) => string | undefined {
  const holders = useQuery({ queryKey: ["cold", "holders"], queryFn: () => ok(api.GET("/cold/holders")), staleTime: 300_000 }).data;
  return (categoryId) => {
    const own = holders?.find((holder) => String(holder.category_id) === String(categoryId));
    const only = holders && new Set(holders.map((holder) => holder.name)).size === 1 ? holders[0] : undefined;
    return (own ?? only)?.name;
  };
}

/** albumStatusLabel naming the instance that keeps a title. */
export function useStatusLabel(): (status: AlbumStatus, categoryId?: number | string) => string {
  const holderName = useHolderName();
  return (status, categoryId) => {
    const name = status === "elsewhere" ? holderName(categoryId) : undefined;
    return name ? t("albumStatus.elsewhere", { name }) : LABEL[status];
  };
}

/** A status as text, where only an element can ask for the holder's name. */
export function StatusLabel({ status, categoryId }: { status: AlbumStatus; categoryId?: number | string }) {
  return useStatusLabel()(status, categoryId);
}

export function albumStatusText(status: AlbumStatus): string {
  return TEXT[status];
}

/** The bar under a cover: how much of the album is here, in the status
 *  colour. A fully present album still shows a full bar rather than
 *  nothing, so a row of covers reads at a glance. */
export function AvailabilityBar({
  status,
  present,
  required,
  className = "",
}: {
  status: AlbumStatus;
  present?: number;
  required?: number;
  className?: string;
}) {
  const label = useStatusLabel()(status);
  const total = required ?? 0;
  const have = present ?? 0;
  const fraction = total > 0 ? Math.min(1, have / total) : status === "complete" ? 1 : 0;
  const title =
    total > 0 ? `${have} of ${total} — ${label}` : label;

  return (
    <div
      role="img"
      aria-label={title}
      title={title}
      className={`h-1 w-full overflow-hidden rounded-full bg-border-subtle ${className}`}
    >
      <div className={`h-full ${FILL[status]}`} style={{ width: `${fraction * 100}%` }} />
    </div>
  );
}

export function albumStatusFill(status: AlbumStatus): string {
  return FILL[status];
}
