import { Link } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { useCategories, useLibraryTree } from "@/lib/resources";

import { formatBytes } from "./Queue";

type Bin = components["schemas"]["TargetSizeBin"]["key"];

const BIN_LABELS: Record<Bin, string> = {
  under_50: "under 50%",
  "50_to_80": "50-80%",
  "80_to_120": "80-120%",
  "120_to_200": "120-200%",
  over_200: "over 200%",
};

/** Per library: what is wanted and present, the items taking most space, and how file sizes sit against the target size. */
export function SystemLibraryFigures() {
  const tree = useLibraryTree();
  const categories = useCategories();
  const worksOf = (id: number) => categories.data?.find((category) => category.id === id)?.works ?? 0;
  return (
    <div className="flex flex-col gap-4">
      {(tree.data ?? []).map((library) => {
        const members = library.members ?? [library];
        const wanted = members.reduce((sum, member) => sum + (member.wanted ?? 0), 0);
        const present = members.reduce((sum, member) => sum + worksOf(member.id), 0);
        return (
          <section key={library.id} className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-surface p-4">
            <header className="flex flex-wrap items-baseline gap-x-4 gap-y-1">
              <h2 className="text-sm font-medium">{library.name}</h2>
              <span className="text-xs text-ink-muted">{t("systemStatistics.libraryPresent", { count: present })}</span>
              <span className="text-xs text-ink-muted">{t("systemStatistics.libraryWanted", { count: wanted })}</span>
            </header>
            {members.map((member) => (
              <MemberFigures key={member.id} id={member.id} label={members.length > 1 ? member.media_type : ""} />
            ))}
          </section>
        );
      })}
    </div>
  );
}

function MemberFigures({ id, label }: { id: number; label: string }) {
  const statistics = useQuery({ queryKey: ["category-statistics", id], queryFn: () => ok(api.GET("/categories/{id}/statistics", { params: { path: { id } } })) });
  const size = useQuery({ queryKey: ["target-size", String(id)], queryFn: () => ok(api.GET("/categories/{id}/target-size", { params: { path: { id } } })) });
  const largest = statistics.data?.series_by_size ?? [];
  const bins = size.data?.size_distribution ?? [];
  const judged = bins.reduce((sum, bin) => sum + bin.count, 0);
  return (
    <div className="grid gap-4 lg:grid-cols-2">
      <div className="flex flex-col gap-1">
        <h3 className="text-xs font-medium text-ink-muted">{t("systemStatistics.largestItems")} {label}</h3>
        {largest.length === 0 && <p className="text-xs text-ink-muted">{t("systemStatistics.noData")}</p>}
        <ul className="flex flex-col gap-1">
          {largest.slice(0, 6).map((row) => (
            <li key={row.series_id} className="flex items-center gap-2 text-xs">
              <Link to="/library/$categoryId/works/$workId" params={{ categoryId: String(id), workId: String(row.series_id) }} className="min-w-0 flex-1 truncate hover:underline">
                {row.title}
              </Link>
              <span className="shrink-0 tabular-nums text-ink-muted">{formatBytes(row.bytes ?? 0)}</span>
            </li>
          ))}
        </ul>
      </div>
      <div className="flex flex-col gap-1">
        <h3 className="text-xs font-medium text-ink-muted">{t("systemStatistics.sizeAgainstTarget")} {label}</h3>
        {size.data?.note && <p className="text-xs text-ink-muted">{size.data.note}</p>}
        {judged > 0 && (
          <ul className="flex flex-col gap-1">
            {bins.map((bin) => (
              <li key={bin.key} className="flex items-center gap-2 text-xs">
                <span className="w-20 shrink-0 text-ink-muted">{BIN_LABELS[bin.key]}</span>
                <span className="relative h-2 min-w-8 flex-1 overflow-hidden rounded-full bg-canvas">
                  <span className="absolute inset-y-0 left-0 rounded-full bg-accent" style={{ width: `${Math.round((bin.count / judged) * 100)}%` }} />
                </span>
                <span className="w-10 shrink-0 text-right tabular-nums">{bin.count}</span>
              </li>
            ))}
          </ul>
        )}
        {judged === 0 && !size.data?.note && <p className="text-xs text-ink-muted">{t("systemStatistics.noData")}</p>}
      </div>
    </div>
  );
}
