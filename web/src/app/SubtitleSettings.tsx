import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useState } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { inputStyle, labelStyle } from "@/ui/form";
import { PageHeader } from "@/ui/PageHeader";

import { Card, Toggle } from "./SettingsCard";
import { Failed, ReadFailed } from "@/ui/Failed";

type Provider = components["schemas"]["SubtitleProviderState"];
type Library = components["schemas"]["SubtitleLibrary"];
type LibraryRow = components["schemas"]["SubtitleLibraryRow"];

/** Languages as the field writes them: lower-case two-letter codes split on commas and spaces, empty ones dropped. */
export function parseLanguages(text: string): string[] {
  return text
    .split(/[\s,]+/)
    .map((code) => code.trim().toLowerCase())
    .filter((code) => code !== "");
}

/** Settings > Subtitles: the providers and every video library's profile, and what each library still lacks. */
export function SubtitleSettingsPage() {
  const settings = useQuery({ queryKey: ["subtitle-settings"], queryFn: () => ok(api.GET("/settings/subtitles")) });
  return (
    <div className="page-body flex flex-col gap-4">
      <PageHeader title={t("subtitleSettings.page")} subtitle={t("subtitleSettings.intro")} />
      {settings.isError && <p className="text-sm text-danger">{t("subtitleSettings.couldNotRead")}</p>}
      <Card title={t("subtitleSettings.providers")} help={t("subtitleSettings.providersHelp")}>
        {settings.data?.providers.map((provider) => <ProviderRow key={provider.key} provider={provider} />)}
      </Card>
      <Card title={t("subtitleSettings.bazarr")} help={t("subtitleSettings.bazarrHelp")}>
        <BazarrImport libraries={settings.data?.libraries ?? []} />
      </Card>
      <Card wide title={t("subtitleSettings.libraries")} help={t("subtitleSettings.librariesHelp")}>
        {settings.data?.libraries.length === 0 && <p className="text-sm text-ink-muted">{t("subtitleSettings.noLibraries")}</p>}
        {settings.data?.libraries.map((library) => <LibraryRowForm key={library.category_id} library={library} />)}
      </Card>
    </div>
  );
}

type BazarrSettings = components["schemas"]["BazarrSettings"];

/** Reads an existing Bazarr (GET only) and carries chosen profiles into library profiles and its providers into the list above. */
function BazarrImport({ libraries }: { libraries: Library[] }) {
  const queryClient = useQueryClient();
  const [address, setAddress] = useState("");
  const [key, setKey] = useState("");
  const [targets, setTargets] = useState<Record<number, string>>({});
  const [skipped, setSkipped] = useState<string[]>([]);
  const read = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/settings/subtitles/bazarr/read", { body: { base_url: address, api_key: key } })),
    onSuccess: () => {
      setTargets({});
      setSkipped([]);
    },
  });
  const found: BazarrSettings | undefined = read.data;
  const apply = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () =>
      ok(
        api.POST("/settings/subtitles/bazarr/apply", {
          body: {
            base_url: address,
            api_key: key,
            libraries: Object.entries(targets).filter(([, category]) => category !== "").map(([profile, category]) => ({ profile_id: Number(profile), category_id: Number(category) })),
            providers: (found?.providers ?? []).map((provider) => provider.key).filter((providerKey) => !skipped.includes(providerKey)),
          },
        }),
      ),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["subtitle-settings"] }),
  });
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-end gap-2">
        <label className={labelStyle}>
          {t("subtitleSettings.bazarrAddress")}
          <input className={inputStyle} value={address} placeholder="http://bazarr:6767" onChange={(event) => setAddress(event.target.value)} />
        </label>
        <label className={labelStyle}>
          {t("subtitleSettings.bazarrKey")}
          <input type="password" autoComplete="off" className={inputStyle} value={key} onChange={(event) => setKey(event.target.value)} />
        </label>
        <Button disabled={address === "" || key === "" || read.isPending} onClick={() => read.mutate()}>
          {t("subtitleSettings.bazarrRead")}
        </Button>
      </div>
      {read.isError && <Failed error={read.error}>{t("subtitleSettings.bazarrFailed")}</Failed>}
      {found && (
        <div className="flex flex-col gap-2">
          {found.profiles.map((profile) => (
            <div key={profile.id} className="flex flex-wrap items-center gap-3 text-sm">
              <span className="min-w-40 font-medium">{profile.name}</span>
              <span className="text-xs text-ink-muted">{profile.languages.map((language) => language.language + (language.forced ? " (forced)" : "") + (language.hearing_impaired ? " (HI)" : "")).join(", ")}</span>
              {profile.filters_ignored && <span className="text-xs text-ink-muted">{t("subtitleSettings.bazarrFilters")}</span>}
              <select className={inputStyle} aria-label={t("subtitleSettings.bazarrLibrary", { name: profile.name })} value={targets[profile.id] ?? ""} onChange={(event) => setTargets({ ...targets, [profile.id]: event.target.value })}>
                <option value="">{t("subtitleSettings.bazarrSkip")}</option>
                {libraries.map((library) => (
                  <option key={library.category_id} value={String(library.category_id)}>{library.name}</option>
                ))}
              </select>
            </div>
          ))}
          {found.providers.map((provider) => (
            <Toggle
              key={provider.key}
              label={provider.label + (provider.has_api_key ? "" : ` (${t("subtitleSettings.bazarrNoKey")})`)}
              checked={!skipped.includes(provider.key)}
              onChange={(on) => setSkipped(on ? skipped.filter((one) => one !== provider.key) : [...skipped, provider.key])}
            />
          ))}
          <div>
            <Button disabled={apply.isPending} onClick={() => apply.mutate()}>{t("subtitleSettings.bazarrImport")}</Button>
          </div>
        </div>
      )}
      {apply.isError && <Failed error={apply.error}>{t("subtitleSettings.couldNotSave")}</Failed>}
      {apply.data && (
        <p className="max-w-[70ch] text-xs text-ink-muted">
          {t("subtitleSettings.bazarrDone", { libraries: apply.data.libraries, providers: apply.data.providers })}
          {apply.data.needs_credentials.length > 0 && ` ${t("subtitleSettings.bazarrNeeds", { providers: apply.data.needs_credentials.join(", ") })}`}
        </p>
      )}
    </div>
  );
}

function ProviderRow({ provider }: { provider: Provider }) {
  const queryClient = useQueryClient();
  const [credentials, setCredentials] = useState("");
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (body: components["schemas"]["SubtitleProviderRequest"]) => ok(api.PUT("/settings/subtitles/providers/{provider}", { params: { path: { provider: provider.key } }, body })),
    onSuccess: () => {
      setCredentials("");
      void queryClient.invalidateQueries({ queryKey: ["subtitle-settings"] });
    },
  });
  return (
    <div className="flex flex-col gap-2 border-b border-border-subtle pb-3 last:border-0">
      <div className="flex items-center gap-4">
        <span className="flex-1 text-sm font-medium">{provider.label}</span>
        <Toggle label={t("subtitleSettings.on")} checked={provider.enabled} disabled={save.isPending} onChange={(enabled) => save.mutate({ enabled })} />
      </div>
      <p className="max-w-[70ch] text-xs text-ink-muted">
        {provider.account ? (provider.has_credentials ? t("subtitleSettings.accountStored") : t("subtitleSettings.account", { format: provider.account })) : t("subtitleSettings.noAccountNeeded")}{" "}
        {provider.tv_only && t("subtitleSettings.tvOnly")}
      </p>
      {provider.account && (
        <div className="flex flex-wrap items-end gap-2">
          <label className={labelStyle}>
            {t("subtitleSettings.account", { format: provider.account })}
            <input type="password" autoComplete="off" className={inputStyle} value={credentials} onChange={(event) => setCredentials(event.target.value)} />
          </label>
          <Button disabled={credentials === "" || save.isPending} onClick={() => save.mutate({ enabled: provider.enabled, credentials })}>
            {t("subtitleSettings.save")}
          </Button>
          {provider.has_credentials && (
            <Button variant="ghost" disabled={save.isPending} onClick={() => save.mutate({ enabled: false, credentials: "" })}>
              {t("subtitleSettings.clearAccount")}
            </Button>
          )}
        </div>
      )}
      {save.isError && <Failed error={save.error}>{t("subtitleSettings.couldNotSave")}</Failed>}
    </div>
  );
}

function LibraryRowForm({ library }: { library: Library }) {
  const queryClient = useQueryClient();
  const [draft, setDraft] = useState<LibraryRow>(library);
  const [languages, setLanguages] = useState(library.languages.join(", "));
  const [showMissing, setShowMissing] = useState(() => window.location.hash === `#missing-${library.category_id}`);
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (body: LibraryRow) => ok(api.PUT("/settings/subtitles/libraries/{category_id}", { params: { path: { category_id: library.category_id } }, body })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["subtitle-settings"] }),
  });
  return (
    <div id={`missing-${library.category_id}`} className="flex flex-col gap-2 border-b border-border-subtle pb-3 last:border-0">
      <div className="flex items-center gap-4">
        <Link to="/library/$categoryId" params={{ categoryId: String(library.category_id) }} className="flex-1 text-sm font-medium hover:underline">
          {library.name}
        </Link>
        <Toggle label={t("subtitleSettings.wantSubtitles")} checked={draft.enabled} onChange={(enabled) => setDraft({ ...draft, enabled })} />
      </div>
      <div className="flex flex-wrap items-end gap-3">
        <label className={labelStyle}>
          {t("subtitleSettings.languages")}
          <input className={inputStyle} value={languages} onChange={(event) => setLanguages(event.target.value)} />
        </label>
        <label className={labelStyle}>
          {t("subtitleSettings.forced")}
          <select className={inputStyle} value={draft.forced} onChange={(event) => setDraft({ ...draft, forced: event.target.value as LibraryRow["forced"] })}>
            <option value="ignore">{t("subtitleSettings.forcedIgnore")}</option>
            <option value="also">{t("subtitleSettings.forcedAlso")}</option>
          </select>
        </label>
        <label className={labelStyle}>
          {t("subtitleSettings.hearingImpaired")}
          <select className={inputStyle} value={draft.hearing_impaired} onChange={(event) => setDraft({ ...draft, hearing_impaired: event.target.value as LibraryRow["hearing_impaired"] })}>
            <option value="any">{t("subtitleSettings.hearingAny")}</option>
            <option value="ignore">{t("subtitleSettings.hearingIgnore")}</option>
            <option value="only">{t("subtitleSettings.hearingOnly")}</option>
          </select>
        </label>
        <label className={labelStyle}>
          {t("subtitleSettings.minScore")}
          <input type="number" min={0} max={100} className={`${inputStyle} w-24`} value={draft.min_score} onChange={(event) => setDraft({ ...draft, min_score: Number(event.target.value) })} />
        </label>
        <Button disabled={save.isPending} onClick={() => save.mutate({ ...draft, languages: parseLanguages(languages) })}>
          {t("subtitleSettings.save")}
        </Button>
        <Button variant="ghost" onClick={() => setShowMissing(!showMissing)}>
          {t("subtitleSettings.showMissing")}
        </Button>
      </div>
      {save.isError && <Failed error={save.error}>{t("subtitleSettings.couldNotSave")}</Failed>}
      {showMissing && <MissingList categoryId={library.category_id} />}
    </div>
  );
}

/** The videos of a library that lack a wanted subtitle, a page at a time. */
function MissingList({ categoryId }: { categoryId: number }) {
  const [after, setAfter] = useState<number[]>([0]);
  const pages = after.map((cursor) => ({ cursor }));
  return (
    <div className="flex flex-col gap-1">
      <h3 className="text-xs font-semibold uppercase tracking-wide text-ink-muted">{t("subtitleSettings.missing")}</h3>
      {pages.map(({ cursor }, index) => (
        <MissingPage key={cursor} categoryId={categoryId} after={cursor} last={index === pages.length - 1} onMore={(next) => setAfter([...after, next])} first={index === 0} />
      ))}
    </div>
  );
}

function MissingPage({ categoryId, after, last, first, onMore }: { categoryId: number; after: number; last: boolean; first: boolean; onMore: (next: number) => void }) {
  const page = useQuery({
    queryKey: ["subtitles-missing", categoryId, after],
    queryFn: () => ok(api.GET("/categories/{id}/subtitles/missing", { params: { path: { id: categoryId }, query: { after, limit: 50 } } })),
  });
  if (!page.data) return page.isError ? <ReadFailed error={page.error} /> : null;
  return (
    <>
      {first && page.data.items.length === 0 && <p className="text-xs text-ink-muted">{t("subtitleSettings.nothingMissing")}</p>}
      {page.data.items.map((item) => (
        <div key={item.media_object_id} className="flex flex-wrap items-baseline gap-2 text-xs">
          <Link to="/works/$id" params={{ id: String(item.work_id) }} className="font-medium hover:underline">
            {item.title}
          </Link>
          <span className="text-ink-muted">{item.missing.map((want) => (want.forced ? t("subtitleSettings.forcedWord", { language: want.language }) : want.language)).join(", ")}</span>
        </div>
      ))}
      {last && page.data.next_after !== undefined && <Button variant="ghost" onClick={() => onMore(page.data.next_after ?? 0)}>{t("subtitleSettings.more")}</Button>}
    </>
  );
}
