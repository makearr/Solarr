import { Link } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { useCategories, useLibraryTree } from "@/lib/resources";
import { ReadFailed } from "@/ui/Failed";
import { formatBytes } from "@/lib/format";


type Bin = components["schemas"]["TargetSizeBin"]["key"];

const SIZE_BUCKETS: { key: string; label: string }[] = [
  { key: "under_10_mb", label: t("systemLibraryFigures.under10Mb") },
  { key: "10_to_100_mb", label: t("systemLibraryFigures.10100Mb") },
  { key: "100_mb_to_1_gb", label: t("systemLibraryFigures.100Mb1Gb") },
  { key: "1_to_5_gb", label: t("systemLibraryFigures.15Gb") },
  { key: "over_5_gb", label: t("systemLibraryFigures.over5Gb") },
];

const BIN_LABELS: Record<Bin, string> = {
  under_50: t("systemLibraryFigures.under50"),
  "50_to_80": "50-80%",
  "80_to_120": "80-120%",
  "120_to_200": "120-200%",
  over_200: t("systemLibraryFigures.over200"),
};

/** Per library: what is wanted and present, the items taking most space, and how file sizes sit against the target size. */
export function SystemLibraryFigures() {
  const tree = useLibraryTree();
  const categories = useCategories();
  const worksOf = (id: number) => categories.data?.find((category) => category.id === id)?.works ?? 0;
  return (
    <div className="flex flex-col gap-4">
      {(tree.data ?? []).map((library) => {
        const members = [library, ...(library.members ?? [])];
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
  const statistics = useQuery({ queryKey: ["statistics", String(id)], queryFn: () => ok(api.GET("/categories/{id}/statistics", { params: { path: { id } } })) });
  const size = useQuery({ queryKey: ["target-size", String(id)], queryFn: () => ok(api.GET("/categories/{id}/target-size", { params: { path: { id } } })) });
  const largest = statistics.data?.series_by_size ?? [];
  const bins = size.data?.size_distribution ?? [];
  const judged = bins.reduce((sum, bin) => sum + bin.count, 0);
  if (statistics.isError && !statistics.data) return <ReadFailed error={statistics.error} />;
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
        <h3 className="text-xs font-medium text-ink-muted">{(judged > 0 ? t("systemStatistics.sizeAgainstTarget") : t("systemStatistics.fileSizes")) + " " + label}</h3>
        {judged === 0 && <PlainSizes files={statistics.data?.files_by_size ?? []} />}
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
      </div>
    </div>
  );
}

/** Where a library has no bitrate target to compare against: how many of its files fall in each size range. */
function PlainSizes({ files }: { files: components["schemas"]["StatisticsFiles"][] }) {
  const total = files.reduce((sum, row) => sum + row.files, 0);
  if (total === 0) return <p className="text-xs text-ink-muted">{t("systemStatistics.noData")}</p>;
  return (
    <ul className="flex flex-col gap-1">
      {SIZE_BUCKETS.map((bucket) => {
        const row = files.find((candidate) => candidate.key === bucket.key);
        const count = row?.files ?? 0;
        return (
          <li key={bucket.key} className="flex items-center gap-2 text-xs">
            <span className="w-24 shrink-0 text-ink-muted">{bucket.label}</span>
            <span className="relative h-2 min-w-8 flex-1 overflow-hidden rounded-full bg-canvas">
              <span className="absolute inset-y-0 left-0 rounded-full bg-accent" style={{ width: `${Math.round((count / total) * 100)}%` }} />
            </span>
            <span className="w-24 shrink-0 text-right tabular-nums">{count} · {formatBytes(row?.bytes ?? 0)}</span>
          </li>
        );
      })}
    </ul>
  );
}
