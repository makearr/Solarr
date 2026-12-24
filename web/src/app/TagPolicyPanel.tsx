import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";

import { t } from "@/lib/i18n";
import { useMediaTypes } from "@/lib/useMediaTypes";
import { Button } from "@/ui/Button";

import { ReleaseFiltersDialog } from "./work/ReleaseFiltersDialog";
import { Failed } from "@/ui/Failed";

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
  const profiles = useQuery({ queryKey: ["qualityProfiles"], queryFn: () => ok(api.GET("/qualityprofiles")) });
  const mediaTypes = useMediaTypes();
  const webhooks = useQuery({ queryKey: ["webhooks"], queryFn: () => ok(api.GET("/webhooks")) });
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
      {policy && mediaTypes.filter((type) => profiles.data?.some((profile) => profile.media_type === type.key)).map((type) => {
        const ofType = profiles.data!.filter((profile) => profile.media_type === type.key);
        const chosen = ofType.find((profile) => policy.quality_profile_ids.includes(profile.id));
        const others = policy.quality_profile_ids.filter((id) => !ofType.some((profile) => profile.id === id));
        return (
          <label key={type.key} className="flex items-center gap-2 text-sm">
            <span className="w-52 text-xs text-ink-muted">{t("tags.profileFor", { type: type.label })}</span>
            <select
              className="rounded-md border border-border-subtle bg-canvas px-2 py-1 text-sm"
              value={chosen?.id ?? 0}
              disabled={save.isPending}
              onChange={(event) => save.mutate({ ...policy, quality_profile_ids: Number(event.target.value) ? [...others, Number(event.target.value)] : others })}
            >
              <option value={0}>{t("tags.profileOfLibrary")}</option>
              {ofType.map((profile) => (
                <option key={profile.id} value={profile.id}>{profile.name}</option>
              ))}
            </select>
          </label>
        );
      })}
      {policy && (webhooks.data?.length ?? 0) > 0 && (
        <fieldset className="flex flex-col gap-1 text-sm">
          <legend className="text-xs text-ink-muted">{t("tags.webhooksOnly")}</legend>
          {webhooks.data!.map((webhook) => (
            <label key={webhook.id} className="flex items-center gap-2">
              <input
                type="checkbox"
                checked={policy.webhook_ids.includes(webhook.id)}
                disabled={save.isPending}
                onChange={() => save.mutate({ ...policy, webhook_ids: toggle(policy.webhook_ids, webhook.id) })}
              />
              {webhook.name}
            </label>
          ))}
        </fieldset>
      )}
      {stored.isError && <p className="text-xs text-danger">{t("tags.policyCouldNotBeRead")}</p>}
      {save.isError && <Failed error={save.error}>{t("common.saveFailed")}</Failed>}
      {filtering && <ReleaseFiltersDialog owner={{ kind: "tag", id: tag.id }} title={tag.name} onClose={() => setFiltering(false)} />}
    </section>
  );
}
