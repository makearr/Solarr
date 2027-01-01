import { healthMessage } from "@/lib/healthMessage";
import { tr } from "@/lib/i18nRich";
import { t } from "@/lib/i18n";
import { SubTabs } from "@/ui/SubTabs";
import { Link } from "@tanstack/react-router";
import { Fragment, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, Info } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { isTierVisible, useTier } from "@/lib/useTier";
import { useMetadataSettings } from "@/lib/resources";
import { Button } from "@/ui/Button";
import { Chip } from "@/ui/Chip";
import { Card, SaveBar, Toggle } from "./SettingsCard";
import { MetadataTypeTab, useLibraryTypeDefaults } from "./TypeDefaults";
import { mediaTypeName } from "@/lib/mediaTypeIcon";
import { Failed } from "@/ui/Failed";

type Settings = components["schemas"]["MetadataSettings"];
type Provider = components["schemas"]["MetadataProviderInfo"];

const LIBRARY_LABEL: Record<string, string> = { music: t("indexerCatalog.music"), tv: t("coverage.series"), movie: t("discover.kind.movies"), book: t("transcode.lane.books"), audiobook: t("metadataSettings.audiobooks"), adult: t("indexerCatalog.adult") };

/** What a provider is beyond what it carries. BrainzMash's is a privacy disclosure: a third party sees the searches. */
const NOTES: Record<string, string> = {
  wikidata:
    t("metadataSettings.comesFirstInEveryLibraryBy"),
  brainzmash:
    t("metadataSettings.aThirdPartyServiceNotRun"),
  "musicbrainz-proxy": t("metadataSettings.theServarrProjectSOwn"),
  musicbrainz:
    t("metadataSettings.theUpstreamDatabaseTheOthersProxy"),
  skyhook: "Sonarr's own service: series, seasons, episodes and their numbering, as Sonarr has them. No key.",
  tmdb: t("metadataSettings.castCrewGuestStarsArtworkCertifications"),
  tvdb: t("metadataSettings.episodesInThetvdbSOther"),
  tvmaze: t("metadataSettings.airTimesWithTheirTime"),
  anilist: t("metadataSettings.animeTitlesInEveryLanguageCours"),
  radarr: "Radarr's own service: TMDB's films with IMDb, Rotten Tomatoes and Metacritic ratings and release dates. No key.",
  theaudiodb: t("metadataSettings.artistPhotosAndBiographiesWhere"),
  coverartarchive: "MusicBrainz's cover archive, by release and then by release group.",
  acoustid: t("metadataSettings.identifiesAFileByIts"),
  mdblist: t("metadataSettings.everySiteSRatingOf"),
  omdb: "IMDb, Rotten Tomatoes and Metacritic ratings and the full English plot of a film. Free key, 1,000 requests a day.",
  fanart: t("metadataSettings.clearLogosClearArtDisc"),
  openlibrary: t("metadataSettings.theInternetArchiveSOpen"),
  googlebooks:
    t("metadataSettings.descriptionsPublishersPageCountsAndCovers"),
  hardcover: t("metadataSettings.theReadersCatalogueDescriptionsRatings"),
  itunes: "Apple's audiobook catalogue: titles, authors, descriptions and large covers. No key.",
  bookbrainz: t("metadataSettings.theOpenBookDatabaseInMusicbrainz"),
  dnb: t("metadataSettings.germanNationalLibrary"),
  fantlab: t("metadataSettings.theRussianFantasyAndScience"),
  audible: "Audible's catalogue, read through Audnexus as Audiobookshelf does: narrators, length, series and covers of audiobooks. No key.",
  whisparr: "Whisparr's own metadata server, backed by ThePornDB: scenes with their performers, sites and genres. No key.",
  stashdb: t("metadataSettings.theCommunityDatabaseStashAnd"),
  theporndb: t("metadataSettings.scenesPerformersSitesAndMoviesWith"),
  lastfm: t("metadataSettings.lastfmNeedsPro"),
  spotify: t("metadataSettings.spotifyKeyForm"),
  metron: t("metadataSettings.metronKeyForm"),
  fansdb: "StashDB's sister database for fan-platform creators and their scenes. Needs your own key.",
};

/** Where the owner gets the key of a provider that takes one through the generic key endpoint. */
const KEY_SIGNUP: Record<string, { url: string; label: string }> = {
  mdblist: { url: "https://mdblist.com/preferences/", label: t("metadataSettings.mdblistComPreferences") },
  omdb: { url: "https://www.omdbapi.com/apikey.aspx", label: t("metadataSettings.omdbapiComApikeyAspx") },
  fanart: { url: "https://fanart.tv/get-an-api-key/", label: t("metadataSettings.fanartTvGetAnApiKey") },
  hardcover: { url: "https://hardcover.app/account/api", label: t("metadataSettings.hardcoverAppAccountApi") },
  stashdb: { url: "https://stashdb.org/users/me", label: t("metadataSettings.stashdbOrgYourAccount") },
  theporndb: { url: "https://theporndb.net/user/api-tokens", label: t("metadataSettings.theporndbNetUserApiTokens") },
  fansdb: { url: "https://fansdb.cc/users/me", label: t("metadataSettings.fansdbCcYourAccount") },
  googlebooks: { url: "https://console.cloud.google.com/apis/library/books.googleapis.com", label: "console.cloud.google.com" },
  lastfm: { url: "https://www.last.fm/api/account/create", label: t("metadataSettings.lastfmKeyPage") },
  discogs: { url: "https://www.discogs.com/settings/developers", label: t("metadataSettings.discogsKeyPage") },
  spotify: { url: "https://developer.spotify.com/dashboard", label: t("metadataSettings.spotifyKeyPage") },
  comicvine: { url: "https://comicvine.gamespot.com/api/", label: t("metadataSettings.comicvineKeyPage") },
  metron: { url: "https://metron.cloud/accounts/signup/", label: t("metadataSettings.metronKeyPage") },
  myanimelist: { url: "https://myanimelist.net/apiconfig", label: t("metadataSettings.myanimelistKeyPage") },
  anidb: { url: "https://anidb.net/software/add", label: t("metadataSettings.anidbKeyPage") },
};

/** One overview of every metadata provider: what it serves, whether it is on, and its key. The order a library asks them
 *  in is the library's own, under its Settings, Metadata. */
export function MetadataSettings() {
  const tier = useTier();
  const queryClient = useQueryClient();
  const metadata = useMetadataSettings();
  const providers = useQuery({
    queryKey: ["metadata-providers"],
    queryFn: async () => {
      const { data, error } = await api.GET("/metadata/providers");
      if (error) throw error;
      return data.providers;
    },
  });
  const typeDefaults = useLibraryTypeDefaults();
  const patch = usePatchMetadataSettings(metadata.data);
  const switchProvider = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async ({ key, enabled }: { key: string; enabled: boolean }) => {
      await ok(api.PUT("/metadata/providers/{key}", { params: { path: { key } }, body: { enabled } }));
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["metadata-providers"] });
      void queryClient.invalidateQueries({ queryKey: ["metadata-settings"] });
      void queryClient.invalidateQueries({ queryKey: ["libraryMetadataSources"] });
      void queryClient.invalidateQueries({ queryKey: ["libraryTypeDefaults"] });
    },
  });
  const failure = metadata.error ?? providers.error;
  if (failure !== null) return <Failed error={failure}>{t("metadataSettings.readFailed")}</Failed>;
  if (!metadata.data || !providers.data) return null;
  const settings = metadata.data;
  const providerList = (
    <section className="flex flex-col gap-4">
      <p className="max-w-2xl text-sm text-ink-muted">
        {t("metadataSettings.everyProviderSolarrCanAsk")}
      </p>
      <Card title={t("metadataSettings.language")} help={t("metadataSettings.languageHelp")}>
        <LanguageForm stored={settings.language ?? "en"} busy={patch.isPending} onSave={(language) => patch.mutate({ language })} />
      </Card>
      <ul className="flex flex-col divide-y divide-border-subtle rounded-lg border border-border-subtle bg-surface">
        {groupProviders(providers.data).map(({ group, members }) => (
          <Fragment key={group}>
            <li className="bg-header px-3 py-1 text-xs font-medium uppercase tracking-wide text-ink-muted">{group}</li>
            {members.map((provider) => (
              <ProviderRow
                key={provider.key}
                provider={provider}
                settings={settings}
                busy={switchProvider.isPending && switchProvider.variables?.key === provider.key}
                onSwitch={(enabled) => switchProvider.mutate({ key: provider.key, enabled })}
                onPatch={(change) => patch.mutate(change)}
                patching={patch.isPending}
              />
            ))}
          </Fragment>
        ))}
      </ul>
      <LocalServers />
      {(switchProvider.isError || patch.isError) && <p className="text-sm text-danger">{t("importLists.refused")}</p>}
    </section>
  );
  const airTimes = settings.availability_grace_hours ? (
    <Card
          title={t("metadataSettings.airTimes")}
          help={t("metadataSettings.howLongAfterAnEpisode")}
        >
          <GraceForm
            key={JSON.stringify(settings.availability_grace_hours)}
            stored={settings.availability_grace_hours}
            busy={patch.isPending}
            onSave={(grace) => patch.mutate({ availability_grace_hours: grace })}
          />
        </Card>
  ) : null;
  return (
    <SubTabs
      tabs={[
        { key: "providers", label: t("providerDefs.title"), content: providerList },
        ...(typeDefaults.data ?? [])
          .filter((entry) => entry.metadata_available.length > 0)
          .map((entry) => ({ key: `type-${entry.media_type}`, label: mediaTypeName(entry.media_type), content: <MetadataTypeTab entry={entry} /> })),
        { key: "air-times", label: t("metadataSettings.airTimes"), hidden: !isTierVisible(tier, "advanced") || !airTimes, content: airTimes },
      ]}
    />
  );
}

/** Changes the metadata settings; the BrainzMash User-Agent is required on every change, so each carries the stored one. */
export function usePatchMetadataSettings(stored: Settings | undefined) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async (change: Partial<Settings>) => {
      await ok(api.PATCH("/metadata/settings", { body: { brainzmash_user_agent: stored?.brainzmash_user_agent ?? "", ...change } }));
    },
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["metadata-settings"] }),
  });
}

/** Why comics.org is slow just now, and what helps. */
function ComicsWaiting() {
  const health = useQuery({ queryKey: ["system-health"], queryFn: () => ok(api.GET("/system/health")) });
  const waiting = health.data?.find((check) => check.id === "comic_gcd_waiting");
  return waiting ? <p className="text-xs text-warning">{healthMessage(waiting)}</p> : null;
}

function useKeySaver(provider: string) {
  const queryClient = useQueryClient();
  return useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (key: string) => {
      await ok(api.PUT("/metadata/providers/{key}/apikey", { params: { path: { key: provider } }, body: { api_key: key } }));
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["metadata-settings"] });
      void queryClient.invalidateQueries({ queryKey: ["metadata-providers"] });
    },
  });
}

/** The AcoustID account key sits beside the application key, under its own endpoint. */
function useAcoustidUserKeySaver() {
  const queryClient = useQueryClient();
  return useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (key: string) => {
      await ok(api.PUT("/metadata/providers/acoustid/userkey", { body: { api_key: key } }));
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["metadata-settings"] });
    },
  });
}

/** The providers in the order the page lists them: the id hub, the *Arrs' own services, then each media type. */
const PROVIDER_GROUPS: readonly { group: string; keys: readonly string[] }[] = [
  { group: t("metadataSettings.wikidata"), keys: ["wikidata"] },
  { group: t("metadataSettings.arrMetadata"), keys: ["musicbrainz-proxy", "skyhook", "radarr", "whisparr"] },
  { group: t("indexerCatalog.music"), keys: ["brainzmash", "musicbrainz", "theaudiodb", "coverartarchive", "acoustid"] },
  { group: t("discover.kind.movies"), keys: ["tmdb", "mdblist", "omdb", "fanart"] },
  { group: t("coverage.series"), keys: ["tvdb", "tvmaze", "anilist", "thexem"] },
  { group: t("metadataSettings.booksAndAudiobooks"), keys: ["openlibrary", "googlebooks", "hardcover", "fantlab", "bookbrainz", "dnb", "audible", "itunes"] },
  { group: t("indexerCatalog.adult"), keys: ["stashdb", "theporndb", "fansdb"] },
];

function groupProviders(providers: readonly Provider[]): { group: string; members: Provider[] }[] {
  const placed = new Set<string>();
  const groups = PROVIDER_GROUPS.map(({ group, keys }) => {
    const members = keys.flatMap((key) => providers.filter((provider) => provider.key === key));
    members.forEach((provider) => placed.add(provider.key));
    return { group, members };
  });
  const rest = providers.filter((provider) => !placed.has(provider.key));
  return [...groups, { group: t("releaseTypes.Other"), members: rest }].filter(({ members }) => members.length > 0);
}

/** Whether a provider has what it needs, in a word: its key, or none needed. */
function keyState(provider: Provider, settings: Settings): { label: string; tone?: "warn" } | undefined {
  if (KEY_SIGNUP[provider.key]) return provider.key_stored ? { label: t("metadataSettings.yourKey") } : { label: t("metadataSettings.needsYourKey"), tone: "warn" };
  switch (provider.key) {
    case "tmdb":
      return settings.tmdb_api_key?.has_value ? { label: t("metadataSettings.yourKey") } : { label: t("metadataSettings.needsYourKey"), tone: "warn" };
    case "tvdb":
      return { label: settings.tvdb_api_key?.has_value ? t("metadataSettings.yourKey") : t("metadataSettings.builtInKey") };
    case "theaudiodb":
      return { label: settings.theaudiodb_api_key?.has_value ? t("metadataSettings.yourKey") : t("metadataSettings.publicKey") };
    case "acoustid":
      return settings.acoustid_api_key?.has_value ? { label: t("metadataSettings.yourKey") } : { label: t("metadataSettings.needsYourKey"), tone: "warn" };
  }
  return undefined;
}

function ProviderRow({
  provider,
  settings,
  busy,
  onSwitch,
  onPatch,
  patching,
}: {
  provider: Provider;
  settings: Settings;
  busy: boolean;
  onSwitch: (enabled: boolean) => void;
  onPatch: (change: Partial<Settings>) => void;
  patching: boolean;
}) {
  const [open, setOpen] = useState(false);
  const libraries = [...new Set([...provider.media_types, ...provider.also_for])];
  const state = keyState(provider, settings);
  return (
    <li className="flex flex-col gap-2 p-3">
      <div className="flex flex-wrap items-center gap-2">
        <button
          type="button"
          aria-expanded={open}
          onClick={() => setOpen(!open)}
          className="text-left text-sm font-medium hover:underline focus-visible:outline-2 focus-visible:outline-accent"
        >
          {provider.label}
        </button>
        {libraries.map((library) => (
          <Chip key={library}>{LIBRARY_LABEL[library] ?? library}</Chip>
        ))}
        {state && <Chip tone={state.tone}>{state.label}</Chip>}
        <span className="min-w-0 flex-1 truncate text-xs text-ink-muted" title={provider.carries.join(", ")}>
          {provider.carries.join(", ")}
        </span>
        <ProviderCalls calls={provider.calls} />
        <ProviderStatus provider={provider} />
        {provider.per_minute > 0 && (
          <span className="text-xs tabular-nums text-ink-muted" title={t("metadataSettings.published", { published: provider.published })}>
            {formatPace(provider.per_minute)}
            {provider.per_minute !== provider.default_per_minute && t("metadataSettings.yours")}
          </span>
        )}
        {!!provider.shared_with && <span className="text-xs text-ink-muted">{t("settings.providers.sharedWith", { count: provider.shared_with })}</span>}
        {provider.can_disable ? (
          <Toggle label={provider.enabled ? t("metadataSettings.on") : t("player.subtitles.off")} checked={provider.enabled} disabled={busy} onChange={onSwitch} />
        ) : (
          <span className="text-xs text-ink-muted" title={t("metadataSettings.everyMusicLookupAsks")}>
            {t("metadataSettings.lastMusicSourceOn")}
          </span>
        )}
      </div>
      {open && (
        <div className="flex flex-col gap-3 pl-1">
          {NOTES[provider.key] && <p className="max-w-2xl text-xs text-ink-muted">{NOTES[provider.key]}</p>}
          <PaceForm key={provider.per_minute} provider={provider} />
          {KEY_SIGNUP[provider.key] ? (
            <GenericKeyForm provider={provider} />
          ) : (
            <ProviderDetails providerKey={provider.key} settings={settings} stored={provider.key_stored} onPatch={onPatch} patching={patching} />
          )}
        </div>
      )}
    </li>
  );
}

/** Requests a minute as a person reads them: a second's worth when that is whole, else a minute's. */
function formatPace(perMinute: number): string {
  return perMinute % 60 === 0 ? `${perMinute / 60}/s` : `${perMinute}/min`;
}

/** How fast Solarr asks a provider: what it publishes, the shipped pace, and the person's own, a second or a minute. */
function PaceForm({ provider }: { provider: Provider }) {
  const queryClient = useQueryClient();
  const [unit, setUnit] = useState<"second" | "minute">(provider.per_minute % 60 === 0 ? "second" : "minute");
  const [draft, setDraft] = useState(String(unit === "second" ? provider.per_minute / 60 : provider.per_minute));
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (perMinute: number) => {
      await ok(api.PUT("/metadata/providers/{key}/pace", { params: { path: { key: provider.key } }, body: { per_minute: perMinute } }));
    },
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["metadata-providers"] }),
  });
  const perMinute = Math.round(Number(draft) * (unit === "second" ? 60 : 1));
  const valid = Number.isFinite(perMinute) && perMinute >= 1 && perMinute <= provider.max_per_minute;
  return (
    <div className="flex flex-col gap-1.5 text-xs">
      <span className="text-ink-muted">
        {t("metadataSettings.itCanTake", { published: provider.published })}{" "}
        {provider.default_per_minute > 0 ? formatPace(provider.default_per_minute) : t("metadataSettings.noLimit")}
        {provider.max_per_minute < 6000 && t("metadataSettings.andAllowsAtMost", { max_per_minute: formatPace(provider.max_per_minute) })}.
      </span>
      <div className="flex flex-wrap items-center gap-2">
        <label className="flex items-center gap-1.5 text-ink-muted">
          {t("providerDefs.testRequests")}
          <input
            type="number"
            min={0}
            step="any"
            value={draft}
            onChange={(event) => setDraft(event.target.value)}
            className={`${inputStyle} w-24`}
          />
        </label>
        <select
          aria-label={t("metadataSettings.per")}
          value={unit}
          onChange={(event) => {
            const next = event.target.value as "second" | "minute";
            setDraft(String(next === "second" ? perMinute / 60 : perMinute));
            setUnit(next);
          }}
          className={inputStyle}
        >
          <option value="second">{t("metadataSettings.aSecond")}</option>
          <option value="minute">{t("metadataSettings.aMinute")}</option>
        </select>
        <Button busy={save.isPending} disabled={!valid || perMinute === provider.per_minute} onClick={() => save.mutate(perMinute)}>{t("mediaServers.save")}</Button>
        {provider.per_minute !== provider.default_per_minute && (
          <Button variant="ghost" disabled={save.isPending} onClick={() => save.mutate(0)}>
            {t("metadataSettings.backTo", { pace: provider.default_per_minute > 0 ? formatPace(provider.default_per_minute) : t("metadataSettings.noLimit") })}
          </Button>
        )}
      </div>
      {!valid && draft !== "" && <p className="text-warn">{t("metadataSettings.paceRange", { max: formatPace(provider.max_per_minute) })}</p>}
      {save.isError && <p className="text-danger">{(save.error as { detail?: string }).detail ?? t("metadataSettings.thatPaceWasRefused")}</p>}
    </div>
  );
}

/** What a provider asks of its owner: a key, a User-Agent, how much it fills per run. */
function ProviderDetails({
  providerKey,
  settings,
  stored,
  onPatch,
  patching,
}: {
  providerKey: string;
  settings: Settings;
  stored: boolean;
  onPatch: (change: Partial<Settings>) => void;
  patching: boolean;
}) {
  const tmdb = useKeySaver("tmdb");
  const tvdb = useKeySaver("tvdb");
  const audiodb = useKeySaver("theaudiodb");
  const gcd = useKeySaver("gcd");
  const acoustid = useKeySaver("acoustid");
  const acoustidUser = useAcoustidUserKeySaver();
  const failed = <p className="text-xs text-danger">{t("metadataSettings.thatKeyCouldNot")}</p>;
  switch (providerKey) {
    case "brainzmash":
      return <UserAgentForm key={settings.brainzmash_user_agent} stored={settings.brainzmash_user_agent} onSave={(agent) => onPatch({ brainzmash_user_agent: agent })} busy={patching} />;
    case "wikidata":
      return (
        <BackfillForm
          key={settings.people_backfill_per_run ?? 200}
          stored={settings.people_backfill_per_run ?? 200}
          onSave={(perRun) => onPatch({ people_backfill_per_run: perRun })}
          busy={patching}
        />
      );
    case "tmdb":
      return (
        <>
          <ApiKeyForm key={`tmdb-${String(settings.tmdb_api_key?.has_value ?? false)}`} label={t("metadataSettings.tmdbKey")} unset={t("metadataSettings.notSet")} stored={settings.tmdb_api_key?.has_value ?? false} onSave={(key) => tmdb.mutate(key)} busy={tmdb.isPending} maxLength={512}>
            {t("metadataSettings.freeCreateAnAccountAt")}{" "}
            <a href="https://www.themoviedb.org/settings/api" target="_blank" rel="noreferrer" className="text-accent underline underline-offset-2">
              {t("metadataSettings.themoviedbOrgSettingsApi")}
            </a>{" "}{t("metadataSettings.andPasteEitherTheApiRead")}
          </ApiKeyForm>
          {tmdb.isError && failed}
          <ProviderTest providerKey={providerKey} />
        </>
      );
    case "tvdb":
      return (
        <>
          <ApiKeyForm key={`tvdb-${String(settings.tvdb_api_key?.has_value ?? false)}`} label={t("metadataSettings.thetvdbKey")} unset={t("metadataSettings.theBuiltInKeyIsUsed")} stored={settings.tvdb_api_key?.has_value ?? false} onSave={(key) => tvdb.mutate(key)} busy={tvdb.isPending}>
            {t("metadataSettings.tvdbKeyOptional")}
          </ApiKeyForm>
          {tvdb.isError && failed}
          <ProviderTest providerKey={providerKey} />
        </>
      );
    case "theaudiodb":
      return (
        <>
          <ApiKeyForm key={`theaudiodb-${String(settings.theaudiodb_api_key?.has_value ?? false)}`} label={t("metadataSettings.theaudiodbApiKey")} unset={t("metadataSettings.theFreePublicKeyIsUsed")} stored={settings.theaudiodb_api_key?.has_value ?? false} onSave={(key) => audiodb.mutate(key)} busy={audiodb.isPending}>
            {t("metadataSettings.optionalASupporterKey")}
          </ApiKeyForm>
          {audiodb.isError && failed}
        </>
      );
    case "acoustid":
      return (
        <>
          <ApiKeyForm key={`acoustid-${String(settings.acoustid_api_key?.has_value ?? false)}`} label={t("metadataSettings.acoustidApiKey")} unset={t("metadataSettings.notSet")} stored={settings.acoustid_api_key?.has_value ?? false} onSave={(key) => acoustid.mutate(key)} busy={acoustid.isPending}>
            {tr("metadataSettings.acoustidHelp", { link: <a href="https://acoustid.org/new-application" target="_blank" rel="noreferrer" className="text-accent underline underline-offset-2">
              {t("metadataSettings.acoustidOrgNewApplication")}
            </a> })}
          </ApiKeyForm>
          {acoustid.isError && failed}
          <ApiKeyForm key={`acoustid-user-${String(settings.acoustid_user_key?.has_value ?? false)}`} label={t("metadataSettings.acoustidUserKey")} unset={t("metadataSettings.notSet")} stored={settings.acoustid_user_key?.has_value ?? false} onSave={(key) => acoustidUser.mutate(key)} busy={acoustidUser.isPending}>
            {tr("metadataSettings.acoustidUserKeyHelp", { link: <a href="https://acoustid.org/api-key" target="_blank" rel="noreferrer" className="text-accent underline underline-offset-2">
              {t("metadataSettings.acoustidOrgApiKey")}
            </a> })}
          </ApiKeyForm>
          {acoustidUser.isError && failed}
        </>
      );
    case "gcd":
      return (
        <>
          <ApiKeyForm key={`gcd-${String(stored)}`} label={t("metadataSettings.gcdAccount")} unset={t("metadataSettings.gcdNoAccount")} stored={stored} onSave={(key) => gcd.mutate(key)} busy={gcd.isPending}>
            {tr("metadataSettings.gcdHelp", { link: <a href="https://www.comics.org/accounts/register/" target="_blank" rel="noreferrer" className="text-accent underline underline-offset-2">comics.org</a> })}
          </ApiKeyForm>
          {gcd.isError && failed}
          <ProviderTest providerKey={providerKey} />
          <ComicsWaiting />
        </>
      );
    case "skyhook":
    case "tvmaze":
    case "anilist":
    case "dnb":
      return <ProviderTest providerKey={providerKey} />;
  }
  return null;
}

/** The key of a provider stored through the one key endpoint every newer provider shares. */
function GenericKeyForm({ provider }: { provider: Provider }) {
  const save = useKeySaver(provider.key);
  const signup = KEY_SIGNUP[provider.key];
  return (
    <>
      <ApiKeyForm key={`${provider.key}-${String(provider.key_stored)}`} label={t("metadataSettings.key", { label: provider.label })} unset={t("metadataSettings.notSet")} stored={provider.key_stored} onSave={(key) => save.mutate(key)} busy={save.isPending}>
        {provider.key === "lastfm" ? t("metadataSettings.getOneAt") : t("metadataSettings.freeGetOneAt")}{" "}
        <a href={signup?.url} target="_blank" rel="noreferrer" className="text-accent underline underline-offset-2">
          {signup?.label}
        </a>
        {t("metadataSettings.withoutAKeyTheProviderIs")}
      </ApiKeyForm>
      {save.isError && <Failed error={save.error}>{t("metadataSettings.thatKeyCouldNot")}</Failed>}
    </>
  );
}

/** Asks one series provider and says what came back. */
function ProviderTest({ providerKey }: { providerKey: string }) {
  const test = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/metadata/tv/providers/{id}/test", { params: { path: { id: providerKey } } })),
  });
  return (
    <div className="flex flex-wrap items-center gap-2 text-xs">
      <button
        type="button"
        disabled={test.isPending}
        onClick={() => test.mutate()}
        className="w-fit rounded-md border border-border-subtle px-2 py-1 text-ink-muted hover:text-ink disabled:opacity-50
                   focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
      >
        {test.isPending ? t("metadataSettings.testing") : t("metadataSettings.testThisSource")}
      </button>
      {test.isError && <Failed error={test.error} inline className="text-danger">{t("indexerCatalog.theTestCouldNot")}</Failed>}
      {test.data && <span className={test.data.ok ? "text-ok" : "text-danger"}>{test.data.message}</span>}
    </div>
  );
}

/** A provider's API key. A stored key is never shown, not even masked, so the field stands empty
 *  and says whether one is set -- typing replaces it, Clear removes it. */
function ApiKeyForm({
  label,
  unset,
  stored,
  onSave,
  busy,
  maxLength = 128,
  children,
}: {
  label: string;
  unset: string;
  stored: boolean;
  onSave: (apiKey: string) => void;
  busy: boolean;
  maxLength?: number;
  children: React.ReactNode;
}) {
  const [apiKey, setApiKey] = useState("");

  return (
    <form
      className="flex flex-col gap-3 border-t border-border-subtle pt-3 text-xs text-ink-muted"
      onSubmit={(event) => {
        event.preventDefault();
        onSave(apiKey.trim());
        setApiKey("");
      }}
    >
      <label className="flex flex-col gap-1">
        <span className="flex items-center gap-2">
          {label}
          <span className={stored ? "text-ok" : "text-ink-muted"}>
            {stored ? t("metadataSettings.stored") : unset}
          </span>
        </span>
        <input
          type="password"
          value={apiKey}
          disabled={busy}
          spellCheck={false}
          autoComplete="off"
          maxLength={maxLength}
          placeholder={stored ? t("metadataSettings.aKeyIsStoredType") : t("metadataSettings.pasteTheKey")}
          onChange={(event) => setApiKey(event.target.value)}
          className={`${inputStyle} max-w-md font-mono`}
        />
        <span className="text-[0.6875rem]">{children}</span>
      </label>

      <div className="flex gap-2">
        {apiKey.trim() !== "" && (
          <button
            type="submit"
            disabled={busy}
            className="w-fit rounded-md bg-accent-fill px-2 py-1 text-accent-ink disabled:opacity-50
                       focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
          >{t("mediaServers.save")}</button>
        )}
        {stored && (
          <button
            type="button"
            disabled={busy}
            onClick={() => {
              setApiKey("");
              onSave("");
            }}
            className="w-fit rounded-md border border-border-subtle px-2 py-1 text-ink-muted
                       hover:text-ink disabled:opacity-50
                       focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
          >{t("transcode.files.clear")}</button>
        )}
      </div>
    </form>
  );
}

export type SourceEntry<T extends string> = { id: T; label: string; note: string };

/** The order sources are tried in, Lidarr's indexer-priority shape. Each row
 *  carries an info button whose tooltip says what the source is -- for
 *  BrainzMash that is a privacy disclosure. */
export function OrderedSources<T extends string>({
  title,
  sources,
  order,
  required,
  requiredNote,
  busy,
  onChange,
}: {
  title: string;
  sources: readonly SourceEntry<T>[];
  order: T[];
  required?: T;
  requiredNote?: string;
  busy: boolean;
  onChange: (order: T[]) => void;
}) {
  const listed = order.filter((id) => sources.some((source) => source.id === id));
  const absent = sources.filter((source) => !listed.includes(source.id));

  const move = (index: number, delta: number) => {
    const target = index + delta;
    const moving = listed[index];
    const displaced = listed[target];
    if (moving === undefined || displaced === undefined) return;
    const next = [...listed];
    next[index] = displaced;
    next[target] = moving;
    onChange(next);
  };

  return (
    <div className="flex flex-col gap-1 text-xs">
      <span className="text-ink-muted">{title}</span>
      {listed.map((id, index) => {
        const source = sources.find((entry) => entry.id === id);
        if (source === undefined) return null;
        const removable = source.id !== required;
        return (
          <div key={id} className="flex items-center gap-1">
            <input
              type="checkbox"
              checked
              disabled={busy || !removable}
              aria-label={t("metadataSettings.use", { label: source.label })}
              title={removable ? undefined : requiredNote}
              onChange={() => onChange(listed.filter((entry) => entry !== id))}
            />
            <span className="w-4 text-ink-muted">{index + 1}.</span>
            <span className="flex-1 text-ink">{source.label}</span>
            <SourceInfo source={source} />
            <button
              type="button"
              className="rounded p-0.5 text-ink-muted hover:text-ink disabled:opacity-30"
              disabled={index === 0 || busy}
              aria-label={t("metadataSettings.moveUp", { label: source.label })}
              onClick={() => move(index, -1)}
            >
              <ArrowUp size={12} />
            </button>
            <button
              type="button"
              className="rounded p-0.5 text-ink-muted hover:text-ink disabled:opacity-30"
              disabled={index === listed.length - 1 || busy}
              aria-label={t("metadataSettings.moveDown", { label: source.label })}
              onClick={() => move(index, 1)}
            >
              <ArrowDown size={12} />
            </button>
          </div>
        );
      })}

      {absent.length > 0 && (
        <div className="mt-1 flex flex-col gap-1 border-t border-border-subtle pt-2">
          {absent.map((source) => (
            <div key={source.id} className="flex items-center gap-1">
              <input
                type="checkbox"
                checked={false}
                disabled={busy}
                aria-label={t("metadataSettings.use", { label: source.label })}
                onChange={() => onChange([...listed, source.id])}
              />
              <span className="w-4" />
              <span className="flex-1 text-ink-muted">{source.label}</span>
              <SourceInfo source={source} />
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

/** A tooltip rather than standing text, on the user's own choice (2026-09-18).
 *  Hover and focus open it; there is deliberately no click toggle, because a
 *  click also focuses, so the two fought and the tooltip never appeared.
 *  title carries the same text for assistive technology and for a native
 *  hover tip. */
function SourceInfo({ source }: { source: SourceEntry<string> }) {
  const [open, setOpen] = useState(false);
  return (
    <span className="relative flex items-center">
      <button
        type="button"
        title={source.note}
        aria-label={t("metadataSettings.whatIs", { label: source.label })}
        aria-expanded={open}
        className="rounded p-0.5 text-ink-muted hover:text-ink"
        onMouseEnter={() => setOpen(true)}
        onMouseLeave={() => setOpen(false)}
        onFocus={() => setOpen(true)}
        onBlur={() => setOpen(false)}
      >
        <Info size={12} />
      </button>
      {open && (
        <span
          role="tooltip"
          className="absolute right-0 top-5 z-10 w-72 rounded-md border border-border-subtle
                     bg-surface p-2 text-[0.6875rem] leading-relaxed text-ink-muted shadow-lg"
        >
          {source.note}
        </span>
      )}
    </span>
  );
}

function UserAgentForm({
  stored,
  onSave,
  busy,
}: {
  stored: string;
  onSave: (agent: string) => void;
  busy: boolean;
}) {
  const [agent, setAgent] = useState(stored);
  const dirty = agent !== stored;

  return (
    <form
      className="flex flex-col gap-3 text-xs text-ink-muted"
      onSubmit={(event) => {
        event.preventDefault();
        onSave(agent.trim());
      }}
    >
      <label className="flex flex-col gap-1">
        {t("metadataSettings.brainzmashUserAgent")}
        <input
          type="text"
          value={agent}
          disabled={busy}
          spellCheck={false}
          maxLength={256}
          onChange={(event) => setAgent(event.target.value)}
          className={`${inputStyle} max-w-md font-mono`}
        />
        <span className="text-[0.6875rem]">
          {t("metadataSettings.brainzmashRefusesRequestsWhoseUserAgent")}
        </span>
      </label>

      <SaveBar dirty={dirty} busy={busy} canSave={agent.trim() !== ""} onSave={() => onSave(agent.trim())} sticky={false} />
    </form>
  );
}

type Grace = { high: number; medium: number; low: number };

const GRACE_FIELDS: readonly { key: keyof Grace; label: string; help: string }[] = [
  { key: "high", label: t("metadataSettings.afterAnExactAirTime"), help: t("metadataSettings.theProviderStatesTheMinute") },
  { key: "medium", label: t("metadataSettings.afterALikelyAirTime"), help: t("metadataSettings.aProviderWorkedTheTime") },
  { key: "low", label: t("metadataSettings.afterAnAirDate"), help: t("metadataSettings.onlyTheDayIs") },
];

function GraceForm({ stored, onSave, busy }: { stored: Grace; onSave: (grace: Grace) => void; busy: boolean }) {
  const [draft, setDraft] = useState<Record<keyof Grace, string>>({
    high: String(stored.high), medium: String(stored.medium), low: String(stored.low),
  });
  const values = { high: Number(draft.high), medium: Number(draft.medium), low: Number(draft.low) };
  const valid = Object.values(values).every((hours) => Number.isInteger(hours) && hours >= 0 && hours <= 336);
  const changed = values.high !== stored.high || values.medium !== stored.medium || values.low !== stored.low;
  return (
    <form
      className="flex flex-col gap-3 text-xs text-ink-muted"
      onSubmit={(event) => {
        event.preventDefault();
        if (valid) onSave(values);
      }}
    >
      {GRACE_FIELDS.map((field) => (
        <label key={field.key} className="flex flex-col gap-1">
          {field.label}
          <span className="flex items-center gap-1.5">
            <input
              type="number"
              min={0}
              max={336}
              value={draft[field.key]}
              disabled={busy}
              onChange={(event) => setDraft({ ...draft, [field.key]: event.target.value })}
              className={`${inputStyle} w-20`}
            />
            {t("metadataSettings.hours")}
          </span>
          <span className="text-[0.6875rem]">{field.help}</span>
        </label>
      ))}
      <SaveBar dirty={changed} busy={busy} canSave={valid} onSave={() => onSave(values)} sticky={false} />
    </form>
  );
}

/** The languages the server offers, as a person reads them (the code is the value). */
const METADATA_LANGUAGES = [
  "en", "ar", "bg", "ca", "cs", "da", "de", "el", "es", "et", "fi", "fr", "he", "hi", "hr", "hu", "id", "it", "ja", "ko", "lt", "lv", "nl", "no",
  "pl", "pt", "ro", "ru", "sk", "sl", "sr", "sv", "th", "tr", "uk", "vi", "zh",
];

function LanguageForm({ stored, onSave, busy }: { stored: string; onSave: (language: string) => void; busy: boolean }) {
  const names = new Intl.DisplayNames(["en"], { type: "language" });
  return (
    <label className="flex flex-col gap-1 text-xs text-ink-muted">
      {t("metadataSettings.languageLabel")}
      <select value={stored} disabled={busy} onChange={(event) => onSave(event.target.value)} className={`${inputStyle} w-56`}>
        {METADATA_LANGUAGES.map((code) => (
          <option key={code} value={code}>
            {names.of(code) ?? code}
          </option>
        ))}
      </select>
    </label>
  );
}

/** How many artists one enrichment run gives a photo and biography. */
function BackfillForm({
  stored,
  onSave,
  busy,
}: {
  stored: number;
  onSave: (perRun: number) => void;
  busy: boolean;
}) {
  const [perRun, setPerRun] = useState(String(stored));
  const value = Number(perRun);
  const valid = Number.isInteger(value) && value >= 1 && value <= 10000;

  return (
    <form
      className="flex flex-col gap-3 text-xs text-ink-muted"
      onSubmit={(event) => {
        event.preventDefault();
        if (valid) onSave(value);
      }}
    >
      <label className="flex flex-col gap-1">
        {t("metadataSettings.artistsPerRun")}
        <input
          type="number"
          min={1}
          max={10000}
          value={perRun}
          disabled={busy}
          onChange={(event) => setPerRun(event.target.value)}
          className={`${inputStyle} w-28`}
        />
        <span className="text-[0.6875rem]">
          {t("metadataSettings.howManyArtistsEachMetadata")}
        </span>
      </label>

      <SaveBar dirty={value !== stored} busy={busy} canSave={valid} onSave={() => onSave(value)} sticky={false} />
    </form>
  );
}

const inputStyle =
  "rounded-md border border-border-subtle bg-canvas px-1.5 py-1 text-xs text-ink " +
  "focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent";

// What is wrong with a provider, and when it is asked again. Nothing is shown while it answers.
const PROVIDER_STATUS_LABELS = { failing: t("metadataSettings.failing"), key_rejected: t("metadataSettings.keyRejected"), paused: t("metadataSettings.paused") } as const;

function ProviderStatus({ provider }: { provider: Provider }) {
  const queryClient = useQueryClient();
  const resume = useMutation({
    mutationFn: () => ok(api.POST("/metadata/providers/{key}/resume", { params: { path: { key: provider.key } } })),
    onSettled: () => void queryClient.invalidateQueries({ queryKey: ["metadata-providers"] }),
  });
  if (provider.status === "answering") return null;
  const label = PROVIDER_STATUS_LABELS[provider.status];
  const until = provider.status_until
    ? new Date(provider.status_until).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
    : null;
  return (
    <span className="flex items-center gap-1">
      <span className="rounded-md border border-danger px-1.5 text-xs text-danger">{until ? t("metadataSettings.until", { label, until }) : label}</span>
      {/* A pause the provider asked for is waited out. */}
      {provider.status !== "paused" && (
        <Button busy={resume.isPending} onClick={() => resume.mutate()}>{t("metadataSettings.resume")}</Button>
      )}
    </span>
  );
}

/** A bar for each of the last 24 hours' requests, nothing for a provider not asked in them. */
function ProviderCalls({ calls }: { calls: number[] }) {
  const most = Math.max(0, ...calls);
  if (most === 0) return null;
  const label = t("metadataSettings.calls", { count: calls.reduce((sum, each) => sum + each, 0) });
  return (
    <svg role="img" aria-label={label} viewBox={`0 0 ${calls.length * 3} 16`} className="h-4 w-18 shrink-0 fill-accent">
      <title>{label}</title>
      {calls.map((each, index) => (
        <rect key={index} x={index * 3} width={2} y={16 - Math.ceil((each / most) * 16)} height={Math.ceil((each / most) * 16)} />
      ))}
    </svg>
  );
}

/** The media servers used as a source of metadata: what they are, which libraries they answer for, and where to switch them. */
function LocalServers() {
  const servers = useQuery({ queryKey: ["media-servers"], queryFn: () => ok(api.GET("/media-servers")) });
  const used = (servers.data ?? []).filter((server) => server.as_metadata);
  return (
    <Card title={t("metadataSettings.servers")} help={t("metadataSettings.serversHelp")}>
      {used.length === 0 ? (
        <p className="text-sm text-ink-muted">{t("metadataSettings.serversNone")}</p>
      ) : (
        <ul className="flex flex-col divide-y divide-border-subtle text-sm">
          {used.map((server) => (
            <li key={server.id} className="flex flex-wrap items-center gap-2 py-2">
              <span className="font-medium">{server.name}</span>
              <Chip>{server.kind}</Chip>
              {!server.enabled && <Chip tone="warn">{t("metadataSettings.serverOff")}</Chip>}
              {server.last_error && <Chip tone="warn">{server.last_error}</Chip>}
              <span className="min-w-0 flex-1 truncate text-xs text-ink-muted">
                {t("metadataSettings.serverLibraries", { names: server.libraries.map((library) => library.server_library).join(", ") || "-" })}
              </span>
              <Link className="text-xs text-accent hover:underline" to="/connections/media-servers">
                {t("metadataSettings.serverLink")}
              </Link>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}
