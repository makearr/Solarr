import { useState } from "react";
import { useWhenChanged } from "@/lib/useWhenChanged";
import { PageHeader } from "@/ui/PageHeader";
import { useParams } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { t, tOr, type MessageKey } from "@/lib/i18n";
import { choiceLabel, settingHelp, settingName } from "@/lib/settingWords";

import { api, ok } from "@/api/client";
import { useLibrary } from "@/lib/useLibrary";
import { useMediaType } from "@/lib/useMediaTypes";

import { useTier } from "@/lib/useTier";
import { Button } from "@/ui/Button";
import { inputStyle } from "@/ui/form";

import { Toggle } from "./LibraryNaming";
import { SaveBar, SettingRow } from "./SettingsCard";
import { cardsOf, changedValues, shownSettings, type Definition, type Values } from "./librarySettingsForm";
import { PageMessage } from "@/ui/Message";

/** The cards of the page in order; a card with nothing to show is left out. */
const CARDS: readonly (readonly [string, MessageKey])[] = [
  ["folders", "libraryFolders.folders"],
  ["file_management", "libraryFileManagement.fileManagement"],
  ["importing", "libraryFileManagement.importing"],
  ["media_server", "mediaServers.title"],
  ["permissions", "libraryFileManagement.permissions"],
];

/** Sonarr's Folders, File Management and Permissions sections for one library, drawn from the settings registry; the type's own choices are a card of their own. */
export function LibraryFileManagement() {
  const { categoryId } = useParams({ strict: false }) as { categoryId?: string };
  const id = categoryId ? Number(categoryId) : undefined;
  const queryClient = useQueryClient();
  const tier = useTier();
  const info = useMediaType(useLibrary(categoryId ?? "")?.media_type);
  // The choices a type declares of its own are kept in the library's module options.
  const moduleSettings = (info?.file_settings ?? []).filter((entry) => ["date_type", "edition_satisfies_issues", "reader_files", "lyrics"].includes(entry.key) && (entry.options?.length ?? 0) > 0);
  const previewable = info?.previewable_settings ?? [];

  const settings = useQuery({
    queryKey: ["librarySettings", id],
    enabled: id !== undefined,
    queryFn: () => ok(api.GET("/libraries/{id}/settings", { params: { path: { id: id! } } })),
  });
  const files = useQuery({
    queryKey: ["libraryFileManagement", id],
    enabled: id !== undefined,
    queryFn: () => ok(api.GET("/categories/{id}/file-management", { params: { path: { id: id! } } })),
  });
  const definitions = (settings.data?.settings ?? []).filter((one) => one.section === "files");
  const saved: Values = Object.fromEntries(definitions.map((one) => [one.key, one.value]));
  const savedOptions = files.data?.module_options ?? {};
  const [draft, setDraft] = useState<Values>({});
  const [options, setOptions] = useState<Record<string, string>>({});
  useWhenChanged([settings.data], () => setDraft(saved));
  useWhenChanged([files.data], () => setOptions(savedOptions));

  const changed = changedValues(definitions, draft);
  const optionsDirty = JSON.stringify(options) !== JSON.stringify(savedOptions);

  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      if (Object.keys(changed).length > 0) {
        await ok(api.PATCH("/libraries/{id}/settings", { params: { path: { id: id! } }, body: { values: changed } }));
      }
      if (optionsDirty) {
        const current = await ok(api.GET("/categories/{id}/file-management", { params: { path: { id: id! } } }));
        const { error } = await api.PUT("/categories/{id}/file-management", { params: { path: { id: id! } }, body: { ...current, module_options: options } });
        if (error) throw new Error(error.detail ?? "refused");
      }
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: ["librarySettings", id] });
      void queryClient.invalidateQueries({ queryKey: ["libraryFileManagement", id] });
    },
  });

  if (id === undefined) return <PageMessage>{t("libraryFiles.noLibrary")}</PageMessage>;
  if (settings.isLoading || files.isLoading) return <PageMessage>{t("mediaServers.loading")}</PageMessage>;
  if (settings.error !== null || !settings.data || files.error !== null || !files.data) return <PageMessage>{t("libraryFileManagement.thisLibraryAposSFile")}</PageMessage>;

  const cards = cardsOf(shownSettings(definitions, draft, tier));
  const set = (key: string, value: unknown) => setDraft({ ...draft, [key]: value });

  return (
    <div className="mx-auto flex max-w-3xl flex-col gap-5 p-6">
      <header className="flex flex-col gap-1">
        <PageHeader title={t("pageTitle.fileManagement")} />
        <p className="text-sm leading-relaxed text-ink-muted">
          {t("libraryFileManagement.whatSolarrDoesWithThis")}
        </p>
      </header>

      {CARDS.filter(([card]) => card !== "permissions").map(([card, title]) => (
        <RegistryCard key={card} title={t(title)} definitions={cards.get(card)} draft={draft} set={set} />
      ))}

      {moduleSettings.length > 0 && (
        <section className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-surface p-4">
          <h2 className="text-sm font-medium">{t("libraryFiles.typeOptions")}</h2>
          {moduleSettings.map((entry) => {
            const value = options[entry.key] ?? entry.options?.[0] ?? "";
            return (
              <div key={entry.key} className="flex flex-col gap-1">
                <SettingRow label={tOr(`${entry.text}.name`, entry.key)} help={tOr(`${entry.text}.help`, "")}>
                  <select value={value} onChange={(event) => setOptions({ ...options, [entry.key]: event.target.value })} className={inputStyle}>
                    {(entry.options ?? []).map((option) => (
                      <option key={option} value={option}>
                        {tOr(`${entry.text}.option.${option}`, option)}
                      </option>
                    ))}
                  </select>
                </SettingRow>
                {previewable.includes(entry.key) && value !== (entry.options?.[0] ?? "") && <FilePreview categoryId={id} settingKey={entry.key} option={value} />}
              </div>
            );
          })}
        </section>
      )}

      <RegistryCard title={t("libraryFileManagement.permissions")} definitions={cards.get("permissions")} draft={draft} set={set} />

      <SaveBar
        dirty={Object.keys(changed).length > 0 || optionsDirty}
        busy={save.isPending}
        onSave={() => save.mutate()}
        onUndo={() => {
          setDraft(saved);
          setOptions(savedOptions);
        }}
        error={save.isError ? ((save.error as { detail?: string }).detail ?? save.error.message) : null}
      />
    </div>
  );
}

function RegistryCard({ title, definitions, draft, set }: { title: string; definitions: Definition[] | undefined; draft: Values; set: (key: string, value: unknown) => void }) {
  if (!definitions) return null;
  return (
    <section className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-surface p-4">
      <h2 className="text-sm font-medium">{title}</h2>
      {definitions.map((one) => (
        <RegistryControl key={one.key} definition={one} value={draft[one.key]} onChange={(value) => set(one.key, value)} />
      ))}
    </section>
  );
}

function RegistryControl({ definition, value, onChange }: { definition: Definition; value: unknown; onChange: (value: unknown) => void }) {
  if (definition.kind === "bool") return <Toggle label={settingName(definition)} help={settingHelp(definition)} checked={value === true} onChange={onChange} />;
  return (
    <SettingRow label={settingName(definition)} help={settingHelp(definition)}>
      {definition.choices ? (
        <select value={String(value ?? "")} onChange={(event) => onChange(event.target.value)} className={inputStyle}>
          {definition.choices.map((choice) => (
            <option key={choice} value={choice}>
              {choiceLabel(definition, choice)}
            </option>
          ))}
        </select>
      ) : definition.kind === "string_list" ? (
        <input
          aria-label={settingName(definition)}
          value={Array.isArray(value) ? value.join(",") : ""}
          onChange={(event) => onChange(event.target.value.split(","))}
          className={`${inputStyle} w-44 font-mono`}
        />
      ) : (
        <input aria-label={settingName(definition)} value={String(value ?? "")} onChange={(event) => onChange(event.target.value)} className={`${inputStyle} w-32 font-mono`} />
      )}
    </SettingRow>
  );
}

/** Counts, on request, the files a setting would write at the chosen option, before it is saved and switched on. */
function FilePreview({ categoryId, settingKey, option }: { categoryId: number; settingKey: string; option: string }) {
  const [asked, setAsked] = useState<string>();
  const preview = useQuery({
    queryKey: ["file-setting-preview", categoryId, settingKey, option],
    enabled: asked === option,
    staleTime: 0,
    queryFn: () => ok(api.GET("/categories/{id}/file-settings/{key}/preview", { params: { path: { id: categoryId, key: settingKey }, query: { option } } })),
  });
  return (
    <div className="flex items-center gap-3 text-xs text-ink-muted">
      <Button disabled={preview.isFetching} onClick={() => { setAsked(option); if (asked === option) void preview.refetch(); }}>
        {t("libraryFiles.preview")}
      </Button>
      {preview.isFetching && <span>{t("libraryFiles.previewing")}</span>}
      {asked === option && preview.data && !preview.isFetching && <span role="status">{t("libraryFiles.previewCount", { files: preview.data.files })}</span>}
      {asked === option && preview.isError && <span className="text-danger">{t("libraryFiles.previewFailed")}</span>}
    </div>
  );
}
