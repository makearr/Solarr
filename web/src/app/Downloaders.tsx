import { t } from "@/lib/i18n";
import { PathPicker } from "./PathPicker";
import { PageHeader } from "@/ui/PageHeader";
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import { fieldOptions, fieldValues, kindSecret, missingFields, newLabel, type FieldValues } from "@/lib/downloaderKinds";
import { missingIndexer } from "@/lib/indexerCatalog";
import { useDownloaderKinds, useDownloadFolders, useIndexerKinds } from "@/lib/resources";
import { OrphanCleanup } from "./OrphanCleanup";
import { samePath } from "@/lib/paths";
import { problemText } from "@/lib/useNotifications";
import { usePreference } from "@/lib/usePreference";
import type { components } from "@/api/schema";
import { Button } from "@/ui/Button";
import { RemoveButton } from "@/ui/RemoveButton";
import { inputStyle } from "@/ui/form";
import { Failed } from "@/ui/Failed";
import { HelpTip } from "@/ui/HelpTip";
import { addTwin, PAIRED_IMPL, TWIN_IMPL, twinName, twinOf, withoutTwins } from "./rdownloader";

type Downloader = components["schemas"]["Downloader"];
type DownloaderKind = components["schemas"]["DownloaderKind"];

type ConnectionTestResult = components["schemas"]["ConnectionTestResult"];


/** Stage 5, ADR-46/57: download clients, every kind /downloaders/schema offers (Sonarr's and Lidarr's list); none is
 *  configured until the person adds it. */
export function Downloaders() {
  const queryClient = useQueryClient();
  const kinds = useDownloaderKinds();
  const kindOf = (impl: string) => kinds.data?.find((kind) => kind.impl === impl);
  const indexerKinds = useIndexerKinds();
  const indexers = useQuery({ queryKey: ["indexers"], queryFn: () => ok(api.GET("/indexers")) });
  const [dismissed, setDismissed] = usePreference<string[]>("companion.dismissed", []);
  const addCompanion = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (id: number) => ok(api.POST("/downloaders/{id}/companion", { params: { path: { id } } })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["indexers"] }),
  });

  const downloaders = useQuery({
    queryKey: ["downloaders"],
    queryFn: () => ok(api.GET("/downloaders")),
  });

  const speeds = useQuery({ queryKey: ["downloaders", "speeds"], queryFn: () => ok(api.GET("/downloaders/speeds")) });
  const speedOf = (id: number) => speeds.data?.find((entry) => entry.downloader_id === id);

  const invalidate = () => queryClient.invalidateQueries({ queryKey: ["downloaders"] });

  const setEnabled = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (args: { downloader: Downloader; enabled: boolean }) => {
      await ok(api.PATCH("/downloaders/{id}", {
        params: { path: { id: args.downloader.id } },
        body: {
          name: args.downloader.name, impl: args.downloader.impl, base_url: args.downloader.base_url,
          protocol: args.downloader.protocol, enabled: args.enabled,
        },
      }));
    },
    onSuccess: invalidate,
  });

  const remove = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (id: number) => {
      await ok(api.DELETE("/downloaders/{id}", { params: { path: { id } } }));
    },
    onSuccess: invalidate,
  });

  const [editing, setEditing] = useState<number | null>(null);
  const [testResults, setTestResults] = useState<Record<number, ConnectionTestResult>>({});
  const test = useMutation({
    mutationFn: async (id: number) => {
      const run = async (one: number) => ok(api.POST("/downloaders/{id}/test", { params: { path: { id: one } } }));
      let result = await run(id);
      const row = downloaders.data?.find((one) => one.id === id);
      const twin = row && downloaders.data && twinOf(downloaders.data, row);
      // The pair is one client: the first of its two answers that fails is the answer.
      if (result.ok && twin) result = await run(twin.id);
      return { id, result };
    },
    onSuccess: ({ id, result }) => setTestResults((prev) => ({ ...prev, [id]: result })),
  });

  return (
    <div className="page-body flex h-full flex-col gap-4 overflow-y-auto">
      <header className="flex flex-col gap-1">
        <PageHeader title={t("pageTitle.downloadClients")} />
      </header>

      {downloaders.isLoading && <p className="text-sm text-ink-muted">{t("mediaServers.loading")}</p>}
      {downloaders.error !== null && <p className="text-sm text-danger">{t("downloaders.downloadClientsCouldNot")}</p>}

      {downloaders.data && downloaders.data.length > 0 ? (
        <ul className="flex flex-col gap-2">
          {withoutTwins(downloaders.data).map((downloader) => (
            <li
              key={downloader.id}
              className="flex flex-col gap-1 rounded-lg border border-border-subtle bg-surface p-3"
            >
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{downloader.name}</span>
                <span className="rounded-full border border-border-subtle px-1.5 py-px text-[0.6875rem] text-ink-muted">
                  {twinOf(downloaders.data, downloader) ? t("downloaders.rdownloader") : kindOf(downloader.impl)?.label ?? downloader.impl}
                </span>
                <span className="rounded-full border border-border-subtle px-1.5 py-px text-[0.6875rem] text-ink-muted">
                  {downloader.protocol}{twinOf(downloaders.data, downloader) && ` ${t("downloaders.plusTorrent")}`}
                </span>
                <span className="truncate font-mono text-xs text-ink-muted">{downloader.base_url}</span>
                <span className="ml-auto flex shrink-0 items-center gap-2 text-xs">
                  {kindOf(downloader.impl)?.secret_label !== undefined && (
                    <span
                      className={`rounded-full border px-1.5 py-px text-[0.6875rem] ${
                        downloader.credentials.has_value ? "border-border-subtle text-ink-muted" : "border-warn text-warn"
                      }`}
                    >
                      {downloader.credentials.has_value ? t("downloaders.credentialsSet") : t("downloaders.noCredentials")}
                    </span>
                  )}
                  <label className="flex items-center gap-1 text-ink-muted">
                    <input
                      type="checkbox"
                      checked={downloader.enabled}
                      disabled={setEnabled.isPending}
                      onChange={(event) => [downloader, twinOf(downloaders.data, downloader)].forEach((one) => one && setEnabled.mutate({ downloader: one, enabled: event.target.checked }))}
                    />
                    {t("downloaders.enabled")}
                  </label>
                  <button
                    type="button"
                    onClick={() => test.mutate(downloader.id)}
                    disabled={test.isPending}
                    className="rounded-md border border-border-subtle px-2 py-0.5 text-ink-muted hover:text-ink disabled:opacity-50"
                  >
                    {test.isPending && test.variables === downloader.id ? t("mediaServers.testing") : t("mediaServers.test")}
                  </button>
                  <RemoveButton
                    aria-label={t("downloaders.remove", { name: downloader.name })}
                    confirm={{ title: t("downloaders.removeThisDownloadClient"), body: t("downloaders.removesAndItsStoredCredentialsWhich", { name: downloader.name }) }}
                    onClick={() => [twinOf(downloaders.data, downloader), downloader].forEach((one) => one && remove.mutate(one.id))}
                    disabled={remove.isPending}
                  />
                </span>
              </div>
              <span className="flex items-center gap-2 text-xs text-ink-muted">
                {describeOptions(downloader.options, kindOf(downloader.impl))}
                {speedOf(downloader.id) && (
                  <span title={t("downloaders.averageOverTheLast")}>
                    {t("downloaders.overDownloads", { bytes_per_second: formatSpeed(speedOf(downloader.id)?.bytes_per_second ?? 0), downloads: speedOf(downloader.id)?.downloads ?? "" })}
                  </span>
                )}
                <button
                  type="button"
                  onClick={() => setEditing(editing === downloader.id ? null : downloader.id)}
                  className="rounded-md border border-border-subtle px-2 py-0.5 hover:text-ink"
                >{t("import.options")}</button>
              </span>
              {editing === downloader.id && (
                <ClientOptionsForm
                  downloader={downloader}
                  twin={twinOf(downloaders.data, downloader)}
                  kind={kindOf(downloader.impl)}
                  onDone={() => {
                    setEditing(null);
                    void invalidate();
                  }}
                />
              )}
              {(() => {
                const companion = missingIndexer(kindOf(downloader.impl), downloader.base_url, indexers.data ?? [], indexerKinds.data ?? []);
                const key = `downloader:${downloader.id}`;
                return companion && indexers.data && !dismissed.includes(key) && (
                  <span className="flex flex-wrap items-center gap-2 rounded-md border border-border-subtle p-2 text-xs text-ink-muted">
                    {t("downloaders.nothingSearchesCompanionForIt", { companion: companion.name })}
                    <button
                      type="button"
                      disabled={addCompanion.isPending}
                      onClick={() => addCompanion.mutate(downloader.id)}
                      className="rounded-md border border-border-subtle px-2 py-0.5 text-ink hover:border-accent disabled:opacity-50"
                    >
                      {t("downloaders.addTheCompanionIndexer", { companion: companion.name })}
                    </button>
                    <button type="button" onClick={() => setDismissed([...dismissed, key])} className="hover:text-ink">{t("downloaders.notNow")}</button>
                    {addCompanion.isError && <Failed error={addCompanion.error} inline className="text-danger">{t("indexers.itCouldNotBe")}</Failed>}
                  </span>
                );
              })()}
              {(() => {
                const result = testResults[downloader.id];
                return result && (
                  <span className={`text-xs ${result.ok ? "text-ok" : "text-danger"}`}>
                    {result.message}
                    {result.ok && result.download_folder && <AddReportedFolder path={result.download_folder} label={downloader.name} />}
                  </span>
                );
              })()}
            </li>
          ))}
        </ul>
      ) : (
        downloaders.data && (
          <p className="rounded-lg border border-border-subtle bg-surface p-3 text-sm text-ink-muted">
            {t("downloaders.noDownloadClientIs")}
          </p>
        )
      )}

      {(setEnabled.isError || remove.isError) && (
        <p className="text-xs text-danger">
          {((remove.error ?? setEnabled.error) as { detail?: string } | null)?.detail ?? t("mediaServers.refused")}
        </p>
      )}

      {downloaders.data && downloaders.data.length > 0 && <ReadyQueueLimitEditor />}

      {kinds.isError && <p className="text-xs text-danger">{t("downloaders.theKindsOfDownload")}</p>}
      {kinds.data && kinds.data.length > 0 && <AddDownloader kinds={kinds.data} onAdded={invalidate} />}
      {downloaders.data && downloaders.data.length > 0 && <OrphanCleanup />}
    </div>
  );
}

/** Offers the folder a tested client reported as a download folder, unless it already is one. */
function AddReportedFolder({ path, label }: { path: string; label: string }) {
  const queryClient = useQueryClient();
  const folders = useDownloadFolders();
  const add = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      const { error } = await api.POST("/downloadfolders", { body: { path, label, watch: false } });
      if (error) throw new Error((error as { detail?: string }).detail ?? t("indexers.itCouldNotBe"));
    },
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["downloadfolders"] }),
  });
  if (!folders.data || folders.data.some((folder) => samePath(folder.path, path))) return null;
  return (
    <button
      type="button"
      disabled={add.isPending}
      onClick={() => add.mutate()}
      title={t("downloaders.withoutItFinishedDownloads")}
      className="ml-2 rounded border border-border-subtle px-1.5 py-0.5 text-ink hover:bg-canvas"
    >
      {add.isError ? t("downloaders.couldNotAdd") : t("downloaders.addAsDownloadFolder")}
    </button>
  );
}

/** How many releases wait for a free download slot (ADR-57's ready queue). */
function ReadyQueueLimitEditor() {
  const queryClient = useQueryClient();
  const saved = useQuery({ queryKey: ["downloaders", "queue-limit"], queryFn: () => ok(api.GET("/downloaders/queue-limit")) });
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (limit: number) => ok(api.PUT("/downloaders/queue-limit", { body: { limit } })),
    onSuccess: () => queryClient.invalidateQueries({ queryKey: ["downloaders", "queue-limit"] }),
  });
  const [draft, setDraft] = useState<number | null>(null);
  if (!saved.data) return null;
  const current = draft ?? saved.data.limit;
  const dirty = draft !== null && draft !== saved.data.limit;
  return (
    <div className="flex flex-wrap items-center gap-2 text-xs text-ink-muted">
      <label className="flex items-center gap-1.5">
        {t("downloaders.holdAtMost")}
        <input
          type="number"
          min={1}
          max={10000}
          aria-label={t("downloaders.heldReleases")}
          value={current}
          disabled={save.isPending}
          onChange={(event) => setDraft(Math.max(1, Math.min(10000, Number(event.target.value) || 1)))}
          className={`${inputStyle} w-24`}
        />
        {t("downloaders.releasesWhileTheClientsAreFull")}
      </label>
      {dirty && (
        <Button type="button" disabled={save.isPending} onClick={() => save.mutate(current)}>{t("mediaServers.save")}</Button>
      )}
      {save.isError && <Failed error={save.error} inline className="text-danger">{t("importLists.refused")}</Failed>}
    </div>
  );
}

type DownloaderOptions = components["schemas"]["DownloaderOptions"];
type StallCleanup = components["schemas"]["StallCleanup"];

/** Lidarr's add dialog: every kind the server offers, a name already filled in, "Test" before "Add", and the client's
 *  own download folder offered as a download folder, at the path Solarr sees it if that differs. */
function AddDownloader({ kinds, onAdded }: { kinds: DownloaderKind[]; onAdded: () => void }) {
  const [impl, setImpl] = useState(kinds[0]?.impl ?? "");
  const kind = kinds.find((one) => one.impl === impl) ?? kinds[0];
  // Unset follows the kind: its label as the name, and whether it keeps what was imported.
  const [name, setName] = useState<string | null>(null);
  const paired = kind?.impl === PAIRED_IMPL;
  const shownName = name ?? (paired ? t("downloaders.rdownloader") : kind?.label ?? "");
  const [baseUrl, setBaseUrl] = useState("");
  const [credentials, setCredentials] = useState("");
  const [username, setUsername] = useState("");
  const secret = kindSecret(kind, username, credentials);
  const [fields, setFields] = useState<FieldValues>({});
  const [category, setCategory] = useState("");
  const [torrentCategory, setTorrentCategory] = useState("");
  const [removeChoice, setRemoveChoice] = useState<boolean | null>(null);
  const [importForeign, setImportForeign] = useState(false);
  const removeCompleted = removeChoice ?? !kind?.keeps_completed;
  const [maxQueued, setMaxQueued] = useState(DEFAULT_MAX_QUEUED);
  const [priority, setPriority] = useState(25);
  const [sendUser, setSendUser] = useState(true);
  const [sendRSS, setSendRSS] = useState(true);
  const [seedRatio, setSeedRatio] = useState("1");
  const [seedMinutes, setSeedMinutes] = useState("");
  const [seedBoth, setSeedBoth] = useState(false);
  const [addFolder, setAddFolder] = useState(true);
  const [localFolder, setLocalFolder] = useState("");
  const [addSearcher, setAddSearcher] = useState(false);
  const queryClient = useQueryClient();
  const folders = useDownloadFolders();
  const indexerKinds = useIndexerKinds();
  const searcher = indexerKinds.data?.find((one) => one.id === kind?.companion_indexer);
  const missing = missingFields(kind, fields);
  const reachable = kind !== undefined && (!kind.has_address || baseUrl.trim() !== "") && missing.length === 0;
  const address = kind?.has_address ? baseUrl : "";

  const test = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/downloaders/test", {
      body: {
        impl, base_url: address, credentials: secret || undefined,
        options: { category: category || undefined, ...fieldOptions(kind, fields) },
      },
    })),
    onSuccess: (result) => setLocalFolder(result.download_folder ?? ""),
  });
  const reported = test.data?.ok ? (test.data.download_folder ?? "") : "";

  const create = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      if (!kind) return undefined;
      // A folder the client names differently from Solarr is Lidarr's remote path mapping.
      const mapped = kind.has_address && reported !== "" && localFolder !== "" && localFolder !== reported;
      const options: DownloaderOptions = {
        category: category || undefined,
        remove_completed: removeCompleted,
        import_foreign: importForeign || undefined,
        max_queued: maxQueued,
        priority,
        always_send_user_grabs: sendUser,
        always_send_rss_grabs: sendRSS,
        seed_ratio: seeds(kind) && Number(seedRatio) > 0 ? Number(seedRatio) : undefined,
        seed_minutes: seeds(kind) && Number(seedMinutes) > 0 ? Math.round(Number(seedMinutes)) : undefined,
        seed_both: (seeds(kind) && seedBoth) || undefined,
        remote_path: mapped ? reported : undefined,
        local_path: mapped ? localFolder : undefined,
        ...fieldOptions(kind, fields),
      };
      // The folder first: a folder Solarr cannot see would leave a client that can never be imported from.
      let folderId: number | undefined;
      const known = (folders.data ?? []).some((folder) => samePath(folder.path, localFolder));
      if (addFolder && localFolder && !known) {
        const added = await api.POST("/downloadfolders", { body: { path: localFolder, label: shownName, watch: false } });
        if (added.error) {
          throw new Error(
            t("downloaders.solarrCannotSeeTheDownloadFolder", { detail: (added.error as { detail?: string }).detail ?? "" }),
          );
        }
        folderId = added.data?.id;
      }
      const body = { name: shownName, impl, base_url: address, protocol: kind.protocol, credentials: secret || undefined, enabled: true, options };
      const { data, error } = await api.POST("/downloaders", { body });
      if (error) {
        if (folderId !== undefined) await api.DELETE("/downloadfolders/{id}", { params: { path: { id: folderId } } });
        throw error;
      }
      if (paired && data) await addTwin(data, body, torrentCategory || category);
      if (searcher && addSearcher && data) {
        const companion = await api.POST("/downloaders/{id}/companion", { params: { path: { id: data.id } } });
        // Said, not thrown: the client is there, and the form kept for another try would add it twice.
        if (companion.error) return t("downloaders.theClientWasAddedTheIndexer", { name: searcher.name });
      }
      return undefined;
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["downloadfolders"] });
      void queryClient.invalidateQueries({ queryKey: ["indexers"] });
      setBaseUrl("");
      setCredentials("");
      setUsername("");
      setFields({});
      setAddSearcher(false);
      test.reset();
      onAdded();
    },
  });

  return (
    <form
      className="flex flex-col gap-3 rounded-lg border border-border-subtle bg-surface p-3"
      onSubmit={(event) => {
        event.preventDefault();
        create.mutate();
      }}
    >
      <div className="flex items-center gap-2">
        <h2 className="text-sm font-medium">{t("downloaders.add")}</h2>
        <select
          aria-label={t("downloaders.downloadClient")}
          value={impl}
          onChange={(event) => {
            setImpl(event.target.value);
            setName(null);
            setRemoveChoice(null);
            setFields({});
            test.reset();
          }}
          className={inputStyle}
        >
          {(["usenet", "torrent", "ddl"] as const).map((protocol) => (
            <optgroup key={protocol} label={PROTOCOL_LABELS[protocol]}>
              {kinds.filter((one) => one.protocol === protocol && one.impl !== TWIN_IMPL).map((one) => (
                <option key={one.impl} value={one.impl}>{one.impl === PAIRED_IMPL ? t("downloaders.rdownloader") : one.label}</option>
              ))}
            </optgroup>
          ))}
        </select>
      </div>
      <div className="flex flex-wrap items-end gap-2">
        <label className="flex min-w-32 flex-col gap-1 text-xs text-ink-muted">
          {t("mediaServers.name")}
          <input className={inputStyle} value={shownName} autoComplete="off" onChange={(event) => setName(event.target.value)} />
        </label>
        {kind?.has_address && (
          <label className="flex min-w-48 flex-1 flex-col gap-1 text-xs text-ink-muted">
            {t("mediaServers.address")}
            <input
              className={inputStyle}
              value={baseUrl}
              placeholder={kind.address_placeholder}
              autoComplete="off"
              onChange={(event) => setBaseUrl(event.target.value)}
            />
          </label>
        )}
        {kind?.user_name && (
          <label className="flex min-w-32 flex-col gap-1 text-xs text-ink-muted">
            {t("mediaServers.username")}
            <input className={inputStyle} value={username} autoComplete="off" placeholder={t("downloaders.emptyIfItLetsThisHost")} onChange={(event) => setUsername(event.target.value)} />
          </label>
        )}
        {kind?.secret_label && (
          <label className="flex min-w-40 flex-col gap-1 text-xs text-ink-muted">
            {kind.secret_label}
            <input className={inputStyle} type="password" value={credentials} autoComplete="off" onChange={(event) => setCredentials(event.target.value)} />
          </label>
        )}
      </div>
      <KindFields kind={kind} values={fields} onChange={setFields} />
      {paired && <TorrentCategory value={torrentCategory} onChange={setTorrentCategory} />}
      <OptionFields
        categories={kind?.categories ?? false}
        category={category}
        onCategory={setCategory}
        removeCompleted={removeCompleted}
        onRemoveCompleted={setRemoveChoice}
        importForeign={importForeign}
        onImportForeign={setImportForeign}
        maxQueued={maxQueued}
        onMaxQueued={setMaxQueued}
        priority={priority}
        onPriority={setPriority}
        sendUser={sendUser}
        onSendUser={setSendUser}
        sendRSS={sendRSS}
        onSendRSS={setSendRSS}
        seed={seeds(kind) ? { ratio: seedRatio, onRatio: setSeedRatio, minutes: seedMinutes, onMinutes: setSeedMinutes, both: seedBoth, onBoth: setSeedBoth } : undefined}
      />
      {searcher && (
        <label className="flex items-center gap-2 text-xs text-ink-muted">
          <input type="checkbox" checked={addSearcher} onChange={(event) => setAddSearcher(event.target.checked)} />
          {t("downloaders.alsoSearchSearcherThroughIt", { searcher: searcher.name })}
        </label>
      )}
      {missing.length > 0 && <p className="text-xs text-ink-muted">{t("downloaders.stillNeededMissing", { missing: missing.join(", ") })}</p>}
      {test.data && (
        <p className={`text-xs ${test.data.ok ? "text-ok" : "text-danger"}`}>{test.data.message}</p>
      )}
      {test.isError && <Failed error={test.error}>{t("indexerCatalog.theTestCouldNot")}</Failed>}
      {reported !== "" && (
        <div className="flex flex-wrap items-end gap-2 text-xs">
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={addFolder} onChange={(event) => setAddFolder(event.target.checked)} />
            {t("downloaders.alsoAddItsDownload")}
          </label>
          {addFolder && (
            <label className="flex min-w-64 flex-1 flex-col gap-1 text-ink-muted">
              {t("downloaders.solarrSeesReportedAt", { reported })}
              <input className={inputStyle} value={localFolder} onChange={(event) => setLocalFolder(event.target.value)} />
            </label>
          )}
        </div>
      )}
      <div className="flex gap-2">
        <button
          type="button"
          disabled={!reachable || test.isPending}
          onClick={() => test.mutate()}
          className="rounded-md border border-border-subtle px-3 py-1.5 text-sm text-ink-muted hover:text-ink disabled:opacity-50"
        >
          {test.isPending ? t("mediaServers.testing") : t("mediaServers.test")}
        </button>
        <Button
          variant="primary"
          type="submit"
          disabled={!shownName.trim() || !reachable || create.isPending || seedMissing(kind, removeCompleted, seedRatio, seedMinutes)}
        >
          {create.isPending ? t("addDialog.adding") : t("coverage.addRange")}
        </Button>
      </div>
      {create.isError && (
        <p className="text-xs text-danger">{problemText(create.error)}</p>
      )}
      {create.data && <p className="text-xs text-warn">{create.data}</p>}
    </form>
  );
}

const PROTOCOL_LABELS = { usenet: t("downloaders.usenet"), torrent: t("downloaders.torrent"), ddl: t("downloaders.directDownload") } as const;

/** Seed limits need a client that reports how much a torrent has shared and for how long. */
function seedMissing(kind: DownloaderKind | undefined, removeCompleted: boolean, ratio: string, minutes: string): boolean {
  return seeds(kind) && removeCompleted && !(Number(ratio) > 0 || Number(minutes) > 0);
}

function seeds(kind: DownloaderKind | undefined): boolean {
  return kind !== undefined && kind.protocol === "torrent" && kind.keeps_completed && kind.has_address;
}

/** A kind's own settings beyond the shared ones: an RPC path, a blackhole's folders. */
function KindFields({ kind, values, onChange }: { kind: DownloaderKind | undefined; values: FieldValues; onChange: (values: FieldValues) => void }) {
  if (!kind || kind.fields.length === 0) return null;
  return (
    <div className="flex flex-wrap items-end gap-3 text-xs">
      {kind.fields.map((field) =>
        field.kind === "bool" ? (
          <label key={field.key} className="flex items-center gap-2 pb-2 text-ink-muted" title={field.help}>
            <input
              type="checkbox"
              checked={values[field.key] === true}
              onChange={(event) => onChange({ ...values, [field.key]: event.target.checked })}
            />
            {field.label}
          </label>
        ) : (
          <label key={field.key} className="flex min-w-48 flex-1 flex-col gap-1 text-ink-muted" title={field.help}>
            {field.label}
            <input
              className={inputStyle}
              value={typeof values[field.key] === "string" ? (values[field.key] as string) : ""}
              placeholder={field.placeholder}
              autoComplete="off"
              onChange={(event) => onChange({ ...values, [field.key]: event.target.value })}
            />
          </label>
        ),
      )}
    </div>
  );
}

// ADR-57's default: once sent, the client decides the order, so Solarr sends only a few at a time.
const DEFAULT_MAX_QUEUED = 10;

function OptionFields({
  categories,
  category,
  onCategory,
  removeCompleted,
  onRemoveCompleted,
  importForeign,
  onImportForeign,
  maxQueued,
  onMaxQueued,
  priority,
  onPriority,
  sendUser,
  onSendUser,
  sendRSS,
  onSendRSS,
  seed,
}: {
  /** The kind files downloads under a category; one that cannot has no category to set. */
  categories: boolean;
  category: string;
  onCategory: (value: string) => void;
  removeCompleted: boolean;
  onRemoveCompleted: (value: boolean) => void;
  importForeign: boolean;
  onImportForeign: (value: boolean) => void;
  maxQueued: number;
  onMaxQueued: (value: number) => void;
  priority: number;
  onPriority: (value: number) => void;
  sendUser: boolean;
  onSendUser: (value: boolean) => void;
  sendRSS: boolean;
  onSendRSS: (value: boolean) => void;
  /** Torrent clients only: how long an imported torrent keeps seeding before it is removed. */
  seed?: {
    ratio: string; onRatio: (value: string) => void; minutes: string; onMinutes: (value: string) => void;
    both: boolean; onBoth: (value: boolean) => void;
  };
}) {
  return (
    <div className="flex flex-wrap items-end gap-3 text-xs">
      {categories && (
        <label
          className="flex min-w-32 flex-col gap-1 text-ink-muted"
          title={t("downloaders.emptySendsEachLibraryS")}
        >
          {t("setup.clients.category")}
          <input className={inputStyle} value={category} placeholder={t("downloaders.solarrMusic")} onChange={(event) => onCategory(event.target.value)} />
        </label>
      )}
      <label className="flex items-center gap-2 pb-2 text-ink-muted">
        <input type="checkbox" checked={removeCompleted} onChange={(event) => onRemoveCompleted(event.target.checked)} />
        {t("downloaders.removeCompletedDownloadsOnce")}
      </label>
      {categories && (
        <label className="flex items-center gap-2 pb-2 text-ink-muted" title={t("downloaders.importForeignHelp")}>
          <input type="checkbox" checked={importForeign} onChange={(event) => onImportForeign(event.target.checked)} />
          {t("downloaders.importForeign")}
        </label>
      )}
      <label
        className="flex w-36 flex-col gap-1 text-ink-muted"
        title={t("downloaders.automaticSearchesBeyondThis")}
      >
        {t("downloaders.downloadsAtOnce")}
        <input
          className={inputStyle}
          type="number"
          min={1}
          max={1000}
          value={maxQueued}
          onChange={(event) => onMaxQueued(Math.max(1, Math.min(1000, Number(event.target.value) || 1)))}
        />
      </label>
      <label
        className="flex w-28 flex-col gap-1 text-ink-muted"
        title={t("downloaders.1To50OfTheClients")}
      >
        {t("transcode.priority")}
        <input
          className={inputStyle}
          type="number"
          min={1}
          max={50}
          value={priority}
          onChange={(event) => onPriority(Math.max(1, Math.min(50, Number(event.target.value) || 25)))}
        />
      </label>
      <label
        className="flex items-center gap-2 pb-2 text-ink-muted"
        title={t("downloaders.aSearchYouStartA")}
      >
        <input type="checkbox" checked={sendUser} onChange={(event) => onSendUser(event.target.checked)} />
        {t("downloaders.alwaysSendMyGrabs")}
      </label>
      <label
        className="flex items-center gap-2 pb-2 text-ink-muted"
        title={t("downloaders.aReleaseRssFindsFor")}
      >
        <input type="checkbox" checked={sendRSS} onChange={(event) => onSendRSS(event.target.checked)} />
        {t("downloaders.alwaysSendRssGrabs")}
      </label>
      {seed && removeCompleted && (
        <>
          <label className="flex w-32 flex-col gap-1 text-ink-muted" title={t("downloaders.setARatioATime")}>
            {t("downloaders.seedToRatio")}
            <input className={inputStyle} type="number" min={0} step={0.1} value={seed.ratio} placeholder="e.g. 1.0" onChange={(event) => seed.onRatio(event.target.value)} />
          </label>
          <label className="flex w-36 flex-col gap-1 text-ink-muted" title={t("downloaders.whicheverLimitIsReached")}>
            {t("downloaders.seedForMinutes")}
            <input className={inputStyle} type="number" min={0} step={10} value={seed.minutes} placeholder="e.g. 4320" onChange={(event) => seed.onMinutes(event.target.value)} />
          </label>
          <label className="flex items-center gap-2 text-ink-muted" title={t("downloaders.offRemovesTheTorrent")}>
            <input type="checkbox" checked={seed.both} onChange={(event) => seed.onBoth(event.target.checked)} />
            {t("downloaders.waitForBothLimits")}
          </label>
          {!(Number(seed.ratio) > 0 || Number(seed.minutes) > 0) && (
            <p className="basis-full text-warn">{t("downloaders.setASeedRatioOr")}</p>
          )}
        </>
      )}
    </div>
  );
}

/** The category the torrent half of a two-protocol client files under; empty is the one above. */
function TorrentCategory({ value, onChange }: { value: string; onChange: (value: string) => void }) {
  return (
    <label className="flex max-w-xs items-center gap-2 text-xs text-ink-muted">
      {t("downloaders.torrentCategory")}
      <input className={inputStyle} value={value} autoComplete="off" onChange={(event) => onChange(event.target.value)} />
      <HelpTip>{t("downloaders.torrentCategoryHelp")}</HelpTip>
    </label>
  );
}

/** An existing client's options, as Lidarr's client dialog edits them. */
export function ClientOptionsForm({ downloader, twin, kind, onDone }: { downloader: Downloader; twin?: Downloader; kind: DownloaderKind | undefined; onDone: () => void }) {
  const current = downloader.options ?? {};
  const [torrentCategory, setTorrentCategory] = useState(twin?.options?.category ?? "");
  const [name, setName] = useState(downloader.name);
  const [baseUrl, setBaseUrl] = useState(downloader.base_url);
  const [category, setCategory] = useState(current.category ?? "");
  const [removeCompleted, setRemoveCompleted] = useState(current.remove_completed ?? true);
  const [importForeign, setImportForeign] = useState(current.import_foreign ?? false);
  const [remotePath, setRemotePath] = useState(current.remote_path ?? "");
  const [localPath, setLocalPath] = useState(current.local_path ?? "");
  const [maxQueued, setMaxQueued] = useState(current.max_queued ?? DEFAULT_MAX_QUEUED);
  const [priority, setPriority] = useState(current.priority ?? 25);
  const [sendUser, setSendUser] = useState(current.always_send_user_grabs ?? true);
  const [sendRSS, setSendRSS] = useState(current.always_send_rss_grabs ?? true);
  const [seedRatio, setSeedRatio] = useState(current.seed_ratio ? String(current.seed_ratio) : "");
  const [seedMinutes, setSeedMinutes] = useState(current.seed_minutes ? String(current.seed_minutes) : "");
  const [seedBoth, setSeedBoth] = useState(current.seed_both ?? false);
  const [stall, setStall] = useState<StallCleanup>(current.stall_cleanup ?? { enabled: false });
  const [fields, setFields] = useState<FieldValues>(fieldValues(current));
  // The stored secret is never shown, so a new one is typed in full or left alone.
  const [signInUser, setSignInUser] = useState("");
  const [signInSecret, setSignInSecret] = useState("");
  const newSecret = signInSecret === "" && signInUser === "" ? "" : kindSecret(kind, signInUser, signInSecret);
  const hasAddress = kind?.has_address ?? true;
  // The folder this client's finished downloads are in, as Solarr sees it, becomes a download folder (a client added
  // before the folder was a step of adding it has none).
  const folderPath = hasAddress ? localPath || remotePath : (current.watch_folder ?? "");
  const folders = useDownloadFolders();
  const queryClient = useQueryClient();
  const hasFolder = folderPath !== "" && (folders.data ?? []).some((folder) => samePath(folder.path, folderPath));
  const addFolder = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      const { error } = await api.POST("/downloadfolders", { body: { path: folderPath, label: downloader.name, watch: false } });
      if (error) throw new Error((error as { detail?: string }).detail ?? t("indexers.itCouldNotBe"));
    },
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["downloadfolders"] }),
  });
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      if (newSecret !== "") {
        const changed = await api.POST("/downloaders/{id}/credentials", {
          params: { path: { id: downloader.id } },
          body: { credentials: newSecret },
        });
        if (changed.error) throw changed.error;
      }
      const changed = {
          name: name.trim(), impl: downloader.impl, base_url: baseUrl.trim(), protocol: downloader.protocol,
          enabled: downloader.enabled,
          options: {
            category: category || undefined, remove_completed: removeCompleted, import_foreign: importForeign || undefined, max_queued: maxQueued, priority,
            always_send_user_grabs: sendUser, always_send_rss_grabs: sendRSS,
            seed_ratio: downloader.protocol === "torrent" && Number(seedRatio) > 0 ? Number(seedRatio) : undefined,
            seed_minutes: downloader.protocol === "torrent" && Number(seedMinutes) > 0 ? Math.round(Number(seedMinutes)) : undefined,
            seed_both: (downloader.protocol === "torrent" && seedBoth) || undefined,
            remote_path: remotePath || undefined, local_path: localPath || undefined,
            stall_cleanup: stall,
            ...fieldOptions(kind, fields),
          },
        };
      await ok(api.PATCH("/downloaders/{id}", { params: { path: { id: downloader.id } }, body: changed }));
      if (twin) {
        if (newSecret !== "") await ok(api.POST("/downloaders/{id}/credentials", { params: { path: { id: twin.id } }, body: { credentials: newSecret } }));
        await ok(api.PATCH("/downloaders/{id}", {
          params: { path: { id: twin.id } },
          body: {
            ...changed, impl: twin.impl, protocol: twin.protocol, name: twinName(changed.name),
            options: { ...twin.options, ...changed.options, category: torrentCategory || category || undefined },
          },
        }));
      }
    },
    onSuccess: onDone,
  });
  return (
    <div className="flex flex-col gap-2 border-t border-border-subtle pt-2">
      <div className="flex flex-wrap items-end gap-2 text-xs">
        <label className="flex min-w-32 flex-col gap-1 text-ink-muted">
          {t("mediaServers.name")}
          <input className={inputStyle} value={name} autoComplete="off" onChange={(event) => setName(event.target.value)} />
        </label>
        {hasAddress && (
          <label className="flex min-w-48 flex-1 flex-col gap-1 text-ink-muted">
            {t("mediaServers.address")}
            <input className={inputStyle} value={baseUrl} placeholder={kind?.address_placeholder} autoComplete="off" onChange={(event) => setBaseUrl(event.target.value)} />
          </label>
        )}
      </div>
      <KindFields kind={kind} values={fields} onChange={setFields} />
      {twin && <TorrentCategory value={torrentCategory} onChange={setTorrentCategory} />}
      <OptionFields
        categories={kind?.categories ?? true}
        category={category}
        onCategory={setCategory}
        removeCompleted={removeCompleted}
        onRemoveCompleted={setRemoveCompleted}
        importForeign={importForeign}
        onImportForeign={setImportForeign}
        maxQueued={maxQueued}
        onMaxQueued={setMaxQueued}
        priority={priority}
        onPriority={setPriority}
        sendUser={sendUser}
        onSendUser={setSendUser}
        sendRSS={sendRSS}
        onSendRSS={setSendRSS}
        seed={seeds(kind) ? { ratio: seedRatio, onRatio: setSeedRatio, minutes: seedMinutes, onMinutes: setSeedMinutes, both: seedBoth, onBoth: setSeedBoth } : undefined}
      />
      <StallFields stall={stall} onChange={setStall} />
      {kind?.secret_label && (
        <div className="flex flex-wrap items-end gap-3 text-xs">
          {kind.user_name && (
            <label className="flex min-w-40 flex-col gap-1 text-ink-muted">
              {t("downloaders.newUserName")}
              <input className={inputStyle} value={signInUser} autoComplete="off" onChange={(event) => setSignInUser(event.target.value)} />
            </label>
          )}
          <label className="flex min-w-40 flex-col gap-1 text-ink-muted">
            {newLabel(kind.secret_label)}
            <input
              className={inputStyle}
              type="password"
              value={signInSecret}
              autoComplete="off"
              placeholder={downloader.credentials.has_value ? t("downloaders.leaveEmptyToKeepTheOne") : ""}
              onChange={(event) => setSignInSecret(event.target.value)}
            />
          </label>
        </div>
      )}
      {hasAddress && (
        <div className="flex flex-wrap items-end gap-3 text-xs">
          <label className="flex min-w-48 flex-1 flex-col gap-1 text-ink-muted">
            {t("downloaders.clientPath")}
            <input className={inputStyle} value={remotePath} placeholder="/downloads" onChange={(event) => setRemotePath(event.target.value)} />
          </label>
          <PathPicker value={localPath} onChange={setLocalPath} recent={[]} label={t("downloaders.localPath")} placeholder="/data/downloads" />
        </div>
      )}
      <button
        type="button"
        disabled={save.isPending || name.trim() === "" || (hasAddress && baseUrl.trim() === "") || seedMissing(kind, removeCompleted, seedRatio, seedMinutes)}
        onClick={() => save.mutate()}
        className="w-fit rounded-md bg-accent-fill px-3 py-1 text-xs text-accent-ink disabled:opacity-50"
      >{t("mediaServers.save")}</button>
      {folderPath !== "" && (
        <div className="flex flex-wrap items-center gap-2 text-xs text-ink-muted">
          {hasFolder ? (
            <span>{t("downloaders.isADownloadFolder", { folderPath })}</span>
          ) : (
            <>
              <span>{t("downloaders.isNotADownloadFolderYet", { folderPath })}</span>
              <button
                type="button"
                disabled={addFolder.isPending}
                onClick={() => addFolder.mutate()}
                className="rounded-md border border-border-subtle px-2 py-1 text-ink hover:border-accent disabled:opacity-50"
              >
                {t("downloaders.addItToDownload")}
              </button>
            </>
          )}
          {addFolder.isError && <span className="text-danger">{(addFolder.error as Error).message}</span>}
        </div>
      )}
      {save.isError && <p className="text-xs text-danger">{problemText(save.error)}</p>}
    </div>
  );
}

function describeOptions(options: DownloaderOptions | undefined, kind: DownloaderKind | undefined): string {
  const parts = kind?.categories === false ? [] : [`category ${options?.category || "music"}`];
  if (options?.watch_folder) parts.push(`watches ${options.watch_folder}`);
  parts.push(options?.remove_completed === false ? "keeps completed downloads" : "removes completed downloads");
  if (options?.remote_path && options.local_path) parts.push(`${options.remote_path} is ${options.local_path} here`);
  parts.push(`${options?.max_queued ?? DEFAULT_MAX_QUEUED} at once`);
  if (options?.always_send_user_grabs === false) parts.push("holds your grabs when full");
  if (options?.always_send_rss_grabs === false) parts.push("holds RSS grabs when full");
  if (options?.stall_cleanup?.enabled) parts.push(`removes stalled downloads after ${options.stall_cleanup.strikes ?? 5} checks`);
  return parts.join(" · ");
}

/** Stalled-download cleanup: off unless switched on; the numbers show what applies, defaults included. */
function StallFields({ stall, onChange }: { stall: StallCleanup; onChange: (stall: StallCleanup) => void }) {
  const number = (key: "strikes" | "check_minutes" | "no_progress_hours" | "ignore_above_gb", label: string, help: string) => (
    <label className="flex w-36 flex-col gap-1 text-ink-muted" title={help}>
      {label}
      <input
        className={inputStyle}
        type="number"
        min={key === "ignore_above_gb" ? 0 : 1}
        value={stall[key] ?? ""}
        disabled={!stall.enabled}
        onChange={(event) => onChange({ ...stall, [key]: event.target.value === "" ? undefined : Math.round(Number(event.target.value)) })}
      />
    </label>
  );
  return (
    <fieldset className="flex flex-col gap-2 rounded-md border border-border-subtle p-2 text-xs">
      <label className="flex items-start gap-2">
        <input type="checkbox" checked={stall.enabled} onChange={(event) => onChange({ ...stall, enabled: event.target.checked })} />
        <span>
          <span className="text-ink">{t("downloaders.removeStalledDownloads")}</span>
          <span className="block text-ink-muted">
            {t("downloaders.aDownloadOfSolarrsThatStops")}
          </span>
        </span>
      </label>
      <div className="flex flex-wrap gap-3">
        {number("strikes", "Strikes", t("downloaders.checksInARowThatFind"))}
        {number("check_minutes", t("downloaders.checkEveryMin"), t("downloaders.howOftenProgressIsCompared"))}
        {number("no_progress_hours", t("downloaders.orAfterHours"), t("downloaders.removedAfterThisLongWithoutProgress"))}
        {number("ignore_above_gb", t("downloaders.ignoreAboveGb"), t("downloaders.biggerDownloadsAreLeftAlone0"))}
      </div>
    </fieldset>
  );
}

/** Megabytes per second for a client's average; under 1 MB/s it reads in kilobytes. */
export function formatSpeed(bytesPerSecond: number): string {
  if (bytesPerSecond >= 1_000_000) return `${(bytesPerSecond / 1_000_000).toFixed(1)} MB/s`;
  return `${Math.round(bytesPerSecond / 1_000)} KB/s`;
}
