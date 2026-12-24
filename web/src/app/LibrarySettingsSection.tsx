import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { choiceLabel, settingHelp, settingName } from "@/lib/settingWords";
import { isTierVisible, useTier } from "@/lib/useTier";
import { useWhenChanged } from "@/lib/useWhenChanged";
import { inputStyle } from "@/ui/form";

import { SaveBar, SettingRow, Switch } from "./SettingsCard";

type Definition = components["schemas"]["LibrarySettingDefinition"];
type Values = Record<string, unknown>;

/** The per-library settings of one section, drawn from the registry: a switch, a choice, a number or a text per key,
 *  saved together. A key added to the registry shows up here with no web change. */
export function LibrarySettingsSection({ libraryId, section, title }: { libraryId: number; section: string; title: string }) {
  const queryClient = useQueryClient();
  const tier = useTier();
  const settings = useQuery({
    queryKey: ["librarySettings", libraryId],
    queryFn: () => ok(api.GET("/libraries/{id}/settings", { params: { path: { id: libraryId } } })),
  });
  const [draft, setDraft] = useState<Values>({});
  const definitions = (settings.data?.settings ?? []).filter((one) => one.section === section && isTierVisible(tier, one.tier));
  useWhenChanged([settings.data], () => setDraft(Object.fromEntries((settings.data?.settings ?? []).map((one) => [one.key, one.value]))));
  const changed = definitions.filter((one) => draft[one.key] !== one.value);

  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.PATCH("/libraries/{id}/settings", { params: { path: { id: libraryId } }, body: { values: Object.fromEntries(changed.map((one) => [one.key, draft[one.key]])) } })),
    onSuccess: (data) => {
      queryClient.setQueryData(["librarySettings", libraryId], data);
      void queryClient.invalidateQueries({ queryKey: ["category", Number(libraryId)] });
    },
  });

  if (definitions.length === 0) return null;
  return (
    <section className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-surface p-4">
      <h2 className="text-sm font-medium">{title}</h2>
      {definitions.map((one) => (
        <SettingRow key={one.key} label={settingName(one)} help={settingHelp(one)}>
          <Control definition={one} value={draft[one.key]} onChange={(value) => setDraft({ ...draft, [one.key]: value })} />
        </SettingRow>
      ))}
      <SaveBar
        dirty={changed.length > 0}
        busy={save.isPending}
        sticky={false}
        onSave={() => save.mutate()}
        onUndo={() => setDraft(Object.fromEntries((settings.data?.settings ?? []).map((one) => [one.key, one.value])))}
        error={save.isError ? ((save.error as { detail?: string }).detail ?? t("librarySettings.couldNotBeSaved")) : null}
      />
    </section>
  );
}

function Control({ definition, value, onChange }: { definition: Definition; value: unknown; onChange: (value: unknown) => void }) {
  if (definition.kind === "bool") return <Switch label={settingName(definition)} checked={value === true} onChange={onChange} />;
  if (definition.kind === "int") {
    return (
      <input
        type="number"
        aria-label={settingName(definition)}
        min={definition.min}
        max={definition.max}
        value={typeof value === "number" ? value : 0}
        onChange={(event) => onChange(Math.trunc(Number(event.target.value) || 0))}
        className={`${inputStyle} w-28`}
      />
    );
  }
  if (definition.choices && definition.choices.length > 0) {
    return (
      <select aria-label={settingName(definition)} value={String(value ?? "")} onChange={(event) => onChange(event.target.value)} className={inputStyle}>
        {definition.choices.map((choice) => (
          <option key={choice} value={choice}>
            {choiceLabel(definition, choice)}
          </option>
        ))}
      </select>
    );
  }
  return <input aria-label={settingName(definition)} value={String(value ?? "")} onChange={(event) => onChange(event.target.value)} className={`${inputStyle} w-64`} />;
}
