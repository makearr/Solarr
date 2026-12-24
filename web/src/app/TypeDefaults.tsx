import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp } from "lucide-react";
import { t } from "@/lib/i18n";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { moveItem } from "@/lib/typeDefaults";
import { mediaTypeName } from "@/lib/mediaTypeIcon";
import { Button } from "@/ui/Button";
import { Chip } from "@/ui/Chip";
import { ReadFailed } from "@/ui/Failed";
import { ProviderOffChip } from "@/ui/ProviderOffChip";
import { inputStyle, labelStyle } from "@/ui/form";

import { Card } from "./SettingsCard";

type TypeDefaults = components["schemas"]["LibraryTypeDefaults"];
type TypeDefaultsWrite = components["schemas"]["LibraryTypeDefaultsWrite"];

const KEY = ["libraryTypeDefaults"];

/** What each media type's libraries start with until they set their own. */
export const useLibraryTypeDefaults = () =>
  useQuery({ queryKey: KEY, queryFn: async () => (await ok(api.GET("/library-type-defaults"))).types });

function useSaveTypeDefaults(mediaType: string) {
  const queryClient = useQueryClient();
  return useMutation({
    meta: { handlesErrors: true },
    mutationFn: (change: TypeDefaultsWrite) =>
      ok(api.PUT("/library-type-defaults/{mediaType}", { params: { path: { mediaType } }, body: change })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: KEY });
      // Every library of the type may follow the change: their pages read these.
      void queryClient.invalidateQueries({ queryKey: ["libraryMetadataSources"] });
      void queryClient.invalidateQueries({ queryKey: ["libraryQuality"] });
      void queryClient.invalidateQueries({ queryKey: ["category"] });
    },
  });
}

/** The providers a library of one type asks, in order: on or off and the order, which a library's own list overrides. */
export function MetadataTypeTab({ entry }: { entry: TypeDefaults }) {
  const save = useSaveTypeDefaults(entry.media_type);
  const name = mediaTypeName(entry.media_type);
  const sources = entry.metadata_sources;
  const info = (key: string) => entry.metadata_available.find((provider) => provider.key === key);
  // A local server is offered per library (its connection maps libraries), never as a type default.
  const unused = entry.metadata_available.filter((provider) => !provider.provisional && !sources.includes(provider.key));
  const set = (next: string[]) => save.mutate({ metadata_sources: next });
  return (
    <section className="flex flex-col gap-3">
      <p className="max-w-2xl text-sm text-ink-muted">
        {t("typeDefaults.intro", { name: name })}
      </p>
      <div className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-3">
        <div className="flex items-center gap-2">
          <h2 className="text-sm font-semibold">{t("typeDefaults.orderForTolowercaseLibraries", { toLowerCase: name })}</h2>
          <Chip>{entry.metadata_custom ? t("typeDefaults.changedHere") : t("typeDefaults.theShippedOrder")}</Chip>
          {entry.metadata_custom && (
            <Button className="ml-auto" busy={save.isPending} onClick={() => set([])}>
              {t("typeDefaults.useTheShippedOrder")}
            </Button>
          )}
        </div>
        <ol className="flex flex-col divide-y divide-border-subtle text-sm">
          {sources.map((key, index) => (
            <li key={key} className="flex flex-wrap items-center gap-2 py-2">
              <span className="w-5 text-right tabular-nums text-ink-muted">{index + 1}.</span>
              <span className="font-medium">{info(key)?.label ?? key}</span>
              {!info(key)?.enabled && <ProviderOffChip />}
              <span className="min-w-0 flex-1 text-xs text-ink-muted">{info(key)?.carries.join(", ")}</span>
              <Button variant="icon" aria-label={t("typeDefaults.moveUp", { label: info(key)?.label ?? key })} disabled={index === 0 || save.isPending} onClick={() => set(moveItem(sources, index, -1))}>
                <ArrowUp aria-hidden className="size-4" />
              </Button>
              <Button variant="icon" aria-label={t("typeDefaults.moveDown", { label: info(key)?.label ?? key })} disabled={index === sources.length - 1 || save.isPending} onClick={() => set(moveItem(sources, index, 1))}>
                <ArrowDown aria-hidden className="size-4" />
              </Button>
              <Button disabled={sources.length === 1 || save.isPending} onClick={() => set(sources.filter((one) => one !== key))}>{t("typeDefaults.turnOff")}</Button>
            </li>
          ))}
        </ol>
        {unused.length > 0 && (
          <div className="flex flex-col gap-1 border-t border-border-subtle pt-2 text-sm">
            <span className="text-xs text-ink-muted">{t("typeDefaults.offForTolowercaseLibraries", { toLowerCase: name })}</span>
            {unused.map((provider) => (
              <div key={provider.key} className="flex flex-wrap items-center gap-2">
                <span>{provider.label}</span>
                <span className="min-w-0 flex-1 text-xs text-ink-muted">{provider.carries.join(", ")}</span>
                {provider.enabled ? (
                  <Button busy={save.isPending} onClick={() => set([...sources, provider.key])}>
                    {t("typeDefaults.turnOnLast")}
                  </Button>
                ) : (
                  <ProviderOffChip />
                )}
              </div>
            ))}
          </div>
        )}
        {save.isError && <p className="text-xs text-danger">{t("common.saveFailed")}</p>}
      </div>
    </section>
  );
}

/** The default target quality, language and quality profiles of every media type, which a library follows until it chooses. */
export function QualityTypeDefaults() {
  const defaults = useLibraryTypeDefaults();
  if (defaults.isError) return <ReadFailed error={defaults.error} />;
  if (!defaults.data) return null;
  return (
    <div className="flex flex-col gap-4">
      <p className="max-w-2xl text-sm text-ink-muted">
        {t("typeDefaults.whatALibraryOfEach")}
      </p>
      {defaults.data.map((entry) => (
        <TypeQualityCard key={entry.media_type} entry={entry} />
      ))}
    </div>
  );
}

function TypeQualityCard({ entry }: { entry: TypeDefaults }) {
  const save = useSaveTypeDefaults(entry.media_type);
  const name = mediaTypeName(entry.media_type);
  const ids = entry.quality_profile_ids;
  const nameOf = (id: number) => entry.available_profiles.find((profile) => profile.id === id)?.name ?? `#${id}`;
  const addable = entry.available_profiles.filter((profile) => !ids.includes(profile.id));
  if (entry.available_targets.length === 0 && entry.available_profiles.length === 0 && entry.available_languages.length === 0) return null;
  const targetValue = entry.target_auto ? "auto" : String(entry.target_id ?? "");
  return (
    <Card title={name} help={t("typeDefaults.whatALibraryFollowsUntilIt", { name: name })}>
      <div className="grid gap-3 sm:grid-cols-2">
        {entry.available_targets.length > 0 && (
          <label className={labelStyle}>
            {t("addDialog.target")}
            <select
              className={inputStyle}
              value={targetValue}
              disabled={save.isPending}
              onChange={(event) => {
                const choice = event.target.value;
                if (choice === "auto") save.mutate({ target_auto: true });
                else save.mutate({ target_auto: false, target_id: choice === "" ? 0 : Number(choice) });
              }}
            >
              <option value="">{t("typeDefaults.noneLibrariesChoose")}</option>
              <option value="auto" disabled={ids.length === 0}>{t("addDialog.autoTarget")}</option>
              {entry.available_targets.map((target) => (
                <option key={target.id} value={target.id}>
                  {target.name}
                </option>
              ))}
            </select>
          </label>
        )}
        {entry.available_languages.length > 0 && (
          <label className={labelStyle}>
            {t("metadataSettings.language")}
            <select
              className={inputStyle}
              value={entry.language_profile_id ?? ""}
              disabled={save.isPending}
              onChange={(event) => save.mutate({ language_profile_id: Number(event.target.value) })}
            >
              <option value="">{t("typeDefaults.noneLibrariesChoose2")}</option>
              {entry.available_languages.map((language) => (
                <option key={language.id} value={language.id}>
                  {language.name}
                </option>
              ))}
            </select>
          </label>
        )}
      </div>
      {entry.available_profiles.length > 0 && (
        <div className="flex flex-col gap-1 text-sm">
          <span className="text-xs text-ink-muted">{t("typeDefaults.qualityProfilesBestFirst")}</span>
          {ids.length === 0 && <span className="text-xs text-ink-muted">{t("typeDefaults.noneLibrariesChooseOr")}</span>}
          {ids.map((id, index) => (
            <div key={id} className="flex items-center gap-2">
              <span className="w-5 text-right tabular-nums text-ink-muted">{index + 1}.</span>
              <span className="flex-1">{nameOf(id)}</span>
              <Button variant="icon" aria-label={t("typeDefaults.moveUp2", { id: nameOf(id) })} disabled={index === 0 || save.isPending} onClick={() => save.mutate({ quality_profile_ids: moveItem(ids, index, -1) })}>
                <ArrowUp aria-hidden className="size-4" />
              </Button>
              <Button variant="icon" aria-label={t("typeDefaults.moveDown2", { id: nameOf(id) })} disabled={index === ids.length - 1 || save.isPending} onClick={() => save.mutate({ quality_profile_ids: moveItem(ids, index, 1) })}>
                <ArrowDown aria-hidden className="size-4" />
              </Button>
              <Button disabled={save.isPending} onClick={() => save.mutate({ quality_profile_ids: ids.filter((one) => one !== id) })}>{t("mediaServers.removePair")}</Button>
            </div>
          ))}
          {addable.length > 0 && (
            <select
              aria-label={t("typeDefaults.addAQualityProfileToThe", { name: name })}
              className={`${inputStyle} max-w-64`}
              value=""
              disabled={save.isPending}
              onChange={(event) => event.target.value && save.mutate({ quality_profile_ids: [...ids, Number(event.target.value)] })}
            >
              <option value="">{t("typeDefaults.addAProfile")}</option>
              {addable.map((profile) => (
                <option key={profile.id} value={profile.id}>
                  {profile.name}
                </option>
              ))}
            </select>
          )}
        </div>
      )}
      {save.isError && <p className="text-xs text-danger">{t("common.saveFailed")}</p>}
    </Card>
  );
}
