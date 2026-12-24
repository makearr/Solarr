import { useQuery } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, tOr } from "@/lib/i18n";

export type Cause = components["schemas"]["WantedCauses"]["items"][number]["cause"];

/** How a rule that refused releases reads. */
export function ruleLabel(rule: string): string {
  return tOr(`rule.${rule}`, rule.replace(/[_-]/g, " "));
}

/** The counts per cause, refused ones added up over their rules, with the rule that refused most. */
export function causeTotals(items: components["schemas"]["WantedCauses"]["items"]): { cause: Cause; works: number; refusal?: string }[] {
  const totals = new Map<Cause, { cause: Cause; works: number; refusal?: string }>();
  // The server sends the largest first, so the first rule seen is the top one.
  for (const item of items) {
    const held = totals.get(item.cause);
    if (held) held.works += item.works;
    else totals.set(item.cause, { cause: item.cause, works: item.works, refusal: item.refusal });
  }
  return [...totals.values()].sort((a, b) => b.works - a.works);
}

export function useWantedCauses(categoryId: string | undefined) {
  return useQuery({
    queryKey: ["wanted", "causes", categoryId ?? "all"],
    queryFn: () => ok(api.GET("/wanted/causes", { params: { query: { category_id: categoryId ? Number(categoryId) : undefined } } })),
  });
}

/** Why the wanted works are missing, as filters. */
export function WantedCauses({ categoryId, selected, onSelect }: { categoryId?: string; selected?: Cause; onSelect: (cause: Cause | undefined) => void }) {
  const causes = useWantedCauses(categoryId);
  const totals = causeTotals(causes.data?.items ?? []);
  if (totals.length === 0 && !selected) return null;
  const chip = (active: boolean) =>
    `rounded-full border px-2 py-0.5 text-xs ${active ? "border-accent bg-accent text-accent-ink" : "border-border-subtle text-ink-muted hover:text-ink"}`;
  return (
    <div className="flex flex-wrap gap-1 px-4 py-2" role="group" aria-label={t("wantedCauses.label")}>
      <button type="button" aria-pressed={!selected} onClick={() => onSelect(undefined)} className={chip(!selected)}>
        {t("wantedCauses.all")}
      </button>
      {totals.map((total) => (
        <button key={total.cause} type="button" aria-pressed={selected === total.cause} onClick={() => onSelect(total.cause)} className={chip(selected === total.cause)}>
          {t(`wantedCauses.cause.${total.cause}`)}
          {total.refusal ? ` (${t("wantedCauses.mostly", { rule: ruleLabel(total.refusal) })})` : ""}
          <span className="ml-1 tabular-nums">{total.works.toLocaleString()}</span>
        </button>
      ))}
    </div>
  );
}
