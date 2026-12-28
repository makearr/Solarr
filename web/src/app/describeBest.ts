import { t } from "@/lib/i18n";
import type { components } from "@/api/schema";

// The ranked candidates are best-first (model.RunChain, ADR-24); the manual
// queue only needs the strongest guess at a glance, not the full list --
// that depth belongs to the full item page (§21.3), not this row.
export function describeBest(file: components["schemas"]["UnidentifiedFile"]): string {
  const best = file.candidates[0];
  if (best === undefined) return t("unidentified.noMatchFound");
  const confidence = Math.round(best.confidence * 100);
  if (best.title) {
    const facts = [best.date && t("identify.dated", { date: best.date }), best.studio].filter(Boolean).join(", ");
    return `${best.title}${facts ? ` - ${facts}` : ""} (${confidence}%)`;
  }
  return `${best.provider ?? best.strategy} (${confidence}%)`;
}
