import { useQuery } from "@tanstack/react-query";
import { t } from "@/lib/i18n";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { DataTable, type DataColumn } from "@/ui/DataTable";
import { ReadFailed } from "@/ui/Failed";

type Decision = components["schemas"]["ImportDecisionRecord"];
type Side = components["schemas"]["ReplacementSide"];

type SideRow = { dimension: string; arrived: string; incumbent: string };

const SIDES: readonly DataColumn<SideRow>[] = [
  { key: "dimension", header: t("player.quality"), render: (row) => <span className="text-ink-muted">{row.dimension}</span> },
  { key: "arrived", header: t("replacementHistory.arrived"), render: (row) => row.arrived },
  { key: "incumbent", header: t("replacementHistory.owned"), render: (row) => row.incumbent },
];

/** Pain point 18: each time a download and an owned file contested a part, the two side by side and the tier that decided. */
export function ReplacementHistory({ workId, emptyText }: { workId: number; emptyText?: string }) {
  const decisions = useQuery({
    queryKey: ["work", workId, "import-decisions"],
    queryFn: () => ok(api.GET("/works/{id}/import-decisions", { params: { path: { id: workId } } })),
  });
  if (decisions.isError) return <ReadFailed error={decisions.error} />;
  if (!decisions.data) return null;
  if (decisions.data.length === 0) return emptyText ? <p className="text-sm text-ink-muted">{emptyText}</p> : null;
  return (
    // Asked for by a "Why" button (which gives emptyText), the comparisons are already open.
    <details className="text-xs" open={emptyText !== undefined}>
      <summary className="cursor-pointer text-ink-muted hover:text-ink">{t("replacementHistory.whyFilesWereReplacedOr", { data: decisions.data.length })}</summary>
      <ul className="mt-2 flex flex-col gap-2">
        {decisions.data.map((decision) => (
          <li key={decision.id} className="rounded-lg border border-border-subtle bg-surface p-3">
            <p className="mb-1">
              <span className={decision.outcome === "IMPORT" ? "text-ok" : "text-warn"}>{headline(decision)}</span>{" "}
              <span className="text-ink-muted">{new Date(decision.decided_at).toLocaleString()}</span>
            </p>
            <DataTable
              name="replacement-history"
              columns={SIDES}
              rows={[
                ...rows(decision.arrived, decision.incumbent),
                { dimension: "score", arrived: decision.arrived.score.toFixed(1), incumbent: decision.incumbent.score.toFixed(1) },
              ]}
              rowKey={(row) => row.dimension}
              rowClassName={(row) => (row.dimension === decision.decided_by ? "font-medium" : "")}
            />
          </li>
        ))}
      </ul>
    </details>
  );
}

/** One sentence: the outcome and what decided it; a tie on every tier keeps the owned file. */
export function headline(decision: Pick<Decision, "outcome" | "decided_by">): string {
  const by = decision.decided_by === "score" ? t("replacementHistory.byScore") : t("replacementHistory.byDimension", { dimension: decision.decided_by });
  return decision.outcome === "IMPORT" ? t("replacementHistory.theDownloadReplacedTheOwnedFile", { by }) : t("replacementHistory.theOwnedFileWasKeptA", { by });
}

/** The two files' tiers aligned by dimension, in the profile's order. */
export function rows(arrived: Side, incumbent: Side): { dimension: string; arrived: string; incumbent: string }[] {
  const label = (side: Side, dimension: string) => side.tiers.find((tier) => tier.dimension === dimension)?.label ?? "–";
  return arrived.tiers.map((tier) => ({ dimension: tier.dimension, arrived: tier.label, incumbent: label(incumbent, tier.dimension) }));
}
