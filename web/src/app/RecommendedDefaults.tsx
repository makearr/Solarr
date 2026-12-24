import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import { t, tOr } from "@/lib/i18n";
import type { Recommendation } from "@/lib/recommendedDefaults";
import { Button } from "@/ui/Button";

/** The one-time preset of a library: every switch it would set, listed, ticked or not, before anything is saved. */
export function RecommendedDefaults({ categoryId, pending }: { categoryId: number; pending: readonly Recommendation[] }) {
  const queryClient = useQueryClient();
  const [choice, setChoice] = useState<Record<string, boolean>>({});
  const ticked = (one: Recommendation) => choice[one.key] ?? one.ticked;
  const apply = useMutation({
    mutationFn: async () => {
      const chosen = pending.filter(ticked);
      const values = Object.fromEntries(chosen.filter((one) => one.key !== "lyrics").map((one) => [one.key, one.value]));
      const path = { id: categoryId };
      if (Object.keys(values).length > 0) await ok(api.PATCH("/libraries/{id}/settings", { params: { path }, body: { values } }));
      if (chosen.some((one) => one.key === "lyrics")) {
        const current = await ok(api.GET("/categories/{id}/file-management", { params: { path } }));
        await ok(api.PUT("/categories/{id}/file-management", { params: { path }, body: { ...current, module_options: { ...current.module_options, lyrics: "on" } } }));
      }
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ["librarySettings", categoryId] });
      void queryClient.invalidateQueries({ queryKey: ["libraryFileManagement", categoryId] });
    },
  });
  if (pending.length === 0) return null;
  return (
    <section className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-surface p-4">
      <h2 className="text-sm font-medium">{t("recommendedDefaults.title")}</h2>
      <p className="text-xs text-ink-muted">{t("recommendedDefaults.help")}</p>
      <ul className="flex flex-col gap-2">
        {pending.map((one) => (
          <li key={one.key}>
            <label className="flex items-start gap-2 text-sm">
              <input type="checkbox" className="mt-1" checked={ticked(one)} onChange={(event) => setChoice({ ...choice, [one.key]: event.target.checked })} />
              <span className="flex flex-col">
                <span>{tOr(`recommendedDefaults.${one.key}.name`, tOr(`librarySetting.${one.key}.name`, one.key))}</span>
                <span className="text-xs text-ink-muted">{tOr(`recommendedDefaults.${one.key}.help`, tOr(`librarySetting.${one.key}.help`, ""))}</span>
              </span>
            </label>
          </li>
        ))}
      </ul>
      <Button onClick={() => apply.mutate()} disabled={apply.isPending || !pending.some(ticked)} className="self-start">
        {t("recommendedDefaults.apply")}
      </Button>
    </section>
  );
}
