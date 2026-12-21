import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { t } from "@/lib/i18n";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { useLanguageProfiles } from "@/lib/resources";
import { Button } from "@/ui/Button";
import { RemoveButton } from "@/ui/RemoveButton";
import { inputStyle, labelStyle } from "@/ui/form";

import { LanguagePicker } from "./LanguagePicker";
import { Card } from "./SettingsCard";

type LanguageProfile = components["schemas"]["LanguageProfile"];

/** Section 19.8's policy CRUD: internal/db/settings.Cache already validates
 *  and stores it -- this is the REST API and builder UI
 *  LibraryConfigPlaceholder's own "language" section had been standing in
 *  for (todo 4.3, 2026-09-12). Each language list is chosen from a drop-down
 *  of languages, stored by two-letter code. Global, not per-library, same as
 *  QualityProfiles' own doc comment explains. */
export function LanguageProfiles() {
  const queryClient = useQueryClient();
  const [editingId, setEditingId] = useState<number | null>(null);
  const [creating, setCreating] = useState(false);

  const profiles = useLanguageProfiles();

  const invalidate = () => queryClient.invalidateQueries({ queryKey: ["languageProfiles"] });

  const remove = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (id: number) => {
      await ok(api.DELETE("/languageprofiles/{id}", { params: { path: { id } } }));
    },
    onSuccess: invalidate,
  });

  return (
    <Card
      title={t("languageProfiles.languageProfiles")}
      help={t("languageProfiles.aRequiredListMeansAt")}
    >
      {remove.isError && (
        <p className="text-xs text-danger">
          {(remove.error as { detail?: string }).detail ?? t("languageProfiles.thatProfileCouldNotBe")}
        </p>
      )}

      {profiles.isLoading && <p className="text-sm text-ink-muted">{t("mediaServers.loading")}</p>}
      {profiles.error !== null && (
        <p className="text-sm text-danger">
          {(profiles.error as { detail?: string }).detail ?? t("languageProfiles.languageProfilesCouldNotBe")}
        </p>
      )}

      {profiles.data && profiles.data.length > 0 ? (
        <ul className="flex flex-col divide-y divide-border-subtle rounded-lg border border-border-subtle bg-surface">
          {profiles.data.map((profile) =>
            editingId === profile.id ? (
              <li key={profile.id} className="p-3">
                <LanguageProfileForm
                  initial={profile}
                  onDone={() => {
                    setEditingId(null);
                    invalidate();
                  }}
                  onCancel={() => setEditingId(null)}
                />
              </li>
            ) : (
              <li key={profile.id} className="flex flex-wrap items-center gap-2 px-3 py-2.5">
                <span className="text-sm font-medium">{profile.name}</span>
                {profile.audio_required.length > 0 && (
                  <span className="text-xs text-ink-muted">
                    {t("languageProfiles.requires", { audio_required: profile.audio_required.join(", ") })}
                  </span>
                )}
                {profile.reject_dubbed && (
                  <span className="rounded-full border border-border-subtle px-1.5 py-px text-[0.6875rem] text-ink-muted">
                    {t("languageProfiles.rejectsDubbed")}
                  </span>
                )}
                <button
                  type="button"
                  onClick={() => setEditingId(profile.id)}
                  className="ml-auto rounded-md border border-border-subtle px-2 py-1 text-xs
                             text-ink-muted hover:text-ink focus-visible:outline-2
                             focus-visible:outline-offset-2 focus-visible:outline-accent"
                >{t("mediaServers.edit")}</button>
                <RemoveButton
                  aria-label={t("languageProfiles.removeLanguageProfile", { name: profile.name })}
                  confirm={{ title: t("languageProfiles.removeThisLanguageProfile"), body: t("languageProfiles.removes", { name: profile.name }) }}
                  disabled={remove.isPending}
                  onClick={() => remove.mutate(profile.id)}
                />
              </li>
            ),
          )}
        </ul>
      ) : (
        !profiles.isLoading && (
          <p className="rounded-lg border border-border-subtle bg-surface p-3 text-xs text-ink-muted">
            {t("languageProfiles.noLanguageProfileExists")}
          </p>
        )
      )}

      {creating ? (
        <div className="rounded-lg border border-border-subtle bg-surface p-3">
          <LanguageProfileForm
            onDone={() => {
              setCreating(false);
              invalidate();
            }}
            onCancel={() => setCreating(false)}
          />
        </div>
      ) : (
        <button
          type="button"
          onClick={() => setCreating(true)}
          className="w-fit rounded-md border border-border-subtle px-3 py-1.5 text-sm text-ink-muted
                     hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2
                     focus-visible:outline-accent"
        >
          {t("languageProfiles.newLanguageProfile")}
        </button>
      )}
    </Card>
  );
}

function LanguageProfileForm({
  initial,
  onDone,
  onCancel,
}: {
  initial?: LanguageProfile;
  onDone: () => void;
  onCancel: () => void;
}) {
  const [name, setName] = useState(initial?.name ?? "");
  const [audioPreferred, setAudioPreferred] = useState<string[]>(initial?.audio_preferred ?? []);
  const [audioRequired, setAudioRequired] = useState<string[]>(initial?.audio_required ?? []);
  const [subtitlePreferred, setSubtitlePreferred] = useState<string[]>(initial?.subtitle_preferred ?? []);
  const [subtitleRequired, setSubtitleRequired] = useState<string[]>(initial?.subtitle_required ?? []);
  const [preferOriginalAudio, setPreferOriginalAudio] = useState(initial?.prefer_original_audio ?? false);
  const [rejectDubbed, setRejectDubbed] = useState(initial?.reject_dubbed ?? false);

  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      const body = {
        name,
        audio_preferred: audioPreferred,
        audio_required: audioRequired,
        subtitle_preferred: subtitlePreferred,
        subtitle_required: subtitleRequired,
        prefer_original_audio: preferOriginalAudio,
        reject_dubbed: rejectDubbed,
      };
      const { error } = initial
        ? await api.PATCH("/languageprofiles/{id}", { params: { path: { id: initial.id } }, body })
        : await api.POST("/languageprofiles", { body });
      if (error) throw error;
    },
    onSuccess: onDone,
  });

  return (
    <form
      className="flex flex-col gap-2"
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate();
      }}
    >
      <label className={labelStyle}>
        {t("mediaServers.name")}
        <input
          className={inputStyle}
          value={name}
          autoComplete="off"
          autoFocus
          onChange={(event) => setName(event.target.value)}
        />
      </label>
      <div className="grid grid-cols-2 gap-3">
        <LanguagePicker label={t("languageProfiles.audioPreferred")} value={audioPreferred} onChange={setAudioPreferred} />
        <LanguagePicker label={t("languageProfiles.audioRequiredAnyOf")} value={audioRequired} onChange={setAudioRequired} />
        <LanguagePicker label={t("languageProfiles.subtitlePreferred")} value={subtitlePreferred} onChange={setSubtitlePreferred} />
        <LanguagePicker label={t("languageProfiles.subtitleRequiredAnyOf")} value={subtitleRequired} onChange={setSubtitleRequired} />
      </div>
      <label className="flex items-center gap-2 text-xs text-ink-muted">
        <input
          type="checkbox"
          checked={preferOriginalAudio}
          onChange={(event) => setPreferOriginalAudio(event.target.checked)}
          className="size-3.5"
        />
        {t("languageProfiles.preferOriginalAudio")}
      </label>
      <label className="flex items-center gap-2 text-xs text-ink-muted">
        <input
          type="checkbox"
          checked={rejectDubbed}
          onChange={(event) => setRejectDubbed(event.target.checked)}
          className="size-3.5"
        />{t("languageProfiles.rejectDubbed")}</label>
      {save.isError && (
        <p className="text-xs text-danger">
          {(save.error as { detail?: string }).detail ?? t("languageProfiles.thatProfileCouldNotBe2")}
        </p>
      )}
      <div className="flex gap-2">
        <Button
          variant="primary"
          type="submit"
          disabled={!name.trim() || save.isPending}
        >
          {save.isPending ? t("categories.saving") : t("mediaServers.save")}
        </Button>
        <button
          type="button"
          onClick={onCancel}
          className="rounded-md border border-border-subtle px-3 py-1.5 text-sm text-ink-muted
                     hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2
                     focus-visible:outline-accent"
        >{t("mediaServers.cancel")}</button>
      </div>
    </form>
  );
}
