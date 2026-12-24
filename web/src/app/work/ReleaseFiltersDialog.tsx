import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus, Trash2 } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { ReadFailed } from "@/ui/Failed";
import { Dialog } from "@/ui/Dialog";

type Rule = components["schemas"]["ReleaseFilter"];

const KINDS: Rule["kind"][] = ["must_contain", "must_not_contain", "prefer", "group_allow", "group_deny"];

/** What the rules are kept on: one work, or a person, organisation or tag whose works inherit them. */
export type FilterOwner = { kind: "work" | "person" | "organisation" | "tag"; id: number };

const PATHS = { work: "/works/{id}/release-filters", person: "/people/{id}/release-filters", organisation: "/organisations/{id}/release-filters", tag: "/tags/{id}/release-filters" } as const;
const HELP = { work: "releaseFilters.help", person: "releaseFilters.helpFollowed", organisation: "releaseFilters.helpFollowed", tag: "releaseFilters.helpTag" } as const;

/** Sonarr's release profiles and Medusa's per-show require and ignore words, kept on the work or on who it comes from. */
export function ReleaseFiltersDialog({ owner, title, onClose }: { owner: FilterOwner; title?: string; onClose: () => void }) {
  const queryClient = useQueryClient();
  const key = ["release-filters", owner.kind, owner.id];
  const stored = useQuery({
    queryKey: key,
    queryFn: async () => {
      const { data, error } = await api.GET(PATHS[owner.kind], { params: { path: { id: owner.id } } });
      if (error) throw error;
      return data ?? [];
    },
  });
  const [edited, setEdited] = useState<Rule[]>();
  const rules = edited ?? stored.data ?? [];
  const change = (index: number, patch: Partial<Rule>) => setEdited(rules.map((rule, at) => (at === index ? { ...rule, ...patch } : rule)));
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      const body = rules.filter((rule) => rule.value.trim() !== "");
      return ok(api.PUT(PATHS[owner.kind], { params: { path: { id: owner.id } }, body }));
    },
    onSuccess: (saved) => {
      setEdited(undefined);
      queryClient.setQueryData(key, saved);
    },
  });
  return (
    <Dialog title={t("releaseFilters.title")} description={title} width="wide" onClose={onClose}>
      <div className="flex flex-col gap-3 text-sm">
        <p className="text-xs text-ink-muted">{t(HELP[owner.kind])}</p>
        {stored.isError && <ReadFailed error={stored.error} />}
        {rules.length === 0 && stored.isSuccess && <p className="text-ink-muted">{t("releaseFilters.none")}</p>}
        {rules.map((rule, index) => (
          <div key={index} className="flex flex-wrap items-center gap-2">
            <select
              aria-label={t("releaseFilters.kind")}
              className="rounded-md border border-border-subtle bg-canvas px-2 py-1.5 text-sm text-ink"
              value={rule.kind}
              onChange={(event) => change(index, { kind: event.target.value as Rule["kind"] })}
            >
              {KINDS.map((kind) => (
                <option key={kind} value={kind}>
                  {t(`releaseFilters.kind.${kind}`)}
                </option>
              ))}
            </select>
            <input
              aria-label={t("releaseFilters.value")}
              className="min-w-40 flex-1 rounded-md border border-border-subtle bg-canvas px-2 py-1.5 text-sm text-ink"
              value={rule.value}
              onChange={(event) => change(index, { value: event.target.value })}
            />
            {rule.kind === "prefer" && (
              <input
                aria-label={t("releaseFilters.score")}
                type="number"
                className="w-20 rounded-md border border-border-subtle bg-canvas px-2 py-1.5 text-sm text-ink"
                value={rule.score ?? 0}
                onChange={(event) => change(index, { score: Number(event.target.value) })}
              />
            )}
            {owner.kind === "work" && (
              <input
                aria-label={t("releaseFilters.season")}
                placeholder={t("releaseFilters.seasonHint")}
                className="w-24 rounded-md border border-border-subtle bg-canvas px-2 py-1.5 text-sm text-ink"
                value={rule.season_prefix ?? ""}
                onChange={(event) => change(index, { season_prefix: event.target.value })}
              />
            )}
            <label className="flex items-center gap-1 text-xs text-ink-muted">
              <input type="checkbox" checked={rule.is_regex ?? false} onChange={(event) => change(index, { is_regex: event.target.checked })} />
              {t("releaseFilters.pattern")}
            </label>
            <button
              type="button"
              aria-label={t("releaseFilters.remove")}
              className="rounded-md p-1 text-ink-muted hover:text-danger"
              onClick={() => setEdited(rules.filter((_, at) => at !== index))}
            >
              <Trash2 aria-hidden className="size-4" />
            </button>
          </div>
        ))}
        {save.isError && <p className="text-danger">{(save.error as { detail?: string }).detail ?? t("releaseFilters.failed")}</p>}
        {save.isSuccess && edited === undefined && <p className="text-ok">{t("releaseFilters.saved")}</p>}
        <div className="flex gap-2">
          {/* Saving replaces every stored rule, so none is added before they are read. */}
          <Button disabled={!stored.data} icon={<Plus aria-hidden className="size-4" />} onClick={() => setEdited([...rules, { kind: "must_not_contain", value: "", is_regex: false }])}>
            {t("releaseFilters.add")}
          </Button>
          <Button variant="primary" busy={save.isPending} disabled={edited === undefined} onClick={() => save.mutate()}>
            {t("releaseFilters.save")}
          </Button>
        </div>
      </div>
    </Dialog>
  );
}
