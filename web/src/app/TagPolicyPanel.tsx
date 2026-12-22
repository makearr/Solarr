import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";

import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";

import { ReleaseFiltersDialog } from "./work/ReleaseFiltersDialog";

type Policy = components["schemas"]["TagPolicy"];

/** What carrying a tag does to an item: the policies an administrator puts on it. */
export function TagPolicyPanel({ tag }: { tag: { id: number; name: string } }) {
  const [filtering, setFiltering] = useState(false);
  const queryClient = useQueryClient();
  const key = ["tag-policy", tag.id];
  const stored = useQuery({ queryKey: key, queryFn: () => ok(api.GET("/tags/{id}/policy", { params: { path: { id: tag.id } } })) });
  const indexers = useQuery({ queryKey: ["indexers"], queryFn: () => ok(api.GET("/indexers")) });
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (body: Policy) => ok(api.PUT("/tags/{id}/policy", { params: { path: { id: tag.id } }, body })),
    onSuccess: (saved) => queryClient.setQueryData(key, saved),
  });
  const policy = stored.data;
  const toggle = (ids: number[], id: number) => (ids.includes(id) ? ids.filter((other) => other !== id) : [...ids, id]);
  return (
    <section className="flex max-w-3xl flex-col items-start gap-2" aria-label={t("tags.policies", { name: tag.name })}>
      <h3 className="text-sm font-medium">{t("tags.policies", { name: tag.name })}</h3>
      <Button onClick={() => setFiltering(true)}>{t("releaseFilters.open")}</Button>
      {policy && (indexers.data?.length ?? 0) > 0 && (
        <fieldset className="flex flex-col gap-1 text-sm">
          <legend className="text-xs text-ink-muted">{t("tags.indexersOnly")}</legend>
          {indexers.data!.map((indexer) => (
            <label key={indexer.id} className="flex items-center gap-2">
              <input
                type="checkbox"
                checked={policy.indexer_ids.includes(indexer.id)}
                disabled={save.isPending}
                onChange={() => save.mutate({ ...policy, indexer_ids: toggle(policy.indexer_ids, indexer.id) })}
              />
              {indexer.name}
            </label>
          ))}
        </fieldset>
      )}
      {stored.isError && <p className="text-xs text-danger">{t("tags.policyCouldNotBeRead")}</p>}
      {save.isError && <p className="text-xs text-danger">{t("common.saveFailed")}</p>}
      {filtering && <ReleaseFiltersDialog owner={{ kind: "tag", id: tag.id }} title={tag.name} onClose={() => setFiltering(false)} />}
    </section>
  );
}
