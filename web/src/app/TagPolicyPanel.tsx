import { useState } from "react";

import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";

import { ReleaseFiltersDialog } from "./work/ReleaseFiltersDialog";

/** What carrying a tag does to an item: the policies an administrator puts on it. */
export function TagPolicyPanel({ tag }: { tag: { id: number; name: string } }) {
  const [filtering, setFiltering] = useState(false);
  return (
    <section className="flex max-w-3xl flex-col items-start gap-2" aria-label={t("tags.policies", { name: tag.name })}>
      <h3 className="text-sm font-medium">{t("tags.policies", { name: tag.name })}</h3>
      <Button onClick={() => setFiltering(true)}>{t("releaseFilters.open")}</Button>
      {filtering && <ReleaseFiltersDialog owner={{ kind: "tag", id: tag.id }} title={tag.name} onClose={() => setFiltering(false)} />}
    </section>
  );
}
