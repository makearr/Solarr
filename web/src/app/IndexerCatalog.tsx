import { tr } from "@/lib/i18nRich";
import { PageHeader } from "@/ui/PageHeader";
import { t } from "@/lib/i18n";
import { useRef, useState } from "react";
import { useVirtualizer } from "@tanstack/react-virtual";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import {
  NO_FILTER, alreadyAdded, editableFields, filterCatalog, indexerSecret, missingDownloader, missingIndexerFields, type CatalogFilter,
} from "@/lib/indexerCatalog";
import { useDownloaderKinds, useIndexerKinds } from "@/lib/resources";
import { Button } from "@/ui/Button";
import { inputStyle } from "@/ui/form";
import { Failed } from "@/ui/Failed";

type IndexerKind = components["schemas"]["IndexerKind"];

const PROTOCOLS = { usenet: t("downloaders.usenet"), torrent: t("downloaders.torrent"), ddl: t("indexerCatalog.soulseek") } as const;
const PRIVACY = { public: t("indexerCatalog.public"), "semi-private": "Semi-private", private: t("indexerCatalog.private") } as const;
const MEDIA = { music: t("indexerCatalog.music"), tv: "TV", movies: t("discover.kind.movies"), anime: t("discover.kind.anime"), books: t("transcode.lane.books"), adult: t("indexerCatalog.adult") } as const;

const useIndexers = () => useQuery({ queryKey: ["indexers"], queryFn: () => ok(api.GET("/indexers")) });
const useDownloaders = () => useQuery({ queryKey: ["downloaders"], queryFn: () => ok(api.GET("/downloaders")) });

/** Prowlarr's add list: every indexer Solarr can search, narrowed by words, protocol, privacy and media. Every entry
 *  is optional; the chosen ones are set up on the next page. */
export function IndexerCatalog() {
  const kinds = useIndexerKinds();
  const indexers = useIndexers();
  const navigate = useNavigate();
  const [filter, setFilter] = useState<CatalogFilter>(NO_FILTER);
  const [chosen, setChosen] = useState<string[]>([]);
  const shown = filterCatalog(kinds.data ?? [], filter);
  const scroller = useRef<HTMLDivElement>(null);
  const list = useRef<HTMLUListElement>(null);
  const scrollMargin = list.current?.offsetTop ?? 0;
  const rows = useVirtualizer({ count: shown.length, getScrollElement: () => scroller.current, estimateSize: () => 76, overscan: 8, scrollMargin });
  const toggle = (id: string, on: boolean) => setChosen((current) => (on ? [...current, id] : current.filter((one) => one !== id)));

  return (
    <div ref={scroller} className="mx-auto flex h-full max-w-4xl flex-col gap-4 overflow-y-auto p-6">
      <PageHeader
        breadcrumbs={[
          <Link key="indexers" to="/connections/indexers" className="hover:text-ink hover:underline">{t("providerDefs.tab.indexer")}</Link>,
          <span key="add" aria-current="page">{t("pageTitle.addIndexers")}</span>,
        ]}
        title={t("pageTitle.addIndexers")}
        subtitle={t("indexerCatalog.tickTheOnesTo")}
      />

      <div className="flex flex-wrap items-end gap-2 text-xs">
        <label className="flex min-w-56 flex-1 flex-col gap-1 text-ink-muted">
          {t("action.search")}
          <input
            className={inputStyle}
            value={filter.text}
            placeholder={t("indexerCatalog.nameOrDescription")}
            onChange={(event) => setFilter({ ...filter, text: event.target.value })}
          />
        </label>
        <FilterSelect label={t("indexerCatalog.protocol")} value={filter.protocol} options={PROTOCOLS} onChange={(protocol) => setFilter({ ...filter, protocol })} />
        <FilterSelect label={t("indexerCatalog.privacy")} value={filter.privacy} options={PRIVACY} onChange={(privacy) => setFilter({ ...filter, privacy })} />
        <FilterSelect label={t("indexerCatalog.media")} value={filter.media} options={MEDIA} onChange={(media) => setFilter({ ...filter, media })} />
        <label className="flex flex-col gap-1 text-ink-muted">
          {t("metadataSettings.language")}
          <select className={inputStyle} value={filter.language} onChange={(event) => setFilter({ ...filter, language: event.target.value })}>
            <option value="">{t("indexerCatalog.any")}</option>
            {[...new Set((kinds.data ?? []).map((kind) => kind.language))].sort().map((language) => (
              <option key={language} value={language}>{language}</option>
            ))}
          </select>
        </label>
        <label className="flex items-center gap-1.5 pb-1.5 text-ink-muted" title={t("indexerCatalog.someSitesNeedSomething")}>
          <input type="checkbox" checked={filter.searchableOnly} onChange={(event) => setFilter({ ...filter, searchableOnly: event.target.checked })} />{t("indexerCatalog.searchableOnly")}</label>
      </div>

      {kinds.isLoading && <p className="text-sm text-ink-muted">{t("mediaServers.loading")}</p>}
      {kinds.isError && <p className="text-sm text-danger">{t("indexerCatalog.theIndexerListCould")}</p>}
      {kinds.data && (
        <p className="text-xs text-ink-muted">
          {t("indexerCatalog.ofIndexers", { count: shown.length, count2: kinds.data.length })}
        </p>
      )}
      <ul ref={list} className="relative shrink-0 rounded-lg border border-border-subtle bg-surface" style={{ height: rows.getTotalSize() }}>
        {rows.getVirtualItems().map((row) => {
          const kind = shown[row.index];
          if (!kind) return null;
          const added = alreadyAdded(kind, indexers.data ?? []);
          return (
            <li
              key={kind.id}
              ref={rows.measureElement}
              data-index={row.index}
              className="absolute left-0 w-full border-b border-border-subtle last:border-b-0"
              style={{ top: 0, transform: `translateY(${row.start - scrollMargin}px)` }}
            >
              <label className={`flex items-start gap-3 p-3 ${added ? "opacity-60" : "cursor-pointer hover:bg-canvas"}`}>
                <input
                  type="checkbox"
                  className="mt-1"
                  aria-label={t("indexerCatalog.add", { name: kind.name })}
                  checked={chosen.includes(kind.id)}
                  disabled={kind.searchable === false}
                  onChange={(event) => toggle(kind.id, event.target.checked)}
                />
                <span className="flex min-w-0 flex-1 flex-col gap-1">
                  <span className="flex flex-wrap items-center gap-2">
                    <span className="font-medium">{kind.name}</span>
                    <Chip>{PROTOCOLS[kind.protocol]}</Chip>
                    <Chip tone={kind.privacy === "public" ? "ok" : undefined}>{PRIVACY[kind.privacy]}</Chip>
                    <span className="text-xs text-ink-muted">{kind.media_types.map((media) => MEDIA[media]).join(", ")}</span>
                    <span className="text-xs text-ink-muted">{kind.language}</span>
                    {kind.origin && <Chip>{t(kind.origin === "custom" ? "indexerCatalog.customFile" : "indexerCatalog.replacedByFile")}</Chip>}
                    {added && <span className="text-xs text-ink-muted">{t("indexerCatalog.alreadyAdded")}</span>}
                    {kind.searchable === false && <span className="text-xs text-warn">{t("indexerCatalog.notYet", { unsupported: (kind.unsupported ?? []).join("; ") })}</span>}
                  </span>
                  <span className="line-clamp-2 text-xs text-ink-muted">{kind.description}</span>
                </span>
              </label>
            </li>
          );
        })}
      </ul>

      <div className="sticky bottom-0 flex items-center gap-3 border-t border-border-subtle bg-canvas py-3">
        <span className="text-sm text-ink-muted">{t("indexerCatalog.chosen", { count: chosen.length })}</span>
        <Button
          variant="primary"
          disabled={chosen.length === 0}
          onClick={() => void navigate({ to: "/connections/indexers/add/setup", search: { ids: chosen.join(",") } })}
        >{t("player.next")}</Button>
        {chosen.length > 0 && (
          <button type="button" onClick={() => setChosen([])} className="text-xs text-ink-muted hover:text-ink">{t("transcode.files.clear")}</button>
        )}
      </div>
    </div>
  );
}

function FilterSelect<T extends string>({
  label, value, options, onChange,
}: { label: string; value: "" | T; options: Record<T, string>; onChange: (value: "" | T) => void }) {
  return (
    <label className="flex flex-col gap-1 text-ink-muted">
      {label}
      <select className={inputStyle} value={value} onChange={(event) => onChange(event.target.value as "" | T)}>
        <option value="">{t("indexerCatalog.any")}</option>
        {(Object.keys(options) as T[]).map((key) => (
          <option key={key} value={key}>{options[key]}</option>
        ))}
      </select>
    </label>
  );
}

function Chip({ tone, children }: { tone?: "ok"; children: React.ReactNode }) {
  return (
    <span className={`rounded-full border px-1.5 py-px text-[0.6875rem] ${tone === "ok" ? "border-ok text-ok" : "border-border-subtle text-ink-muted"}`}>
      {children}
    </span>
  );
}

/** What one chosen entry is set up with on the second page. */
interface Draft {
  address: string;
  user: string;
  secret: string;
  companion: boolean;
  /** A spec indexer's settings by name. */
  fields: Record<string, string>;
}

/** `note` is what went wrong after the indexer itself was added. */
type Outcome = { state: "added"; note?: string } | { state: "failed"; message: string };

/** The second page: each chosen entry's address and credentials, a test for each, then all are added at once. */
export function IndexerSetup() {
  const search = useSearch({ strict: false }) as { ids?: string };
  const ids = (search.ids ?? "").split(",").filter(Boolean);
  const kinds = useIndexerKinds();
  const clientKinds = useDownloaderKinds();
  const downloaders = useDownloaders();
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const chosen = ids.map((id) => kinds.data?.find((kind) => kind.id === id)).filter((kind): kind is IndexerKind => kind !== undefined);
  const [drafts, setDrafts] = useState<Record<string, Draft>>({});
  const draftOf = (kind: IndexerKind): Draft => drafts[kind.id] ?? { address: kind.base_urls[0] ?? "", user: "", secret: "", companion: false, fields: {} };
  const setDraft = (kind: IndexerKind, change: Partial<Draft>) => setDrafts((current) => ({ ...current, [kind.id]: { ...draftOf(kind), ...change } }));
  const [outcomes, setOutcomes] = useState<Record<string, Outcome>>({});

  const ready = chosen.length > 0 && chosen.every((kind) => {
    const draft = draftOf(kind);
    return missingIndexerFields(kind, draft.address, draft.user, draft.secret).length === 0;
  });

  const addAll = useMutation({
    mutationFn: async () => {
      const results: Record<string, Outcome> = {};
      for (const kind of chosen) {
        if (outcomes[kind.id]?.state === "added") {
          results[kind.id] = outcomes[kind.id]!;
          continue;
        }
        const draft = draftOf(kind);
        const { data, error } = await api.POST("/indexers", {
          body: {
            name: kind.name, impl: kind.impl, definition: kind.id, base_url: draft.address.trim(), priority: 25, enabled: true,
            api_key: indexerSecret(kind, draft.user, draft.secret, draft.fields) || undefined,
          },
        });
        if (error || !data) {
          results[kind.id] = { state: "failed", message: (error as { detail?: string } | undefined)?.detail ?? t("indexers.itCouldNotBe") };
          continue;
        }
        if (draft.companion) {
          const companion = await api.POST("/indexers/{id}/companion", { params: { path: { id: data.id } } });
          if (companion.error) {
            // Added all the same: another "Add" must not add it twice.
            results[kind.id] = { state: "added", note: t("indexerCatalog.addedItsDownloadClientWasNot", { detail: (companion.error as { detail?: string }).detail ?? "" }) };
            continue;
          }
        }
        results[kind.id] = { state: "added" };
      }
      return results;
    },
    onSuccess: (results) => {
      setOutcomes(results);
      void queryClient.invalidateQueries({ queryKey: ["indexers"] });
      void queryClient.invalidateQueries({ queryKey: ["downloaders"] });
      if (Object.values(results).every((result) => result.state === "added" && !result.note)) void navigate({ to: "/connections/indexers" });
    },
  });

  return (
    <div className="mx-auto flex h-full max-w-3xl flex-col gap-4 overflow-y-auto p-6">
      <PageHeader
        breadcrumbs={[
          <Link key="indexers" to="/connections/indexers" className="hover:text-ink hover:underline">{t("providerDefs.tab.indexer")}</Link>,
          <Link key="choose" to="/connections/indexers/add" className="hover:text-ink hover:underline">{t("pageTitle.addIndexers")}</Link>,
          <span key="set-up" aria-current="page">{t("indexerCatalog.setUp")}</span>,
        ]}
        title={t("indexerCatalog.setUpIndexer", { count: chosen.length })}
        subtitle={t("indexerCatalog.eachNeedsItsAddress")}
      />
      {kinds.isLoading && <p className="text-sm text-ink-muted">{t("mediaServers.loading")}</p>}
      {!kinds.isLoading && chosen.length === 0 && (
        <p className="text-sm text-ink-muted">
          {tr("indexerCatalog.nothingChosen", { link: <Link to="/connections/indexers/add" className="text-accent underline">{t("indexerCatalog.chooseIndexers")}</Link> })}
        </p>
      )}
      {chosen.map((kind) => (
        <SetupCard
          key={kind.id}
          kind={kind}
          draft={draftOf(kind)}
          onChange={(change) => setDraft(kind, change)}
          outcome={outcomes[kind.id]}
          companion={missingDownloader(kind, draftOf(kind).address, downloaders.data ?? [], clientKinds.data ?? [])?.label}
        />
      ))}
      {chosen.length > 0 && (
        <div className="flex items-center gap-3">
          <Button variant="primary" disabled={!ready || addAll.isPending} onClick={() => addAll.mutate()}>
            {addAll.isPending ? t("addDialog.adding") : t("indexerCatalog.addIndexer", { count: chosen.length })}
          </Button>
          {!ready && <span className="text-xs text-ink-muted">{t("indexerCatalog.fillInWhatEach")}</span>}
        </div>
      )}
    </div>
  );
}

function SetupCard({
  kind, draft, onChange, outcome, companion,
}: { kind: IndexerKind; draft: Draft; onChange: (change: Partial<Draft>) => void; outcome?: Outcome; companion?: string }) {
  const test = useMutation({
    meta: { handlesErrors: true },
    mutationFn: () => ok(api.POST("/indexers/test", {
      body: { impl: kind.impl, definition: kind.id, base_url: draft.address.trim(), api_key: indexerSecret(kind, draft.user, draft.secret, draft.fields) || undefined },
    })),
  });
  const missing = missingIndexerFields(kind, draft.address, draft.user, draft.secret);
  const presets = kind.base_urls;
  const custom = presets.length === 0 || !presets.includes(draft.address);
  return (
    <section className="flex flex-col gap-2 rounded-lg border border-border-subtle bg-surface p-3">
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="font-medium">{kind.name}</h2>
        <Chip>{PROTOCOLS[kind.protocol]}</Chip>
        <Chip tone={kind.privacy === "public" ? "ok" : undefined}>{PRIVACY[kind.privacy]}</Chip>
        {outcome?.state === "added" && <span className="text-xs text-ok">{t("indexerCatalog.added")}</span>}
      </div>
      <div className="flex flex-wrap items-end gap-2 text-xs">
        {presets.length > 1 && (
          <label className="flex flex-col gap-1 text-ink-muted">
            {t("indexerCatalog.mirror")}
            <select
              className={inputStyle}
              value={custom ? "" : draft.address}
              onChange={(event) => onChange({ address: event.target.value })}
            >
              {presets.map((url) => <option key={url} value={url}>{url}</option>)}
              <option value="">{t("indexerCatalog.other")}</option>
            </select>
          </label>
        )}
        {(presets.length <= 1 || custom) && (
          <label className="flex min-w-56 flex-1 flex-col gap-1 text-ink-muted">
            {t("mediaServers.address")}
            <input
              className={inputStyle}
              value={draft.address}
              placeholder={presets[0] ?? "https://indexer.example/"}
              autoComplete="off"
              onChange={(event) => onChange({ address: event.target.value })}
            />
          </label>
        )}
        {kind.user_label && (
          <label className="flex min-w-36 flex-col gap-1 text-ink-muted">
            {kind.user_label}
            <input className={inputStyle} value={draft.user} autoComplete="off" onChange={(event) => onChange({ user: event.target.value })} />
          </label>
        )}
        {kind.secret_label && (
          <label className="flex min-w-48 flex-col gap-1 text-ink-muted">
            {kind.secret_label}
            {kind.secret_optional ? t("indexerCatalog.optional") : ""}
            <input
              className={inputStyle}
              type="password"
              value={draft.secret}
              autoComplete="off"
              onChange={(event) => onChange({ secret: event.target.value })}
            />
          </label>
        )}
        {editableFields(kind).map((field) => (
          <SpecField
            key={field.name}
            field={field}
            value={draft.fields[field.name] ?? field.default ?? ""}
            onChange={(value) => onChange({ fields: { ...draft.fields, [field.name]: value } })}
          />
        ))}
        <button
          type="button"
          disabled={missing.length > 0 || test.isPending}
          onClick={() => test.mutate()}
          className="rounded-md border border-border-subtle px-3 py-1.5 text-ink-muted hover:text-ink disabled:opacity-50"
        >
          {test.isPending ? t("mediaServers.testing") : t("mediaServers.test")}
        </button>
      </div>
      {companion && (
        <label className="flex items-center gap-2 text-xs text-ink-muted">
          <input type="checkbox" checked={draft.companion} onChange={(event) => onChange({ companion: event.target.checked })} />
          {t("indexerCatalog.alsoAddCompanionAsA", { companion })}
        </label>
      )}
      {missing.length > 0 && <p className="text-xs text-ink-muted">{t("downloaders.stillNeededMissing", { missing: missing.join(", ") })}</p>}
      {test.data && <p className={`text-xs ${test.data.ok ? "text-ok" : "text-danger"}`}>{test.data.message}</p>}
      {test.isError && <Failed error={test.error}>{t("indexerCatalog.theTestCouldNot")}</Failed>}
      {outcome?.state === "added" && outcome.note && <p className="text-xs text-warn">{outcome.note}</p>}
      {outcome?.state === "failed" && <p className="text-xs text-danger">{outcome.message}</p>}
    </section>
  );
}

/** One setting a spec indexer asks for: text, password, a tick box or a choice. */
export function SpecField({
  field, value, onChange,
}: { field: NonNullable<IndexerKind["fields"]>[number]; value: string; onChange: (value: string) => void }) {
  if (field.type === "checkbox") {
    return (
      <label className="flex items-center gap-1.5 pb-1.5 text-ink-muted">
        <input type="checkbox" checked={value === "true"} onChange={(event) => onChange(event.target.checked ? "true" : "false")} />
        {field.label}
      </label>
    );
  }
  return (
    <label className="flex min-w-36 flex-col gap-1 text-ink-muted">
      {field.label}
      {field.type === "select" ? (
        <select className={inputStyle} value={value} onChange={(event) => onChange(event.target.value)}>
          {field.options.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
        </select>
      ) : (
        <input
          className={inputStyle}
          type={field.type === "password" ? "password" : "text"}
          value={value}
          autoComplete="off"
          onChange={(event) => onChange(event.target.value)}
        />
      )}
    </label>
  );
}
