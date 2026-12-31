import { t } from "@/lib/i18n";
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import { kindSecret } from "@/lib/downloaderKinds";
import { useLibraryLabel } from "@/lib/libraryLabel";
import { useDownloaderKinds, useLibraries } from "@/lib/resources";

import { ClientOptionsForm } from "./Downloaders";
import type { components } from "@/api/schema";
import { Failed } from "@/ui/Failed";

type ArrApp = components["schemas"]["ArrApp"];
type ArrDownloadClient = components["schemas"]["ArrDownloadClient"];

const button =
  "w-fit rounded-md border border-border-subtle px-2 py-1 text-xs text-ink-muted hover:text-ink disabled:opacity-50";
const input = "rounded-md border border-border-subtle bg-canvas px-2 py-1 text-xs";

/** What a connection offers besides its library (asked 2026-09-30): Prowlarr's active indexers, and any
 *  connection's download clients. Prowlarr's key stays on the server; a client's own key is asked once,
 *  since the *Arr sends it masked. */
export function ArrConnectionTools({ instanceId, app }: { instanceId: number; app: ArrApp }) {
  return (
    <div className="flex flex-col gap-3 border-t border-border-subtle pt-2">
      {app === "prowlarr" && <ProwlarrSync instanceId={instanceId} />}
      {app !== "prowlarr" && <ArrPull instanceId={instanceId} app={app} />}
      {app === "prowlarr" && <UseIndexers instanceId={instanceId} />}
      {(app === "prowlarr" || app === "lidarr") && <UseDownloadClients instanceId={instanceId} app={app} />}
    </div>
  );
}

function UseIndexers({ instanceId }: { instanceId: number }) {
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);
  const [chosen, setChosen] = useState<Set<number> | null>(null);
  const found = useQuery({
    queryKey: ["arr-indexers", instanceId],
    enabled: open,
    queryFn: () => ok(api.GET("/arr/instances/{id}/indexers", { params: { path: { id: instanceId } } })),
  });
  // Offered by default, as the Indexers page does: enabled usenet indexers with music, not yet used.
  const offered = (found.data ?? []).filter((entry) => entry.enabled && entry.music && !entry.already_added && entry.impl === "newznab");
  const selected = chosen ?? new Set(offered.map((entry) => entry.prowlarr_id));
  const use = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/arr/instances/{id}/indexers", {
      params: { path: { id: instanceId } },
      body: { prowlarr_ids: [...selected] },
    })),
    onSuccess: () => {
      setChosen(null);
      void queryClient.invalidateQueries({ queryKey: ["arr-indexers", instanceId] });
      void queryClient.invalidateQueries({ queryKey: ["indexers"] });
    },
  });

  if (!open) {
    return (
      <button type="button" onClick={() => setOpen(true)} className={button}>
        {t("arrConnectionTools.useItsActiveIndexers")}
      </button>
    );
  }
  return (
    <section className="flex flex-col gap-1.5 text-sm">
      <h3 className="text-xs font-medium text-ink-muted">{t("providerDefs.tab.indexer")}</h3>
      {found.isLoading && <p className="text-xs text-ink-muted">{t("arrConnectionTools.readingProwlarr")}</p>}
      {found.isError && <p className="text-xs text-danger">{(found.error as { detail?: string }).detail ?? t("arrConnectionTools.prowlarrCouldNotBeRead")}</p>}
      {found.data?.map((entry) => (
        <label key={entry.prowlarr_id} className="flex items-center gap-2 text-xs">
          <input
            type="checkbox"
            disabled={entry.already_added}
            checked={entry.already_added || selected.has(entry.prowlarr_id)}
            onChange={(event) => {
              const next = new Set(selected);
              if (event.target.checked) next.add(entry.prowlarr_id);
              else next.delete(entry.prowlarr_id);
              setChosen(next);
            }}
          />
          <span className="text-ink">{entry.name}</span>
          <span className="text-ink-muted">
            {entry.impl === "torznab" ? t("arrConnectionTools.torrentNoTorrentClientYet") : t("arrConnectionTools.usenet")}
            {!entry.enabled && t("arrConnectionTools.disabledInProwlarr")}
            {!entry.music && t("arrConnectionTools.noMusicCategories")}
            {entry.already_added && t("arrConnectionTools.alreadyUsed")}
          </span>
        </label>
      ))}
      {found.data && (
        <button type="button" disabled={selected.size === 0 || use.isPending} onClick={() => use.mutate()} className={button}>
          {use.isPending ? t("addDialog.adding") : t("arrConnectionTools.useIndexer", { size: selected.size })}
        </button>
      )}
      {use.isSuccess && <p className="text-xs text-ink-muted">{t("arrConnectionTools.addedUnderConnectionsIndexers", { added: use.data.added })}</p>}
      {use.isError && <Failed error={use.error}>{t("arrConnectionTools.notEveryIndexerCould")}</Failed>}
    </section>
  );
}

function UseDownloadClients({ instanceId, app }: { instanceId: number; app: ArrApp }) {
  const [open, setOpen] = useState(false);
  const found = useQuery({
    queryKey: ["arr-downloadclients", instanceId],
    enabled: open,
    queryFn: () => ok(api.GET("/arr/instances/{id}/downloadclients", { params: { path: { id: instanceId } } })),
  });
  if (!open) {
    return (
      <button type="button" onClick={() => setOpen(true)} className={button}>
        {t("arrConnectionTools.useItsDownloadClients")}
      </button>
    );
  }
  return (
    <section className="flex flex-col gap-1.5 text-sm">
      <h3 className="text-xs font-medium text-ink-muted">{t("providerDefs.tab.download")}</h3>
      {found.isLoading && <p className="text-xs text-ink-muted">{t("downloadFolders.reading")}</p>}
      {found.isError && <p className="text-xs text-danger">{(found.error as { detail?: string }).detail ?? t("arrConnectionTools.theConnectionCouldNotBe")}</p>}
      {found.data?.length === 0 && <p className="text-xs text-ink-muted">{t("arrConnectionTools.itHasNone")}</p>}
      {found.data?.map((client) => (
        <DownloadClientRow key={`${client.name}-${client.base_url}`} client={client} instanceId={instanceId} keepCategory={app === "lidarr"} />
      ))}
    </section>
  );
}

/** A client of the connection that is already added here, with an Edit button for its options and password. */
function ExistingClient({ baseURL }: { baseURL: string }) {
  const queryClient = useQueryClient();
  const [editing, setEditing] = useState(false);
  const kinds = useDownloaderKinds();
  const downloaders = useQuery({ queryKey: ["downloaders"], queryFn: () => ok(api.GET("/downloaders")) });
  const trimmed = baseURL.replace(/\/+$/, "");
  const here = downloaders.data?.find((one) => one.base_url.replace(/\/+$/, "") === trimmed);
  return (
    <>
      <span className="text-ink-muted">{t("arrConnectionTools.alreadyAdded")}</span>
      {here && (
        <button type="button" onClick={() => setEditing(!editing)} className={button}>
          {editing ? t("action.close") : t("mediaServers.edit")}
        </button>
      )}
      {here && editing && (
        <div className="basis-full">
          <ClientOptionsForm
            downloader={here}
            kind={kinds.data?.find((one) => one.impl === here.impl)}
            onDone={() => {
              setEditing(false);
              void queryClient.invalidateQueries({ queryKey: ["downloaders"] });
              void queryClient.invalidateQueries({ queryKey: ["arr-downloadclients"] });
            }}
          />
        </div>
      )}
    </>
  );
}

function DownloadClientRow({ client, instanceId, keepCategory }: { client: ArrDownloadClient; instanceId: number; keepCategory: boolean }) {
  const queryClient = useQueryClient();
  const [key, setKey] = useState("");
  const kinds = useDownloaderKinds();
  const kind = kinds.data?.find((one) => one.impl === client.impl);
  const withUser = kind?.user_name ?? false;
  const [username, setUsername] = useState(client.username ?? "");
  const add = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      if (!kind) return;
      const { error } = await api.POST("/downloaders", {
        body: {
          name: client.name, impl: kind.impl, base_url: client.base_url, protocol: kind.protocol,
          credentials: kindSecret(kind, username, key) || undefined,
          // Without its password a client that signs in stays switched off; Edit sets the password, then switch it on.
          enabled: client.enabled && !(kind.secret_label && !key.trim()),
          // Lidarr's category is a music one; Prowlarr's is for its own grabs, so Solarr's default applies.
          options: { category: keepCategory ? client.category : undefined },
        },
      });
      if (error) throw error;
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["arr-downloadclients", instanceId] });
      void queryClient.invalidateQueries({ queryKey: ["downloaders"] });
    },
  });
  return (
    <div className="flex flex-wrap items-center gap-2 text-xs">
      <span className="text-ink">{client.name}</span>
      <span className="font-mono text-ink-muted">{client.base_url}</span>
      <span className="text-ink-muted">{client.impl}{client.category ? ` · ${client.category}` : ""}</span>
      {client.already_added ? (
        <ExistingClient baseURL={client.base_url} />
      ) : !client.supported || !kind ? (
        <span className="text-warn">{t("arrConnectionTools.notSupportedYet")}</span>
      ) : !kind.has_address ? (
        <span className="text-ink-muted">{t("arrConnectionTools.addItUnderDownloadClientsWith")}</span>
      ) : (
        <>
          {withUser && (
            <input
              autoComplete="off"
              aria-label={t("arrConnectionTools.userName2", { name: client.name })}
              placeholder={t("arrConnectionTools.userName")}
              value={username}
              onChange={(event) => setUsername(event.target.value)}
              className={`${input} w-40`}
            />
          )}
          {kind.secret_label && (
            <input
              type="password"
              autoComplete="off"
              aria-label={`${client.name} ${kind.secret_label}`}
              placeholder={t("arrConnectionTools.theArrHidesItLeaveEmpty", { secret_label: kind.secret_label })}
              value={key}
              onChange={(event) => setKey(event.target.value)}
              className={`${input} w-64`}
            />
          )}
          <button
            type="button"
            disabled={add.isPending}
            onClick={() => add.mutate()}
            className={button}
          >
            {add.isPending ? t("addDialog.adding") : kind.secret_label && !key.trim() ? t("arrConnectionTools.addWithoutPassword") : t("coverage.addRange")}
          </button>
          {add.isError && <span className="text-danger">{(add.error as { detail?: string }).detail ?? t("indexers.itCouldNotBe")}</span>}
        </>
      )}
    </div>
  );
}

type SyncOptions = components["schemas"]["ProwlarrSyncOptions"];

const syncChoices: { key: keyof SyncOptions; label: string }[] = [
  { key: "active_indexers", label: t("arrConnectionTools.activeIndexers") },
  { key: "paused_indexers", label: t("arrConnectionTools.pausedIndexersAddedPaused") },
  { key: "supported_only", label: t("arrConnectionTools.onlyIndexersWithCategoriesSolarr") },
  { key: "download_clients", label: t("arrConnectionTools.activeDownloadClients") },
  { key: "proxies", label: t("arrConnectionTools.proxiesTheIndexersUseFlaresolverr") },
  { key: "automatic", label: t("arrConnectionTools.keepInStepEveryHour") },
  { key: "prowlarr_as_indexer", label: t("arrConnectionTools.useProwlarrItselfAsThe") },
];

/** A FlareSolverr address added to the proxy list on the next sync; each indexer then picks it under its own proxy. */
function FlareSolverrField({ value, disabled, onSave }: { value: string; disabled: boolean; onSave: (url: string) => void }) {
  const [draft, setDraft] = useState(value);
  return (
    <label className="flex flex-wrap items-center gap-2 text-xs">
      FlareSolverr
      <input
        type="url"
        placeholder="http://flaresolverr:8191"
        value={draft}
        disabled={disabled}
        onChange={(event) => setDraft(event.target.value)}
        className="w-64 rounded-md border border-border-subtle bg-canvas px-2 py-1 font-mono"
      />
      <button type="button" disabled={disabled || draft === value} onClick={() => onSave(draft.trim())} className={button}>
        {t("mediaServers.save")}
      </button>
      <span className="text-ink-muted">{t("arrConnectionTools.addedAsAProxyChoose")}</span>
    </label>
  );
}

/** What Solarr keeps in step with this Prowlarr, and a button to do it now. */
function ProwlarrSync({ instanceId }: { instanceId: number }) {
  const queryClient = useQueryClient();
  const options = useQuery({
    queryKey: ["arr-sync-options", instanceId],
    queryFn: () => ok(api.GET("/arr/instances/{id}/prowlarr-sync", { params: { path: { id: instanceId } } })),
  });
  const save = useMutation({
    mutationFn: (body: SyncOptions) => ok(api.PUT("/arr/instances/{id}/prowlarr-sync", { params: { path: { id: instanceId } }, body })),
    onSuccess: (stored) => queryClient.setQueryData(["arr-sync-options", instanceId], stored),
  });
  const sync = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/arr/instances/{id}/prowlarr-sync", { params: { path: { id: instanceId } } })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["indexers"] });
      void queryClient.invalidateQueries({ queryKey: ["arr-indexers", instanceId] });
    },
  });
  return (
    <section className="flex flex-col gap-1.5 text-sm">
      <h3 className="text-xs font-medium text-ink-muted">{t("arrConnectionTools.keepInStepWith")}</h3>
      {syncChoices.map((choice) => (
        <label key={choice.key} className="flex items-center gap-2 text-xs">
          <input
            type="checkbox"
            checked={options.data?.[choice.key] === true}
            disabled={!options.data || save.isPending}
            onChange={(event) => options.data && save.mutate({ ...options.data, [choice.key]: event.target.checked })}
          />
          {choice.label}
        </label>
      ))}
      <FlareSolverrField
        key={options.data?.flaresolverr_url ?? ""}
        value={options.data?.flaresolverr_url ?? ""}
        disabled={!options.data || save.isPending}
        onSave={(url) => options.data && save.mutate({ ...options.data, flaresolverr_url: url })}
      />
      <button type="button" disabled={sync.isPending} onClick={() => sync.mutate()} className={button}>
        {sync.isPending ? t("arrConnectionTools.syncing") : t("arrConnectionTools.syncNow")}
      </button>
      {sync.isSuccess && (
        <p className="text-xs text-ink-muted">
          {t("arrConnectionTools.addedUpdatedPausedResumedLeftOut", { added: sync.data.added, updated: sync.data.updated, paused: sync.data.paused, resumed: sync.data.resumed, skipped: sync.data.skipped })}
          {(sync.data.gone ?? 0) > 0 && t("arrConnectionTools.noLongerInProwlarrPausedHere", { gone: sync.data.gone ?? "" })}
          {(sync.data.clients_added ?? 0) > 0 && t("arrConnectionTools.downloadClientSAdded", { clients_added: sync.data.clients_added ?? "" })}
          {(sync.data.clients_waiting ?? 0) > 0 && t("arrConnectionTools.moreNeedAPasswordOrKey", { clients_waiting: sync.data.clients_waiting ?? "" })}
        </p>
      )}
      {sync.isError && <p className="text-xs text-danger">{(sync.error as { detail?: string }).detail ?? t("arrConnectionTools.theSyncFailed")}</p>}
    </section>
  );
}

type PullOptions = components["schemas"]["ArrPullOptions"];
type PullKey = "present" | "monitored" | "unmonitored" | "indexers" | "download_clients" | "root_folders" | "import_lists" | "automatic";

const PULL_CONTENT: { key: PullKey; label: string; hint: string }[] = [
  { key: "present", label: t("arrConnectionTools.present"), hint: t("arrConnectionTools.itemsTheArrHoldsFilesFor") },
  { key: "monitored", label: t("franchise.monitored"), hint: t("arrConnectionTools.itemsTheArrMonitors") },
  { key: "unmonitored", label: t("workIndex.status.unmonitored"), hint: t("arrConnectionTools.itemsTheArrDoesNotMonitor") },
];
const PULL_SETTINGS: { key: PullKey; label: string; hint: string }[] = [
  { key: "download_clients", label: t("providerDefs.tab.download"), hint: t("arrConnectionTools.addedSwitchedOffBecauseTheArr") },
  { key: "indexers", label: t("providerDefs.tab.indexer"), hint: t("arrConnectionTools.itsNewznabAndTorznabIndexers") },
  { key: "root_folders", label: t("rootFolders.rootFolders"), hint: t("arrConnectionTools.addedToTheLibraryBelow") },
  { key: "import_lists", label: t("importLists.title"), hint: t("arrConnectionTools.itsTmdbAndMdblist") },
];

/** What this connection brings in (asked 2026-09-30, three times since): items by present, monitored and unmonitored,
 *  and its download clients, indexers, root folders and import lists as separate steps, pulled now or on the schedule. */
function ArrPull({ instanceId, app }: { instanceId: number; app: ArrApp }) {
  const queryClient = useQueryClient();
  const libraryLabel = useLibraryLabel();
  const libraries = useLibraries();
  const options = useQuery({
    queryKey: ["arr-pull", instanceId],
    queryFn: () => ok(api.GET("/arr/instances/{id}/pull", { params: { path: { id: instanceId } } })),
  });
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (body: PullOptions) => ok(api.PUT("/arr/instances/{id}/pull", { params: { path: { id: instanceId } }, body })),
    onSuccess: (stored) => queryClient.setQueryData(["arr-pull", instanceId], stored),
  });
  const pull = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/arr/instances/{id}/pull", { params: { path: { id: instanceId } } })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["arr-imports", instanceId] });
      void queryClient.invalidateQueries({ queryKey: ["arr-instances"] });
    },
  });
  const current = options.data;
  const change = (patch: Partial<PullOptions>) => current && save.mutate({ ...current, ...patch });
  const rewrites = current?.path_rewrites ?? [];
  const rootLibraries = current?.root_libraries ?? [];
  const needsLibrary = current?.root_folders || current?.import_lists;
  const box = (choice: { key: PullKey; label: string; hint: string }) => (
    <label key={choice.key} className="flex items-center gap-1.5" title={choice.hint}>
      <input
        type="checkbox"
        checked={current?.[choice.key] === true}
        disabled={!current || save.isPending}
        onChange={(event) => change({ [choice.key]: event.target.checked })}
      />
      {choice.label}
    </label>
  );
  return (
    <section className="flex flex-col gap-1.5 text-xs">
      <h3 className="font-medium text-ink-muted">{t("arrConnectionTools.pullFromThisConnection")}</h3>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
        <span className="text-ink-muted">{t("arrConnectionTools.content")}</span>
        {PULL_CONTENT.map(box)}
        {app === "lidarr" && (
          <label className="flex items-center gap-1.5">
            {t("releaseTypes.Album")}
            <select
              className={input}
              value={current?.albums ?? "all"}
              disabled={!current || save.isPending}
              onChange={(event) => change({ albums: event.target.value as PullOptions["albums"] })}
            >
              <option value="all">{t("arrConnectionTools.all")}</option>
              <option value="missing">{t("arrConnectionTools.missingTracksInLidarr")}</option>
              <option value="complete">{t("arrConnectionTools.completeInLidarr")}</option>
            </select>
          </label>
        )}
      </div>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
        <span className="text-ink-muted">{t("arrConnectionTools.also")}</span>
        {PULL_SETTINGS.filter((choice) => app !== "mylar3" && app !== "comicarr" && (app !== "kapowarr" || choice.key === "root_folders")).map(box)}
      </div>
      {needsLibrary && (
        <label className="flex items-center gap-1.5">
          {t("arrConnectionTools.rootFoldersGoTo")}
          <select
            className={input}
            value={current?.library_id ?? ""}
            disabled={save.isPending}
            onChange={(event) => change({ library_id: event.target.value ? Number(event.target.value) : undefined })}
          >
            <option value="">{t("arrConnectionTools.theConnectionSLibrary")}</option>
            {(libraries.data ?? []).map((library) => (
              <option key={library.id} value={library.id}>{libraryLabel(library)}</option>
            ))}
          </select>
        </label>
      )}
      <div className="flex flex-col gap-1">
        <span className="text-ink-muted">{t("arrConnectionTools.itsPathsReadHereAs")}</span>
        {rewrites.map((entry, index) => (
          <div key={`${index}-${entry.from}-${entry.to}`} className="flex items-center gap-1">
            <input className={input} defaultValue={entry.from} aria-label={t("arrConnectionTools.pathInTheArr")}
              onBlur={(event) => event.target.value !== entry.from && change({ path_rewrites: rewrites.map((old, i) => (i === index ? { ...old, from: event.target.value } : old)) })} />
            <span className="text-ink-muted">→</span>
            <input className={input} defaultValue={entry.to} aria-label={t("arrConnectionTools.pathHere")}
              onBlur={(event) => event.target.value !== entry.to && change({ path_rewrites: rewrites.map((old, i) => (i === index ? { ...old, to: event.target.value } : old)) })} />
            <button type="button" className={button} onClick={() => change({ path_rewrites: rewrites.filter((_, i) => i !== index) })}>{t("mediaServers.removePair")}</button>
          </div>
        ))}
        <button type="button" className={button} disabled={!current}
          onClick={() => change({ path_rewrites: [...rewrites, { from: "/", to: "/" }] })}>
          {t("arrConnectionTools.addAPath")}
        </button>
      </div>
      <div className="flex flex-col gap-1">
        <span className="text-ink-muted">{t("arrConnectionTools.rootLibrariesHint")}</span>
        {rootLibraries.map((entry, index) => (
          <div key={`${index}-${entry.root}`} className="flex items-center gap-1">
            <input className={input} defaultValue={entry.root} aria-label={t("arrConnectionTools.rootInTheArr")}
              onBlur={(event) => event.target.value !== entry.root && change({ root_libraries: rootLibraries.map((old, i) => (i === index ? { ...old, root: event.target.value } : old)) })} />
            <span className="text-ink-muted">→</span>
            <select
              className={input}
              value={entry.library_id}
              aria-label={t("arrConnectionTools.libraryForTheRoot")}
              disabled={save.isPending}
              onChange={(event) => change({ root_libraries: rootLibraries.map((old, i) => (i === index ? { ...old, library_id: Number(event.target.value) } : old)) })}
            >
              {(libraries.data ?? []).map((library) => (
                <option key={library.id} value={library.id}>{libraryLabel(library)}</option>
              ))}
            </select>
            <button type="button" className={button} onClick={() => change({ root_libraries: rootLibraries.filter((_, i) => i !== index) })}>{t("arrConnectionTools.removeRootLibrary")}</button>
          </div>
        ))}
        <button type="button" className={button} disabled={!current || (libraries.data ?? []).length === 0}
          onClick={() => change({ root_libraries: [...rootLibraries, { root: "/", library_id: (libraries.data ?? [])[0]?.id ?? 0 }] })}>
          {t("arrConnectionTools.addRootLibrary")}
        </button>
      </div>
      <label className="flex items-center gap-1.5" title={t("arrConnectionTools.pullEveryHourOtherwise")}>
        <input type="checkbox" checked={current?.automatic === true} disabled={!current || save.isPending}
          onChange={(event) => change({ automatic: event.target.checked })} />
        {t("arrConnectionTools.pullAutomatically")}
      </label>
      <button type="button" disabled={!current || pull.isPending} onClick={() => pull.mutate()} className={button}>
        {pull.isPending ? t("renamePlanner.starting") : t("arrConnectionTools.pullNow")}
      </button>
      {pull.isSuccess && <p className="text-ink-muted">{t("arrConnectionTools.startedProgressAndResult")}</p>}
      {pull.isError && <p className="text-danger">{(pull.error as { detail?: string }).detail ?? t("arrConnectionTools.thePullCouldNotStart")}</p>}
      {save.isError && <p className="text-danger">{(save.error as { detail?: string }).detail ?? t("common.saveFailed")}</p>}
    </section>
  );
}
