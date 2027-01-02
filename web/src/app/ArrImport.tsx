import { SignInFields, signsIn } from "./AppSecret";
import { useState } from "react";
import { PageHeader } from "@/ui/PageHeader";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronDown, ChevronRight, Pencil, RefreshCw, RotateCcw } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t } from "@/lib/i18n";
import { useCategories } from "@/lib/resources";
import { useLibraryLabel } from "@/lib/libraryLabel";
import { Button } from "@/ui/Button";
import { RemoveButton } from "@/ui/RemoveButton";
import { inputStyle, labelStyle, addFormStyle } from "@/ui/form";

import { ArrConnectionTools } from "./ArrConnectionTools";
import { ArrSyncOptions } from "./ArrSyncOptions";
import { SafeModeBanner } from "./SafeModeBanner";
import { CONNECT_APPS } from "./setup/ConnectStep";
import { Failed } from "@/ui/Failed";

type ArrInstance = components["schemas"]["ArrInstance"];
type ArrApp = components["schemas"]["ArrApp"];
type ArrImportRun = components["schemas"]["ArrImportRun"];

/** A connection feeds libraries of its own media type only: Readarr also fills audiobook libraries, Prowlarr none. */
function librariesOfApp(app: ArrApp, mediaType: string): boolean {
  const own = CONNECT_APPS.find((entry) => entry.app === app)?.mediaType;
  return own === undefined || own === mediaType || ((app === "readarr" || app === "chaptarr") && mediaType === "audiobook");
}

const APPS: readonly ArrApp[] = ["lidarr", "prowlarr", "sonarr", "radarr", "readarr", "chaptarr", "whisparr", "kapowarr", "mylar3", "comicarr"];

/** The *Arr connections (ADR-52): each imports over the app's own REST API, matching items by their provider ids. */
export function ArrImport() {
  const queryClient = useQueryClient();
  const [expanded, setExpanded] = useState<number | null>(null);

  const instances = useQuery({
    queryKey: ["arr-instances"],
    queryFn: () => ok(api.GET("/arr/instances")),
    refetchInterval: (query) => (query.state.data?.some((instance) => instance.push_running) ? 2000 : false),
  });

  const categories = useCategories();

  const invalidate = () => queryClient.invalidateQueries({ queryKey: ["arr-instances"] });

  const remove = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (id: number) => {
      await ok(api.DELETE("/arr/instances/{id}", { params: { path: { id } } }));
    },
    onSuccess: invalidate,
  });

  return (
    <div className="page-body flex h-full flex-col gap-4 overflow-y-auto">
      <header className="flex flex-col gap-1">
        <PageHeader title={t("arrImport.arr")} />
        <p className="text-sm leading-relaxed text-ink-muted">{t("arrImport.intro")}</p>
      </header>

      {instances.isLoading && <p className="text-sm text-ink-muted">{t("mediaServers.loading")}</p>}
      {instances.error !== null && <p className="text-sm text-danger">{t("arrImport.connectionsCouldNotBe")}</p>}

      {instances.data && instances.data.length > 0 ? (
        <ul className="flex flex-col gap-2">
          {instances.data.map((instance) => (
            <InstanceCard
              key={instance.id}
              instance={instance}
              categoryName={categories.data?.find((c) => c.id === instance.category_id)?.name}
              expanded={expanded === instance.id}
              onToggleExpanded={() => setExpanded(expanded === instance.id ? null : instance.id)}
              onRemove={() => remove.mutate(instance.id)}
              onChanged={invalidate}
              busy={remove.isPending}
            />
          ))}
        </ul>
      ) : (
        instances.data && (
          <p className="rounded-lg border border-border-subtle bg-surface p-3 text-sm text-ink-muted">
            {t("arrImport.noConnectionIsConfigured")}
          </p>
        )
      )}

      {remove.isError && <Failed error={remove.error}>{t("arrImport.thatConnectionCouldNot")}</Failed>}

      <AddInstance categories={categories.data ?? []} onAdded={invalidate} />
    </div>
  );
}

function InstanceCard({
  instance,
  categoryName,
  expanded,
  onToggleExpanded,
  onRemove,
  onChanged,
  busy,
}: {
  instance: ArrInstance;
  categoryName: string | undefined;
  expanded: boolean;
  onToggleExpanded: () => void;
  onRemove: () => void;
  onChanged: () => void;
  busy: boolean;
}) {
  const queryClient = useQueryClient();
  // An import starts from its options (2026-09-30); the run it started is shown until the next.
  const [choosing, setChoosing] = useState(false);
  const [started, setStarted] = useState<ArrImportRun | null>(null);
  const [editing, setEditing] = useState(false);

  return (
    <li className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-3">
      <div className="flex flex-wrap items-center gap-2">
        <button
          type="button"
          aria-label={expanded ? t("arrImport.collapseHistory") : t("arrImport.showHistory")}
          onClick={onToggleExpanded}
          className="p-0.5 text-ink-muted hover:text-ink focus-visible:outline-2
                     focus-visible:outline-offset-2 focus-visible:outline-accent"
        >
          {expanded ? <ChevronDown className="size-3.5" /> : <ChevronRight className="size-3.5" />}
        </button>
        <span className="rounded-full border border-border-subtle px-1.5 py-px text-[0.6875rem]
                         uppercase text-ink-muted">
          {instance.app}
        </span>
        <span className="font-medium">{instance.name}</span>
        <span className="truncate font-mono text-xs text-ink-muted">{instance.base_url}</span>
        {categoryName && (
          <span className="rounded-full border border-border-subtle px-1.5 py-px text-[0.6875rem] text-ink-muted">
            {categoryName}
          </span>
        )}
        {!instance.enabled && (
          <span className="rounded-full border border-border-subtle px-1.5 py-px text-[0.6875rem] text-ink-muted">
            {t("arrImport.disabled")}
          </span>
        )}
        {instance.last_sync_error && (
          <span
            className="rounded-full border border-danger px-1.5 py-px text-[0.6875rem] text-danger"
            title={instance.last_sync_error}
          >
            {t("arrImport.lastSyncFailed")}
          </span>
        )}

        {instance.app !== "prowlarr" && (
        <button
          type="button"
          onClick={() => setChoosing(!choosing)}
          className="ml-auto flex shrink-0 items-center gap-1 rounded-md border border-border-subtle
                     px-2 py-1 text-xs text-ink-muted hover:text-ink disabled:opacity-50
                     focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
        >
          <RefreshCw aria-hidden className="size-3.5" />
          {t("arrImport.import")}
        </button>
        )}
        <button
          type="button"
          aria-label={t("arrImport.edit", { name: instance.name })}
          title={t("arrImport.changeThisConnectionS")}
          onClick={() => setEditing(!editing)}
          className={`${instance.app === "prowlarr" ? "ml-auto " : ""}flex shrink-0 items-center gap-1 rounded-md border border-border-subtle px-2 py-1 text-xs text-ink-muted hover:text-ink focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent`}
        >
          <Pencil aria-hidden className="size-3.5" />
          {t("mediaServers.edit")}
        </button>
        <RemoveButton
          aria-label={t("arrImport.remove", { name: instance.name })}
          confirm={{ title: t("arrImport.removeThisConnection"), body: t("arrImport.removesTheConnectionAndItsStored", { name: instance.name }) }}
          onClick={onRemove}
          disabled={busy}
          className="shrink-0"
        />
      </div>

      {editing && (
        <EditInstance
          instance={instance}
          onDone={() => {
            setEditing(false);
            onChanged();
          }}
        />
      )}
      {choosing && (
        <ArrSyncOptions
          instance={instance}
          onCancel={() => setChoosing(false)}
          onStarted={(run) => {
            setChoosing(false);
            setStarted(run);
            onChanged();
            void queryClient.invalidateQueries({ queryKey: ["arr-imports", instance.id] });
          }}
        />
      )}
      {started && <RunSummary run={started} />}

      <ArrConnectionTools instanceId={instance.id} app={instance.app} />
      {instance.app !== "prowlarr" && instance.app !== "kapowarr" && instance.app !== "mylar3" && <PushMonitoring instance={instance} onChanged={onChanged} />}
      {(instance.app === "whisparr" || instance.app === "radarr") && <SyncPeople instance={instance} onChanged={onChanged} />}

      {expanded && <InstanceHistory instanceId={instance.id} />}
    </li>
  );
}

/** The connection's own facts; the API key is replaced only when a new one is typed. */
function EditInstance({ instance, onDone }: { instance: ArrInstance; onDone: () => void }) {
  const categories = useCategories();
  const libraryLabel = useLibraryLabel();
  const [name, setName] = useState(instance.name);
  const [baseUrl, setBaseUrl] = useState(instance.base_url);
  const [apiKey, setApiKey] = useState("");
  const [categoryId, setCategoryId] = useState(instance.category_id ? String(instance.category_id) : "");
  const [enabled, setEnabled] = useState(instance.enabled);
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      await ok(api.PATCH("/arr/instances/{id}", {
        params: { path: { id: instance.id } },
        body: {
          name,
          base_url: baseUrl,
          category_id: categoryId ? Number(categoryId) : undefined,
          enabled,
          push_monitoring: instance.push_monitoring,
        },
      }));
      if (apiKey.trim()) await ok(api.POST("/arr/instances/{id}/apikey", { params: { path: { id: instance.id } }, body: { api_key: apiKey.trim() } }));
    },
    onSuccess: onDone,
  });
  return (
    <form
      className={addFormStyle}
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate();
      }}
    >
      <label className="flex min-w-32 flex-col gap-1 text-xs text-ink-muted">
        {t("mediaServers.name")}
        <input className={inputStyle} value={name} autoComplete="off" onChange={(event) => setName(event.target.value)} />
      </label>
      <label className="flex min-w-48 flex-1 flex-col gap-1 text-xs text-ink-muted">
        {t("indexers.baseUrl")}
        <input className={inputStyle} value={baseUrl} autoComplete="off" onChange={(event) => setBaseUrl(event.target.value)} />
      </label>
      {signsIn(instance.app) ? (
        <SignInFields onChange={setApiKey} className={inputStyle} labelClassName="flex min-w-40 flex-col gap-1 text-xs text-ink-muted" />
      ) : (
        <label className="flex min-w-40 flex-col gap-1 text-xs text-ink-muted">
          {t("arrImport.newApiKey")}
          <input className={inputStyle} type="password" value={apiKey} placeholder={t("arrImport.unchanged")} autoComplete="off" onChange={(event) => setApiKey(event.target.value)} />
        </label>
      )}
      <label className={labelStyle}>
        {t("addDialog.library")}
        <select className={inputStyle} value={categoryId} onChange={(event) => setCategoryId(event.target.value)}>
          <option value="">{t("arrImport.matchByRootFolder")}</option>
          {(categories.data ?? []).filter((category) => librariesOfApp(instance.app, category.media_type)).map((category) => (
            <option key={category.id} value={category.id}>
              {libraryLabel(category)}
            </option>
          ))}
        </select>
      </label>
      <label className="flex items-center gap-1.5 text-xs text-ink-muted">
        <input type="checkbox" checked={enabled} onChange={(event) => setEnabled(event.target.checked)} />
        {t("importLists.enabled")}
      </label>
      <Button variant="primary" type="submit" disabled={!name.trim() || !baseUrl.trim() || save.isPending}>
        {save.isPending ? t("categories.saving") : t("mediaServers.save")}
      </Button>
      <Button type="button" onClick={onDone}>
        {t("mediaServers.cancel")}
      </Button>
      {save.isError && <p className="w-full text-xs text-danger">{(save.error as { detail?: string }).detail ?? t("arrImport.thatConnectionCouldNotBe")}</p>}
    </form>
  );
}

/** Whether performers, studios or person lists of this connection are kept in step with follows. */
function SyncPeople({ instance, onChanged }: { instance: ArrInstance; onChanged: () => void }) {
  const toggle = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (on: boolean) => {
      await ok(api.PATCH("/arr/instances/{id}", {
        params: { path: { id: instance.id } },
        body: { name: instance.name, base_url: instance.base_url, category_id: instance.category_id, enabled: instance.enabled, sync_people: on },
      }));
    },
    onSuccess: onChanged,
  });
  const radarr = instance.app === "radarr";
  return (
    <div className="flex flex-wrap items-center gap-2 text-xs text-ink-muted">
      <label className="flex items-center gap-1.5">
        <input type="checkbox" checked={instance.sync_people === true} disabled={toggle.isPending} onChange={(event) => toggle.mutate(event.target.checked)} />
        <span>{t(radarr ? "arrImport.syncPersonLists" : "arrImport.syncPeople")}</span>
      </label>
      <span>{t(radarr ? "arrImport.syncPersonListsHelp" : "arrImport.syncPeopleHelp")}</span>
      {toggle.isError && <span className="text-danger">{(toggle.error as { detail?: string }).detail ?? t("setup.test.other")}</span>}
    </div>
  );
}

/** Whether this connection sends the monitoring of what an import brought in back to its *Arr, and a send now. */
function PushMonitoring({ instance, onChanged }: { instance: ArrInstance; onChanged: () => void }) {
  const toggle = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (on: boolean) => {
      await ok(api.PATCH("/arr/instances/{id}", {
        params: { path: { id: instance.id } },
        body: { name: instance.name, base_url: instance.base_url, category_id: instance.category_id, enabled: instance.enabled, push_monitoring: on },
      }));
    },
    onSuccess: onChanged,
  });
  const send = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/arr/instances/{id}/push", { params: { path: { id: instance.id } } })),
    onSuccess: onChanged,
  });
  const result = instance.last_push;
  const sending = send.isPending || instance.push_running === true;
  const on = instance.push_monitoring === true;
  return (
    <div className="flex flex-wrap items-center gap-2 text-xs text-ink-muted">
      <SafeModeBanner />
      <label className="flex items-center gap-1.5">
        <input type="checkbox" checked={on} disabled={toggle.isPending} onChange={(event) => toggle.mutate(event.target.checked)} />
        <span title={t("arrImport.writeTheMonitoredFlagOfWhat", { name: instance.name })}>{t("arrImport.sendBack")}</span>
      </label>
      <span>{t("arrImport.onlyItemsAnImportBrought")}</span>
      {on && (
        <button type="button" disabled={sending} onClick={() => send.mutate()}
          className="rounded-md border border-border-subtle px-2 py-1 hover:text-ink disabled:opacity-50">
          {sending ? t("arrImport.sending") : t("arrImport.sendNow")}
        </button>
      )}
      {on && instance.last_pushed_at && <span>{t("arrImport.lastSentLastPushedAt", { last_pushed_at: new Date(instance.last_pushed_at).toLocaleString() })}</span>}
      {result?.error && !sending && <span className="text-danger">{result.error}</span>}
      {result && !sending && (
        <span>
          {t("arrImport.comparedChangedThere", { checked: result.checked, changed: result.changed })}
          {result.unknown > 0 && t("arrImport.leftAloneSolarrHoldsNothingWanted", { unknown: result.unknown })}.
        </span>
      )}
      {(toggle.isError || send.isError) && <span className="text-danger">{((send.error ?? toggle.error) as { detail?: string })?.detail ?? t("setup.test.other")}</span>}
    </div>
  );
}

/** One run's live state: progress while it walks, then its counts, errors and notes; polls until it ends. */
export function ArrRunStatus({ runId }: { runId: number }) {
  const detail = useQuery({
    queryKey: ["arr-import", runId],
    // Only the run is shown here, so one item is as few as a page holds.
    queryFn: () => ok(api.GET("/arr/imports/{id}", { params: { path: { id: runId }, query: { limit: 1 } } })),
    refetchInterval: (query) => (query.state.data?.run.state === "RUNNING" ? 2000 : false),
  });
  if (!detail.data) return null;
  return <RunSummary run={detail.data.run} />;
}

function RunSummary({ run }: { run: ArrImportRun }) {
  if (run.state === "RUNNING") {
    return (
      <p className="rounded-md bg-canvas px-2 py-1.5 text-xs text-ink-muted">
        {t("arrImport.aRealLibraryTakesAWhile", { value: run.artists_total
          ? t("arrImport.walking", { what: t(`arrImport.walk.${run.app}`), done: Math.min((run.artists_done ?? 0) + 1, run.artists_total), total: run.artists_total })
          : run.authors_total
            ? t("arrImport.readingList", { done: run.authors_done ?? 0, total: run.authors_total })
            : t("arrImport.readingTheList") })}
      </p>
    );
  }
  return (
    <div className="rounded-md bg-canvas px-2 py-1.5 text-xs text-ink-muted">
      {run.state === "DONE" && (run.app === "sonarr" || run.app === "radarr" || run.app === "readarr" || run.app === "chaptarr" || run.app === "whisparr" || run.app === "kapowarr" || run.app === "mylar3" || run.app === "comicarr") ? (
        <>
          {t("arrImport.added", { count: run.artists_created, what: t(`arrImport.added.${run.app}`), matched: run.artists_matched })}
          {run.items_parked > 0 ? t("arrImport.notHere", { items_parked: run.items_parked }) : ""}
        </>
      ) : run.state === "DONE" ? (
        <>
          {t("arrImport.artistAddedMatchedAlbumAddedMatched", { artists_created: run.artists_created, artists_matched: run.artists_matched, albums_created: run.albums_created, albums_matched: run.albums_matched })}
        </>
      ) : (
        <span className="text-danger">{run.state}</span>
      )}
      {run.error && <span className="block text-danger">{run.error}</span>}
      {run.notes && run.notes.length > 0 && <RunNotes notes={run.notes} />}
    </div>
  );
}

function InstanceHistory({ instanceId }: { instanceId: number }) {
  const queryClient = useQueryClient();
  const runs = useQuery({
    queryKey: ["arr-imports", instanceId],
    queryFn: () => ok(api.GET("/arr/imports", { params: { query: { instance_id: instanceId } } })),
    // Sync starts in the background and can take minutes over a real
    // library (POST /arr/instances/{id}/sync's own doc comment) -- poll
    // while anything is still RUNNING, stop once nothing is.
    refetchInterval: (query) =>
      query.state.data?.some((run) => run.state === "RUNNING") ? 3000 : false,
  });

  const revert = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (id: number) => {
      await ok(api.POST("/arr/imports/{id}/revert", { params: { path: { id } } }));
    },
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["arr-imports", instanceId] }),
  });

  return (
    <div className="border-t border-border-subtle pt-2">
      {runs.isLoading && <p className="text-xs text-ink-muted">{t("downloadFolders.reading")}</p>}
      {runs.error !== null && <p className="text-xs text-danger">{t("history.readFailed")}</p>}
      {runs.data && runs.data.length === 0 && <p className="text-xs text-ink-muted">{t("arrImport.noRunYet")}</p>}
      {runs.data && runs.data.length > 0 && (
        <ul className="flex flex-col gap-1">
          {runs.data.map((run) => (
            <li key={run.id} className="flex items-center gap-2 text-xs text-ink-muted">
              <span className="w-16 shrink-0">{run.state}</span>
              <span>{new Date(run.started_at).toLocaleString()}</span>
              <span className="ml-auto">
                {t("arrImport.createdMatched", { value: run.state === "RUNNING" && run.artists_total ? t("arrImport.artistOf", { artists_done: run.artists_done ?? 0, artists_total: run.artists_total }) : "", artists_created: run.artists_created + run.albums_created, artists_matched: run.artists_matched + run.albums_matched })}
              </span>
              {run.state === "DONE" && (
                <button
                  type="button"
                  aria-label={t("arrImport.revertRun", { id: run.id })}
                  onClick={() => revert.mutate(run.id)}
                  disabled={revert.isPending}
                  className="shrink-0 rounded-md border border-border-subtle p-1 text-ink-muted
                             hover:text-danger disabled:opacity-50 focus-visible:outline-2
                             focus-visible:outline-offset-2 focus-visible:outline-accent"
                >
                  <RotateCcw aria-hidden className="size-3" />
                </button>
              )}
              {run.state === "REVERTED" && <span className="shrink-0">{t("arrImport.reverted")}</span>}
            </li>
          ))}
        </ul>
      )}
      {revert.isError && <Failed error={revert.error}>{t("arrImport.thatRunCouldNot")}</Failed>}
    </div>
  );
}

function AddInstance({
  categories,
  onAdded,
}: {
  categories: readonly { id: number; name: string; media_type: string }[];
  onAdded: () => void;
}) {
  const libraryLabel = useLibraryLabel();
  const [app, setApp] = useState<ArrApp>("lidarr");
  const [name, setName] = useState("");
  const [baseUrl, setBaseUrl] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [categoryId, setCategoryId] = useState("");
  const [pushMonitoring, setPushMonitoring] = useState(false);

  const create = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      await ok(api.POST("/arr/instances", {
        body: {
          app,
          name,
          base_url: baseUrl,
          api_key: apiKey,
          category_id: categoryId ? Number(categoryId) : undefined,
          enabled: true,
          push_monitoring: pushMonitoring,
        },
      }));
    },
    onSuccess: () => {
      setName("");
      setBaseUrl("");
      setApiKey("");
      setCategoryId("");
      onAdded();
    },
  });

  return (
    <form
      className={addFormStyle}
      onSubmit={(event) => {
        event.preventDefault();
        create.mutate();
      }}
    >
      <label className={labelStyle}>
        {t("arrImport.app")}
        <select className={inputStyle} value={app} onChange={(event) => {
          setApp(event.target.value as ArrApp);
          // The library chosen for the other app is not offered for this one.
          setCategoryId("");
          // A key typed for one app is not another's.
          setApiKey("");
        }}>
          {APPS.map((value) => (
            <option key={value} value={value}>
              {value}
            </option>
          ))}
        </select>
      </label>
      <label className="flex min-w-32 flex-col gap-1 text-xs text-ink-muted">
        {t("mediaServers.name")}
        <input
          className={inputStyle}
          value={name}
          placeholder={t("arrImport.homeLidarr")}
          autoComplete="off"
          onChange={(event) => setName(event.target.value)}
        />
      </label>
      <label className="flex min-w-48 flex-1 flex-col gap-1 text-xs text-ink-muted">
        {t("indexers.baseUrl")}
        <input
          className={inputStyle}
          value={baseUrl}
          placeholder="http://lidarr:8686"
          autoComplete="off"
          onChange={(event) => setBaseUrl(event.target.value)}
        />
      </label>
      {signsIn(app) ? (
        <SignInFields onChange={setApiKey} className={inputStyle} labelClassName="flex min-w-40 flex-col gap-1 text-xs text-ink-muted" />
      ) : (
        <label className="flex min-w-40 flex-col gap-1 text-xs text-ink-muted">
          {t("setup.connect.key")}
          <input className={inputStyle} type="password" value={apiKey} autoComplete="off" onChange={(event) => setApiKey(event.target.value)} />
        </label>
      )}
      <label className={labelStyle}>
        {t("addDialog.library")}
        <select className={inputStyle} value={categoryId} onChange={(event) => setCategoryId(event.target.value)}>
          <option value="">{t("arrImport.matchByRootFolder")}</option>
          {categories.filter((category) => librariesOfApp(app, category.media_type)).map((category) => (
            <option key={category.id} value={category.id}>
              {libraryLabel(category)}
            </option>
          ))}
        </select>
      </label>
      <label className="flex items-center gap-1.5 text-xs text-ink-muted">
        <input type="checkbox" checked={pushMonitoring} onChange={(event) => setPushMonitoring(event.target.checked)} />
        {t("arrImport.sendMonitoringBack")}
      </label>
      <Button
        variant="primary"
        type="submit"
        disabled={!name.trim() || !baseUrl.trim() || !apiKey.trim() || create.isPending}
      >
        {create.isPending ? t("indexers.connecting") : t("indexers.connect")}
      </Button>
      {create.isError && (
        <p className="w-full text-xs text-danger">{(create.error as { detail?: string }).detail ?? t("arrImport.thatConnectionCouldNot2")}</p>
      )}
    </form>
  );
}

/** What an import leaves for the person to do, apart from what failed. */
export function RunNotes({ notes }: { notes: string[] }) {
  return (
    <ul aria-label={t("arrImport.notes")} className="mt-1 list-disc pl-5 text-ink-muted">
      {notes.map((note) => (
        <li key={note}>{note}</li>
      ))}
    </ul>
  );
}
