import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useWhenChanged } from "@/lib/useWhenChanged";
import { useParams } from "@tanstack/react-router";
import { useState } from "react";
import { t } from "@/lib/i18n";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { Button } from "@/ui/Button";
import { Failed } from "@/ui/Failed";

import { Card } from "./SettingsCard";

type LibraryRule = components["schemas"]["LibraryRule"];
type Field = components["schemas"]["RuleCondition"]["field"];

const FIELDS: readonly [Field, string, string][] = [
  ["genre", "Genre", "Science Fiction"],
  ["language", t("libraryRules.originalLanguage"), "ja"],
  ["country", t("libraryRules.fromCountry"), "JP"],
  ["anilist", t("libraryRules.knownToAnilist"), ""],
  ["keyword", t("libraryRules.namedWith"), t("libraryRules.keywordExample")],
  ["unmatched", t("libraryRules.noMetadataMatch"), ""],
];

const field = "rounded-md border border-border-subtle bg-canvas px-2 py-1 text-sm";

/** The rules a library suggests itself by when something new is added (ADR-56, plan 10-libraries L5): a work matching
 *  every condition of any rule is suggested here, the rule matching most winning among libraries. */
export function LibraryRules() {
  const { categoryId } = useParams({ strict: false }) as { categoryId: string };
  const id = Number(categoryId);
  const queryClient = useQueryClient();
  const rules = useQuery({ queryKey: ["library-rules", id], queryFn: () => ok(api.GET("/categories/{id}/rules", { params: { path: { id } } })) });
  const [draft, setDraft] = useState<LibraryRule[]>();
  useWhenChanged([rules.data], () => {
    if (rules.data) setDraft(rules.data.rules);
  });
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (next: LibraryRule[] | null) => ok(api.PUT("/categories/{id}/rules", { params: { path: { id } }, body: { rules: next } })),
    onSuccess: (data) => {
      queryClient.setQueryData(["library-rules", id], data);
      setDraft(data.rules);
    },
  });
  if (rules.isError) return <Failed error={rules.error} className="p-6 text-sm text-danger">{t("libraryRules.readFailed")}</Failed>;
  if (!rules.data || !draft) return <p className="p-6 text-sm text-ink-muted">{t("mediaServers.loading")}</p>;
  const setRule = (index: number, rule: LibraryRule) => setDraft(draft.map((entry, at) => (at === index ? rule : entry)));

  return (
    <div className="mx-auto flex max-w-3xl flex-col gap-4 p-4">
      <Card
        title={t("libraryRules.suggestedFor")}
        help={t("libraryRules.whenYouAddSomething")}
      >
        <p className="text-xs text-ink-muted">
          {rules.data.own ? t("libraryRules.thisLibrarySOwnRules") : rules.data.rules.length > 0 ? t("libraryRules.kindRules") : t("libraryRules.noRulesNothingIsSuggested")}
        </p>
        <ul className="flex flex-col gap-2">
          {draft.map((rule, index) => (
            <li key={index} className="flex flex-col gap-1 rounded-md border border-border-subtle p-2">
              {rule.conditions.map((condition, at) => (
                <div key={at} className="flex flex-wrap items-center gap-2">
                  <span className="w-8 text-xs text-ink-muted">{at === 0 ? t("libraryRules.if") : t("libraryRules.and")}</span>
                  <select
                    aria-label={t("libraryRules.fact")}
                    value={condition.field}
                    onChange={(event) =>
                      setRule(index, { conditions: rule.conditions.map((entry, i) => (i === at ? { field: event.target.value as Field, value: entry.value } : entry)) })
                    }
                    className={field}
                  >
                    {FIELDS.map(([key, label]) => (
                      <option key={key} value={key}>
                        {label}
                      </option>
                    ))}
                  </select>
                  {condition.field !== "anilist" && condition.field !== "unmatched" && (
                    <input
                      aria-label={t("libraryRules.value")}
                      value={condition.value ?? ""}
                      placeholder={FIELDS.find(([key]) => key === condition.field)?.[2]}
                      onChange={(event) =>
                        setRule(index, { conditions: rule.conditions.map((entry, i) => (i === at ? { ...entry, value: event.target.value } : entry)) })
                      }
                      className={field}
                    />
                  )}
                  <button
                    type="button"
                    aria-label={t("libraryRules.removeThisCondition")}
                    onClick={() => {
                      const conditions = rule.conditions.filter((_, i) => i !== at);
                      setDraft(conditions.length === 0 ? draft.filter((_, i) => i !== index) : draft.map((entry, i) => (i === index ? { conditions } : entry)))
                    }}
                    className="text-xs text-ink-muted hover:text-danger"
                  >
                    ×
                  </button>
                </div>
              ))}
              <button
                type="button"
                onClick={() => setRule(index, { conditions: [...rule.conditions, { field: "genre", value: "" }] })}
                className="self-start text-xs text-ink-muted hover:text-ink"
              >
                {t("libraryRules.and2")}
              </button>
            </li>
          ))}
        </ul>
        <div className="flex flex-wrap gap-2">
          <Button onClick={() => setDraft([...draft, { conditions: [{ field: "genre", value: "" }] }])}>{t("libraryRules.addARule")}</Button>
          <Button variant="primary" busy={save.isPending} onClick={() => save.mutate(draft)}>
            {t("mediaServers.save")}
          </Button>
          {rules.data.own && rules.data.kind_rules.length > 0 && (
            <Button variant="ghost" onClick={() => save.mutate(null)}>
              {t("libraryRules.backToItsKind")}
            </Button>
          )}
        </div>
        {save.isError && <p className="text-xs text-danger">{(save.error as { detail?: string }).detail ?? t("releaseFilters.failed")}</p>}
      </Card>
    </div>
  );
}
