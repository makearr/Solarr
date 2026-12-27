import { t } from "@/lib/i18n";
import { PageHeader } from "@/ui/PageHeader";
import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { CircleHelp } from "lucide-react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { editableFields, indexerSecret, missingDownloader } from "@/lib/indexerCatalog";
import { useDownloaderKinds, useIndexerKinds } from "@/lib/resources";
import { usePreference } from "@/lib/usePreference";
import { isTierVisible, useTier } from "@/lib/useTier";
import { Button } from "@/ui/Button";
import { RemoveButton } from "@/ui/RemoveButton";
import { inputStyle, labelStyle, addFormStyle } from "@/ui/form";
import { problemText } from "@/lib/useNotifications";
import { SpecField } from "./IndexerCatalog";
import { SaveBar } from "./SettingsCard";
import { Failed } from "@/ui/Failed";

type Indexer = components["schemas"]["Indexer"];
type IndexerKind = components["schemas"]["IndexerKind"];
type ConnectionTestResult = components["schemas"]["ConnectionTestResult"];

/** Changes some facts of an indexer. PATCH clears the proxy address and categories it is not given, so the rest is sent as it stands. */
function patchIndexer(indexer: Indexer, change: Partial<components["schemas"]["UpdateIndexerRequest"]>) {
  return ok(api.PATCH("/indexers/{id}", {
    params: { path: { id: indexer.id } },
    body: {
      name: indexer.name, impl: indexer.impl, base_url: indexer.base_url, priority: indexer.priority,
      enabled: indexer.enabled, egress_proxy_url: indexer.egress_proxy_url, music_categories: indexer.music_categories,
      ...change,
    },
  }));
}

/** Stage 5, ADR-37/43/47: search providers -- Newznab/Torznab, Prowlarr's API indexers and Soulseek, chosen from
 *  the catalog (/connections/indexers/add). A public one may need no API key at all. */
export function Indexers() {
  const queryClient = useQueryClient();
  const kinds = useIndexerKinds();
  const clientKinds = useDownloaderKinds();
  const downloaders = useQuery({ queryKey: ["downloaders"], queryFn: () => ok(api.GET("/downloaders")) });
  const [dismissed, setDismissed] = usePreference<string[]>("companion.dismissed", []);
  const kindOf = (indexer: Indexer) =>
    kinds.data?.find((kind) => kind.id === indexer.definition) ?? kinds.data?.find((kind) => kind.impl === indexer.impl);
  const addCompanion = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (id: number) => ok(api.POST("/indexers/{id}/companion", { params: { path: { id } } })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["downloaders"] }),
  });
  const expert = isTierVisible(useTier(), "expert");
  const [editing, setEditing] = useState<number>();
  const [explainPriority, setExplainPriority] = useState(false);

  const indexers = useQuery({
    queryKey: ["indexers"],
    queryFn: () => ok(api.GET("/indexers")),
  });

  const invalidate = () => queryClient.invalidateQueries({ queryKey: ["indexers"] });

  const update = useMutation({
    meta: { handlesErrors: true },
    mutationFn: ({ indexer, ...change }: { indexer: Indexer; enabled?: boolean; priority?: number }) => patchIndexer(indexer, change),
    onSuccess: invalidate,
  });

  const [testResults, setTestResults] = useState<Record<number, ConnectionTestResult>>({});
  const test = useMutation({
    mutationFn: async (id: number) => {
      const { data, error } = await api.POST("/indexers/{id}/test", { params: { path: { id } } });
      if (error) throw error;
      return { id, result: data! };
    },
    onSuccess: ({ id, result }) => {
      setTestResults((prev) => ({ ...prev, [id]: result }));
      void invalidate();
    },
  });

  const remove = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async (id: number) => {
      await ok(api.DELETE("/indexers/{id}", { params: { path: { id } } }));
    },
    onSuccess: invalidate,
  });

  return (
    <div className="mx-auto flex h-full max-w-3xl flex-col gap-4 overflow-y-auto p-6">
      <header className="flex flex-col gap-1">
        <PageHeader title={t("providerDefs.tab.indexer")} />
        <p className="text-sm leading-relaxed text-ink-muted">
          {t("indexers.whereReleasesAreSearchedFor")}
        </p>
        <Link
          to="/connections/indexers/add"
          className="mt-1 w-fit rounded-md bg-accent-fill px-3 py-1.5 text-sm text-accent-ink"
        >{t("indexers.addIndexers")}</Link>
      </header>

      <Proxies />

      <div className="flex items-center gap-2">
        <h2 className="text-sm font-medium">{t("indexers.connectedByPriority")}</h2>
        <button
          type="button"
          aria-label={t("indexers.whatPriorityMeans")}
          aria-expanded={explainPriority}
          onClick={() => setExplainPriority(!explainPriority)}
          className="rounded-full text-ink-muted hover:text-ink"
        >
          <CircleHelp aria-hidden className="size-4" />
        </button>
      </div>
      {explainPriority && (
        <p className="rounded-lg border border-border-subtle bg-surface p-3 text-xs leading-relaxed text-ink-muted">
          {t("indexers.priorityHelp")}
        </p>
      )}

      {indexers.isLoading && <p className="text-sm text-ink-muted">{t("mediaServers.loading")}</p>}
      {indexers.error !== null && <p className="text-sm text-danger">{t("indexers.indexersCouldNotBe")}</p>}

      {indexers.data && indexers.data.length > 0 ? (
        <ul className="flex flex-col gap-2">
          {[...indexers.data].sort((a, b) => a.priority - b.priority || a.name.localeCompare(b.name)).map((indexer) => (
            <li
              key={indexer.id}
              className="flex flex-col gap-1 rounded-lg border border-border-subtle bg-surface p-3"
            >
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{indexer.name}</span>
                {indexer.queries_30d ? <span className="ml-2 text-xs text-ink-muted">{t("indexers.use30Days", { queries: indexer.queries_30d, results: indexer.results_30d ?? 0 })}</span> : null}
                <span className="rounded-full border border-border-subtle px-1.5 py-px text-[0.6875rem] text-ink-muted">
                  {kindOf(indexer)?.name ?? indexer.impl}
                </span>
                <span className="truncate font-mono text-xs text-ink-muted">{indexer.base_url}</span>
                <span className="ml-auto flex shrink-0 items-center gap-2 text-xs">
                  {/* A public indexer that takes no key has nothing to warn about. */}
                  {indexer.source && <Badge tone="ok">{indexer.source.awaiting_key || !indexer.source.upstream_base_url ? t("indexers.viaProwlarr") : t("indexers.fromProwlarr")}</Badge>}
                  {!kindOf(indexer) || kindOf(indexer)?.secret_label !== undefined ? (
                    <Badge tone={indexer.api_key.has_value || kindOf(indexer)?.secret_optional ? "ok" : "warn"}>
                      {indexer.api_key.has_value ? t("indexers.keySet") : t("indexers.noKey")}
                    </Badge>
                  ) : null}
                  <label className="flex items-center gap-1 text-ink-muted">
                    <input
                      type="checkbox"
                      checked={indexer.enabled}
                      disabled={update.isPending}
                      onChange={(event) => update.mutate({ indexer, enabled: event.target.checked })}
                    />
                    {indexer.enabled ? t("indexers.active") : t("indexers.paused")}
                  </label>
                  <button
                    type="button"
                    onClick={() => test.mutate(indexer.id)}
                    disabled={test.isPending}
                    className="rounded-md border border-border-subtle px-2 py-0.5 text-ink-muted hover:text-ink disabled:opacity-50"
                  >
                    {test.isPending && test.variables === indexer.id ? t("mediaServers.testing") : t("mediaServers.test")}
                  </button>
                  <button
                    type="button"
                    aria-expanded={editing === indexer.id}
                    onClick={() => setEditing(editing === indexer.id ? undefined : indexer.id)}
                    className="rounded-md border border-border-subtle px-2 py-0.5 text-ink-muted hover:text-ink"
                  >{t("mediaServers.edit")}</button>
                  <RemoveButton
                    aria-label={t("indexers.remove", { name: indexer.name })}
                    confirm={{ title: t("indexers.removeThisIndexer"), body: t("indexers.removesAndItsStoredApiKey", { name: indexer.name }) }}
                    onClick={() => remove.mutate(indexer.id)}
                    disabled={remove.isPending}
                  />
                </span>
              </div>
              <span className="flex flex-wrap items-center gap-1 text-xs text-ink-muted">
                <PriorityInput
                  key={indexer.priority}
                  value={indexer.priority}
                  busy={update.isPending}
                  onSave={(priority) => update.mutate({ indexer, priority })}
                />
                {indexer.caps_fetched_at ? t("indexers.capabilitiesLastRead", { value: new Date(indexer.caps_fetched_at).toLocaleString() }) : t("indexers.capabilitiesNeverRead")}
                {expert && indexer.egress_proxy_url ? t("indexers.flaresolverrProxy", { egress_proxy_url: indexer.egress_proxy_url }) : ""}
              </span>
              {editing === indexer.id && (
                <ConnectionForm indexer={indexer} kind={kindOf(indexer)} onSaved={invalidate} onDone={() => setEditing(undefined)} />
              )}
              <UpstreamKey indexer={indexer} onSaved={invalidate} />
              <ProxyPicker indexer={indexer} onSaved={invalidate} />
              {kindOf(indexer) && <ClientPicker indexer={indexer} protocol={kindOf(indexer)!.protocol} onSaved={invalidate} />}
              <QueryLimit indexer={indexer} onSaved={invalidate} />
              <MusicCategories indexer={indexer} onSaved={invalidate} />
              {(() => {
                const companion = missingDownloader(kindOf(indexer), indexer.base_url, downloaders.data ?? [], clientKinds.data ?? []);
                const key = `indexer:${indexer.id}`;
                return companion && downloaders.data && !dismissed.includes(key) && (
                  <span className="flex flex-wrap items-center gap-2 rounded-md border border-border-subtle p-2 text-xs text-ink-muted">
                    {t("indexers.companionMissing", { name: companion.label })}
                    <button
                      type="button"
                      disabled={addCompanion.isPending}
                      onClick={() => addCompanion.mutate(indexer.id)}
                      className="rounded-md border border-border-subtle px-2 py-0.5 text-ink hover:border-accent disabled:opacity-50"
                    >
                      {t("indexers.addLabelAsADownload", { label: companion.label })}
                    </button>
                    <button type="button" onClick={() => setDismissed([...dismissed, key])} className="hover:text-ink">{t("downloaders.notNow")}</button>
                    {addCompanion.isError && <Failed error={addCompanion.error} inline className="text-danger">{t("indexers.itCouldNotBe")}</Failed>}
                  </span>
                );
              })()}
              {(() => {
                const result = testResults[indexer.id];
                return result && (
                  <span className={`text-xs ${result.ok ? "text-ok" : "text-danger"}`}>{result.message}</span>
                );
              })()}
            </li>
          ))}
        </ul>
      ) : (
        indexers.data && (
          <p className="rounded-lg border border-border-subtle bg-surface p-3 text-sm text-ink-muted">
            {t("indexers.noIndexerIsConfigured")}
          </p>
        )
      )}

      {(update.isError || remove.isError) && (
        <p className="text-xs text-danger">
          {((remove.error ?? update.error) as { detail?: string } | null)?.detail ?? t("mediaServers.refused")}
        </p>
      )}

      <details className="rounded-lg border border-border-subtle bg-surface p-3">
        <summary className="cursor-pointer text-sm">{t("indexers.addOneIndexerBy")}</summary>
        <div className="mt-3">
          <AddIndexer onAdded={invalidate} expert={expert} />
        </div>
      </details>
    </div>
  );
}

/** An indexer's name, address and credentials; empty credentials keep the stored ones. */
function ConnectionForm({ indexer, kind, onSaved, onDone }: {
  indexer: Indexer; kind: IndexerKind | undefined; onSaved: () => void; onDone: () => void;
}) {
  const [name, setName] = useState(indexer.name);
  const [baseUrl, setBaseUrl] = useState(indexer.base_url);
  const [user, setUser] = useState("");
  const [secret, setSecret] = useState("");
  const [fields, setFields] = useState<Record<string, string>>({});
  const siteFields = kind ? editableFields(kind) : [];
  const typed = user !== "" || secret !== "" || Object.keys(fields).length > 0;
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      await patchIndexer(indexer, { name: name.trim(), base_url: baseUrl.trim() });
      if (!typed) return;
      await ok(api.POST("/indexers/{id}/apikey", {
        params: { path: { id: indexer.id } }, body: { api_key: kind ? indexerSecret(kind, user, secret, fields) : secret },
      }));
    },
    onSuccess: onDone,
    // Also after a failure: the name may be saved although the key was not.
    onSettled: onSaved,
  });
  // Both parts are stored as one, so half of a pair would lose the other half.
  const half = kind?.user_label !== undefined && (user === "") !== (secret === "");
  return (
    <form
      className="flex flex-wrap items-end gap-2 border-t border-border-subtle pt-2 text-xs"
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate();
      }}
    >
      <label className="flex min-w-32 flex-col gap-1 text-ink-muted">
        {t("mediaServers.name")}
        <input className={inputStyle} value={name} autoComplete="off" onChange={(event) => setName(event.target.value)} />
      </label>
      <label className="flex min-w-48 flex-1 flex-col gap-1 text-ink-muted">
        {t("mediaServers.address")}
        <input className={inputStyle} value={baseUrl} autoComplete="off" onChange={(event) => setBaseUrl(event.target.value)} />
      </label>
      {siteFields.map((field) => (
        <SpecField
          key={field.name}
          field={field}
          value={fields[field.name] ?? field.default ?? ""}
          onChange={(value) => setFields({ ...fields, [field.name]: value })}
        />
      ))}
      {siteFields.length === 0 && kind?.user_label && (
        <label className="flex min-w-32 flex-col gap-1 text-ink-muted">
          {kind.user_label}
          <input className={inputStyle} value={user} autoComplete="off" onChange={(event) => setUser(event.target.value)} />
        </label>
      )}
      {siteFields.length === 0 && (!kind || kind.secret_label) && (
        <label className="flex min-w-40 flex-col gap-1 text-ink-muted">
          {kind?.secret_label ?? t("indexers.apiKeyOptional")}
          <input
            className={inputStyle}
            type="password"
            value={secret}
            placeholder={indexer.api_key.has_value ? t("downloaders.leaveEmptyToKeepTheOne") : ""}
            autoComplete="off"
            onChange={(event) => setSecret(event.target.value)}
          />
        </label>
      )}
      <Button type="submit" disabled={save.isPending || name.trim() === "" || baseUrl.trim() === "" || half}>{t("mediaServers.save")}</Button>
      {siteFields.length > 0 && indexer.api_key.has_value && <p className="w-full text-ink-muted">{t("indexers.fillAllToChange")}</p>}
      {save.isError && <p className="w-full text-danger">{problemText(save.error)}</p>}
    </form>
  );
}

function AddIndexer({ onAdded, expert }: { onAdded: () => void; expert: boolean }) {
  const [name, setName] = useState("");
  const [impl, setImpl] = useState("newznab");
  const [baseUrl, setBaseUrl] = useState("");
  const [apiKey, setApiKey] = useState("");
  const [priority, setPriority] = useState(25);
  const [egressProxyUrl, setEgressProxyUrl] = useState("");
  const [categories, setCategories] = useState("3000");

  const create = useMutation({
    meta: { handlesErrors: true },
    mutationFn: async () => {
      await ok(api.POST("/indexers", {
        body: {
          name, impl, base_url: baseUrl, api_key: apiKey || undefined, priority, enabled: true,
          egress_proxy_url: egressProxyUrl || undefined,
          music_categories: parseCategories(categories),
        },
      }));
    },
    onSuccess: () => {
      setName("");
      setBaseUrl("");
      setApiKey("");
      setPriority(25);
      setEgressProxyUrl("");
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
        {t("importLists.form.type")}
        <select className={inputStyle} value={impl} onChange={(event) => setImpl(event.target.value)}>
          <option value="newznab">{t("indexers.newznab")}</option>
          <option value="torznab">{t("indexers.torznab")}</option>
        </select>
      </label>
      <label className="flex min-w-32 flex-col gap-1 text-xs text-ink-muted">
        {t("mediaServers.name")}
        <input
          className={inputStyle}
          value={name}
          placeholder={t("indexers.nzbgeek")}
          autoComplete="off"
          onChange={(event) => setName(event.target.value)}
        />
      </label>
      <label className="flex min-w-48 flex-1 flex-col gap-1 text-xs text-ink-muted">
        {t("indexers.baseUrl")}
        <input
          className={inputStyle}
          value={baseUrl}
          placeholder="https://api.example.com"
          autoComplete="off"
          onChange={(event) => setBaseUrl(event.target.value)}
        />
      </label>
      <label className="flex min-w-40 flex-col gap-1 text-xs text-ink-muted">
        {t("indexers.apiKeyOptional")}
        <input
          className={inputStyle}
          type="password"
          value={apiKey}
          autoComplete="off"
          onChange={(event) => setApiKey(event.target.value)}
        />
      </label>
      <label className={labelStyle}>
        {t("indexers.musicCategories")}
        <input
          className={`${inputStyle} w-28`}
          value={categories}
          title={t("indexers.newznabCategoryNumbersCommaSeparated")}
          onChange={(event) => setCategories(event.target.value)}
        />
      </label>
      <label className={labelStyle}>
        {t("transcode.priority")}
        <input
          className={`${inputStyle} w-20`}
          type="number"
          min={1}
          max={50}
          value={priority}
          onChange={(event) => setPriority(Number(event.target.value))}
        />
      </label>
      {expert && (
        <label className="flex min-w-48 flex-col gap-1 text-xs text-ink-muted">
          {t("indexers.flaresolverrProxyOptional")}
          <input
            className={inputStyle}
            value={egressProxyUrl}
            placeholder="http://flaresolverr:8191"
            autoComplete="off"
            onChange={(event) => setEgressProxyUrl(event.target.value)}
          />
        </label>
      )}
      <Button
        variant="primary"
        type="submit"
        disabled={!name.trim() || !baseUrl.trim() || create.isPending}
      >
        {create.isPending ? t("indexers.connecting") : t("indexers.connect")}
      </Button>
      {create.isError && <p className="w-full text-xs text-danger">{(create.error as { detail?: string } | null)?.detail ?? t("arrImport.thatConnectionCouldNot2")}</p>}
    </form>
  );
}

function Badge({ tone, children }: { tone: "ok" | "warn"; children: React.ReactNode }) {
  return (
    <span
      className={`rounded-full border px-1.5 py-px text-[0.6875rem] ${
        tone === "ok" ? "border-border-subtle text-ink-muted" : "border-warn text-warn"
      }`}
    >
      {children}
    </span>
  );
}

/** "3000, 3040" as numbers; anything that is not a number is dropped. */
function parseCategories(text: string): number[] {
  return text
    .split(/[\s,]+/)
    .map((part) => Number(part))
    .filter((category) => Number.isInteger(category) && category > 0);
}

/** D17: the Newznab categories music is searched and RSS-read in, editable in place. */
function MusicCategories({ indexer, onSaved }: { indexer: Indexer; onSaved: () => void }) {
  const current = (indexer.music_categories ?? []).join(", ");
  const [text, setText] = useState(current);
  const save = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => patchIndexer(indexer, { music_categories: parseCategories(text) }),
    onSuccess: onSaved,
  });
  return (
    <form
      className="flex items-center gap-2 text-xs text-ink-muted"
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate();
      }}
    >
      <label className="flex items-center gap-1.5">
        {t("indexers.musicCategories")}
        <input
          className={`${inputStyle} w-28`}
          value={text}
          placeholder={t("indexers.fromTheIndexer")}
          title={t("indexers.newznabCategoryNumbersCommaSeparated")}
          onChange={(event) => setText(event.target.value)}
        />
      </label>
      <SaveBar dirty={text !== current} busy={save.isPending} onSave={() => save.mutate()} sticky={false} />
      {save.isError && <Failed error={save.error} inline className="text-danger">{t("indexers.refused")}</Failed>}
      <span>{listedMedia(indexer.categories_json)}</span>
    </form>
  );
}

const mediaRoots: [string, number][] = [["movies", 2000], ["music", 3000], ["TV", 5000], ["adult", 6000], ["books", 7000]];

/** Which media types the indexer's own capabilities list a category for; asked only for those. */
function listedMedia(capsJson: string | undefined): string {
  if (!capsJson) return "capabilities not read yet: Test reads them";
  try {
    const caps = JSON.parse(capsJson) as { Categories?: { ID: number; Subcategories?: { ID: number }[] }[] };
    const ids = (caps.Categories ?? []).flatMap((category) => [category.ID, ...(category.Subcategories ?? []).map((sub) => sub.ID)]);
    if (ids.length === 0) return "lists no categories: asked for everything";
    const found = mediaRoots.filter(([, root]) => ids.some((id) => id >= root && id < root + 1000)).map(([name]) => name);
    return found.length > 0 ? `lists ${found.join(", ")}` : "lists no media type Solarr serves";
  } catch {
    return "";
  }
}

/** An indexer's priority, saved when it is left or Enter is pressed; 1 to 50, lower preferred. */
function PriorityInput({ value, busy, onSave }: { value: number; busy: boolean; onSave: (priority: number) => void }) {
  const [draft, setDraft] = useState(String(value));
  const commit = () => {
    const parsed = Math.round(Number(draft));
    if (Number.isFinite(parsed) && parsed >= 1 && parsed <= 50 && parsed !== value) onSave(parsed);
    else setDraft(String(value));
  };
  return (
    <label className="flex items-center gap-1">
      {t("indexers.priority")}
      <input
        type="number"
        min={1}
        max={50}
        value={draft}
        disabled={busy}
        onChange={(event) => setDraft(event.target.value)}
        onBlur={commit}
        onKeyDown={(event) => {
          if (event.key === "Enter") event.currentTarget.blur();
        }}
        className="w-12 rounded-md border border-border-subtle bg-canvas px-1 py-0.5 text-xs text-ink
                   focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent"
      />
    </label>
  );
}

type ProxyEntry = components["schemas"]["Proxy"];

/** The list of proxies indexers can go through: HTTP, SOCKS5 and FlareSolverr, or those a synced Prowlarr brought. */
function Proxies() {
  const queryClient = useQueryClient();
  const proxies = useQuery({ queryKey: ["proxies"], queryFn: () => ok(api.GET("/proxies")) });
  const [name, setName] = useState("");
  const [kind, setKind] = useState<ProxyEntry["kind"]>("flaresolverr");
  const [address, setAddress] = useState("");
  const refresh = () => {
    void queryClient.invalidateQueries({ queryKey: ["proxies"] });
    void queryClient.invalidateQueries({ queryKey: ["indexers"] });
  };
  const add = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/proxies", { body: { name, kind, url: address } })),
    onSuccess: () => {
      setName("");
      setAddress("");
      refresh();
    },
  });
  const remove = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (id: number) => ok(api.DELETE("/proxies/{id}", { params: { path: { id } } })),
    onSuccess: refresh,
  });
  return (
    <details className="rounded-lg border border-border-subtle bg-surface p-3 text-sm">
      <summary className="cursor-pointer font-medium">{t("indexers.proxies", { count: proxies.data?.length ?? 0 })}</summary>
      <ul className="mt-2 flex flex-col gap-1 text-xs">
        {proxies.data?.map((proxy) => (
          <li key={proxy.id} className="flex items-center gap-2">
            <span className="text-ink">{proxy.name}</span>
            <Badge tone="ok">{proxy.kind}</Badge>
            <span className="truncate font-mono text-ink-muted">{proxy.url}</span>
            {proxy.source_arr_id && <span className="text-ink-muted">{t("indexers.fromProwlarr2")}</span>}
            <span className="ml-auto">
              <RemoveButton aria-label={t("indexers.remove", { name: proxy.name })} confirm={{ title: t("indexers.removeThisProxy"), body: t("indexers.removesIndexersThatUseItConnect", { name: proxy.name }) }} onClick={() => remove.mutate(proxy.id)} disabled={remove.isPending} />
            </span>
          </li>
        ))}
        {proxies.data?.length === 0 && <li className="text-ink-muted">{t("indexers.noneYetProwlarrS")}</li>}
      </ul>
      {remove.isError && <p className="mt-1 text-xs text-danger">{(remove.error as { detail?: string }).detail ?? t("queue.itCouldNotBe")}</p>}
      <form
        className="mt-2 flex flex-wrap items-center gap-2 text-xs"
        onSubmit={(event) => {
          event.preventDefault();
          add.mutate();
        }}
      >
        <input className={`${inputStyle} w-36`} placeholder={t("mediaServers.name")} value={name} onChange={(event) => setName(event.target.value)} />
        <select className={inputStyle} value={kind} onChange={(event) => setKind(event.target.value as ProxyEntry["kind"])}>
          <option value="flaresolverr">FlareSolverr</option>
          <option value="http">{t("indexers.http")}</option>
          <option value="socks5">{t("indexers.socks5")}</option>
        </select>
        <input
          className={`${inputStyle} w-64`}
          placeholder={kind === "socks5" ? "socks5://host:1080" : kind === "http" ? "http://host:3128" : "http://host:8191"}
          value={address}
          onChange={(event) => setAddress(event.target.value)}
        />
        <button type="submit" disabled={!name || !address || add.isPending} className="rounded-md border border-border-subtle px-2 py-0.5 text-ink-muted hover:text-ink disabled:opacity-50">{t("indexers.addProxy")}</button>
        {add.isError && <span className="text-danger">{(add.error as { detail?: string }).detail ?? t("indexers.itCouldNotBe")}</span>}
      </form>
    </details>
  );
}

/** An indexer taken over from Prowlarr that still searches through it, because Prowlarr hides the site's key. */
function UpstreamKey({ indexer, onSaved }: { indexer: Indexer; onSaved: () => void }) {
  const [key, setKey] = useState("");
  const use = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/indexers/{id}/use-upstream", { params: { path: { id: indexer.id } }, body: { api_key: key } })),
    onSuccess: () => {
      setKey("");
      onSaved();
    },
  });
  if (!indexer.source?.awaiting_key || !indexer.source.upstream_base_url) return null;
  return (
    <span className="flex flex-wrap items-center gap-2 rounded-md border border-border-subtle p-2 text-xs text-ink-muted">
      {t("indexers.prowlarrKeyHidden", { url: indexer.source.upstream_base_url })}
      <input
        type="password"
        autoComplete="off"
        aria-label={t("indexers.apiKeyOf", { name: indexer.name })}
        value={key}
        onChange={(event) => setKey(event.target.value)}
        className={inputStyle}
      />
      <button
        type="button"
        disabled={use.isPending}
        onClick={() => use.mutate()}
        className="rounded-md border border-border-subtle px-2 py-0.5 text-ink hover:border-accent disabled:opacity-50"
      >
        {t("indexers.useItDirectly")}
      </button>
      {use.isError && <span className="text-danger">{(use.error as { detail?: string }).detail ?? t("indexers.itCouldNotBeChanged")}</span>}
    </span>
  );
}

/** Which proxy of the list one indexer's requests go through. */
function ProxyPicker({ indexer, onSaved }: { indexer: Indexer; onSaved: () => void }) {
  const proxies = useQuery({ queryKey: ["proxies"], queryFn: () => ok(api.GET("/proxies")) });
  const save = useMutation({
    mutationFn: (proxyId: number) => patchIndexer(indexer, { proxy_id: proxyId }),
    onSuccess: onSaved,
  });
  if (!proxies.data || proxies.data.length === 0) return null;
  return (
    <label className="flex items-center gap-1.5 text-xs text-ink-muted">
      {t("indexers.proxy")}
      <select
        className={inputStyle}
        value={indexer.proxy_id ?? 0}
        disabled={save.isPending}
        onChange={(event) => save.mutate(Number(event.target.value))}
      >
        <option value={0}>{t("indexers.none")}</option>
        {proxies.data.map((proxy) => (
          <option key={proxy.id} value={proxy.id}>{proxy.name} ({proxy.kind})</option>
        ))}
      </select>
    </label>
  );
}

/** Which download client an indexer's releases go to: any that takes the protocol, or one of them. */
function ClientPicker({ indexer, protocol, onSaved }: { indexer: Indexer; protocol: IndexerKind["protocol"]; onSaved: () => void }) {
  const downloaders = useQuery({ queryKey: ["downloaders"], queryFn: () => ok(api.GET("/downloaders")) });
  const save = useMutation({
    mutationFn: (clientId: number) => patchIndexer(indexer, { download_client_id: clientId }),
    onSuccess: onSaved,
  });
  const fitting = (downloaders.data ?? []).filter((client) => client.protocol === protocol);
  if (fitting.length < 2 && !indexer.download_client_id) return null;
  return (
    <label className="flex items-center gap-1.5 text-xs text-ink-muted">
      {t("downloaders.downloadClient")}
      <select
        className={inputStyle}
        value={indexer.download_client_id ?? 0}
        disabled={save.isPending}
        onChange={(event) => save.mutate(Number(event.target.value))}
      >
        <option value={0}>{t("indexers.anyThatTakes", { protocol })}</option>
        {fitting.map((client) => (
          <option key={client.id} value={client.id}>{client.name}</option>
        ))}
      </select>
    </label>
  );
}

/** The most requests an hour the indexer allows, if it states one; Solarr paces itself 20% under it and backs off on a limit error. */
function QueryLimit({ indexer, onSaved }: { indexer: Indexer; onSaved: () => void }) {
  const [text, setText] = useState(indexer.queries_per_hour ? String(indexer.queries_per_hour) : "");
  const save = useMutation({
    mutationFn: (limit: number) => patchIndexer(indexer, { queries_per_hour: limit }),
    onSuccess: onSaved,
  });
  const current = indexer.queries_per_hour ? String(indexer.queries_per_hour) : "";
  const submit = () => save.mutate(Math.max(0, Math.round(Number(text) || 0)));
  return (
    <form
      className="flex items-center gap-2 text-xs text-ink-muted"
      onSubmit={(event) => {
        event.preventDefault();
        submit();
      }}
    >
      <label className="flex items-center gap-1.5" title={t("indexers.requestsAnHourTheIndexer")}>
        {t("indexers.requestsPerHour")}
        <input className={`${inputStyle} w-20`} inputMode="numeric" value={text} placeholder={t("indexers.noLimit")} onChange={(event) => setText(event.target.value)} />
      </label>
      <SaveBar dirty={text !== current} busy={save.isPending} onSave={submit} sticky={false} />
    </form>
  );
}
