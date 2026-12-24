import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";

import { api, ok } from "@/api/client";
import { t } from "@/lib/i18n";
import { settingHelp, settingName } from "@/lib/settingWords";
import { isTierVisible, useTier } from "@/lib/useTier";
import { useWhenChanged } from "@/lib/useWhenChanged";

import { LibrarySettingControl } from "./LibrarySettingControl";
import { changedValues, type Values } from "./librarySettingsForm";
import { SaveBar, SettingRow } from "./SettingsCard";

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
  const changed = changedValues(definitions, draft);

  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.PATCH("/libraries/{id}/settings", { params: { path: { id: libraryId } }, body: { values: changed } })),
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
          <LibrarySettingControl definition={one} value={draft[one.key]} onChange={(value) => setDraft({ ...draft, [one.key]: value })} />
        </SettingRow>
      ))}
      <SaveBar
        dirty={Object.keys(changed).length > 0}
        busy={save.isPending}
        sticky={false}
        onSave={() => save.mutate()}
        onUndo={() => setDraft(Object.fromEntries((settings.data?.settings ?? []).map((one) => [one.key, one.value])))}
        error={save.isError ? ((save.error as { detail?: string }).detail ?? t("librarySettings.couldNotBeSaved")) : null}
      />
    </section>
  );
}
