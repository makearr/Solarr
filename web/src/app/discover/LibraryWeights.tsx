import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";

import { MAX_WEIGHT } from "./pageRows";

/** How often each library's titles come up on the page of all libraries. */
export function LibraryWeights({ libraries, weights, onChange }: {
  libraries: components["schemas"]["DiscoverLibrary"][];
  weights: Readonly<Record<string, number>>;
  onChange: (weights: Record<string, number>) => void;
}) {
  return (
    <fieldset className="flex flex-wrap items-center gap-3 rounded-[14px] border border-dashed border-accent p-3 text-sm">
      <legend className="px-1 text-xs text-ink-muted">{t("discover.weights")}</legend>
      {libraries.map((library) => (
        <label key={library.category_id} className="flex items-center gap-1">
          {library.name}
          <select
            value={weights[library.category_id] ?? 1}
            onChange={(event) => onChange({ ...weights, [library.category_id]: Number(event.target.value) })}
            className="rounded-md border border-border-subtle bg-surface px-2 py-1"
          >
            {Array.from({ length: MAX_WEIGHT + 1 }, (_, turns) => (
              <option key={turns} value={turns}>{turns === 0 ? t("discover.weightNone") : t("discover.weightTimes", { count: turns })}</option>
            ))}
          </select>
        </label>
      ))}
      <p className="w-full text-xs text-ink-muted">{t("discover.weightsHelp")}</p>
    </fieldset>
  );
}
