import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";

import { api, ok } from "@/api/client";
import type { components } from "@/api/schema";
import { t, tOr, type MessageKey } from "@/lib/i18n";
import { Button } from "@/ui/Button";
import { Dialog } from "@/ui/Dialog";
import { useMediaTypes } from "@/lib/useMediaTypes";
import { useDiscoverLibraries } from "@/lib/resources";
import { inputStyle, labelStyle } from "@/ui/form";

import { LanguagePicker } from "./LanguagePicker";
import { TermChips } from "./TermChips";
import { Card } from "./SettingsCard";

type Library = components["schemas"]["LibraryDiscoverSettings"];
type Global = components["schemas"]["DiscoverGlobalSettings"];

/** Genres to suggest before a library has any recommendations of its own to count. */
const COMMON_GENRES = ["Action", "Animation", "Comedy", "Crime", "Documentary", "Drama", "Family", "Fantasy", "Horror", "Mystery", "Reality", "Romance", "Science Fiction", "Talk", "Thriller", "War"];

const LIST_LABELS: Record<string, MessageKey> = {
  highest_rated: "discover.list.highest_rated",
  trending: "discover.list.trending",
  upcoming: "discover.list.upcoming",
  classics: "discover.list.classics",
  collections: "discover.list.collections",
};


function GlobalNumber({ label, help, value, onChange }: { label: MessageKey; help: MessageKey; value: number; onChange: (value: number) => void }) {
  return (
    <label className={labelStyle} title={t(help)}>
      <span>{t(label)}</span>
      <input type="number" className={inputStyle} value={value} onChange={(event) => onChange(Number(event.target.value))} />
    </label>
  );
}

/** The server's answer replaces a draft only while the draft is still what the server last said; later edits stay as unsaved ones. */
function useDraft<T>(server: T | undefined): [T | null, (next: T) => void] {
  const [draft, setDraft] = useState<T | null>(null);
  const baseline = useRef<T | undefined>(undefined);
  useEffect(() => {
    if (server === undefined) return;
    const previous = baseline.current;
    baseline.current = server;
    setDraft((current) => (current === null || JSON.stringify(current) === JSON.stringify(previous) ? server : current));
  }, [server]);
  return [draft, setDraft];
}

const GLOBAL_DEFAULTS: Global = { enabled: false, exclude_genres: [], exclude_networks: [], classic_age_years: 25, min_rating: 7, min_votes: 1000, auto_add_per_day: 5, auto_add_search: false };

/** Settings > Discover: the switch, what is never recommended and each library's lists and auto-add gates. */
export function DiscoverSettings() {
  const queryClient = useQueryClient();
  const settings = useQuery({ queryKey: ["discover-settings"], queryFn: () => ok(api.GET("/settings/discover")) });
  const saveGlobal = useMutation({
    meta: { handlesErrors: true },
    mutationFn: (body: components["schemas"]["DiscoverGlobalSettings"]) => ok(api.PUT("/settings/discover", { body })),
    onSuccess: (data) => {
      queryClient.setQueryData(["discover-settings"], data);
      void queryClient.invalidateQueries({ queryKey: ["general-settings"] });
      void queryClient.invalidateQueries({ queryKey: ["discover-libraries"] });
    },
  });
  const global = settings.data?.global;
  const [draftOrNull, setDraftGlobal] = useDraft<Global>(global);
  const draftGlobal = draftOrNull ?? GLOBAL_DEFAULTS;
  return (
    <div className="flex flex-col gap-6">
      <Card title={t("discover.title")} help={t("discover.help")}>
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            disabled={!global || saveGlobal.isPending}
            checked={global?.enabled ?? false}
            // The switch saves what is on screen with it, so a pending edit is neither lost nor left behind.
            onChange={(event) => global && saveGlobal.mutate({ ...draftGlobal, enabled: event.target.checked })}
          />
          {t("discover.switch")}
        </label>
        <p className="text-xs text-ink-muted">{t("discover.switchHelp")}</p>
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
          <GlobalNumber label="discover.classicYears" help="discover.classicYearsHelp" value={draftGlobal.classic_age_years} onChange={(value) => setDraftGlobal({ ...draftGlobal, classic_age_years: value })} />
          <GlobalNumber label="discover.minRating" help="discover.minRatingHelp" value={draftGlobal.min_rating} onChange={(value) => setDraftGlobal({ ...draftGlobal, min_rating: value })} />
          <GlobalNumber label="discover.minVotes" help="discover.minVotesHelp" value={draftGlobal.min_votes} onChange={(value) => setDraftGlobal({ ...draftGlobal, min_votes: value })} />
          <GlobalNumber label="discover.autoAddPerDay" help="discover.autoAddPerDayHelp" value={draftGlobal.auto_add_per_day} onChange={(value) => setDraftGlobal({ ...draftGlobal, auto_add_per_day: value })} />
        </div>
        <label className="flex items-center gap-2 text-sm" title={t("discover.autoAddSearchHelp")}>
          <input type="checkbox" checked={draftGlobal.auto_add_search} onChange={(event) => setDraftGlobal({ ...draftGlobal, auto_add_search: event.target.checked })} />
          {t("discover.autoAddSearch")}
        </label>
        <TermChips label={t("discover.neverGenres")} value={draftGlobal.exclude_genres} onChange={(next) => setDraftGlobal({ ...draftGlobal, exclude_genres: next })} suggestions={COMMON_GENRES} />
        <TermChips label={t("discover.neverNetworks")} value={draftGlobal.exclude_networks} onChange={(next) => setDraftGlobal({ ...draftGlobal, exclude_networks: next })} />
        <div className="flex items-center gap-2">
          <Button variant="primary" disabled={!global} busy={saveGlobal.isPending} onClick={() => global && saveGlobal.mutate({ ...draftGlobal, enabled: global.enabled })}>
            {t("discover.save")}
          </Button>
          {saveGlobal.isError && <span role="alert" className="text-xs text-danger">{(saveGlobal.error as { detail?: string }).detail ?? t("discover.refused")}</span>}
        </div>
      </Card>
      {groupByLibrary(settings.data?.libraries ?? []).map((members) => <LibraryCard key={members[0]!.library_id ?? members[0]!.category_id} members={members} globalOn={global?.enabled ?? false} />)}
    </div>
  );
}

/** One section's title: its media type, and its kind where several categories of the library share the type. */
export function sectionTitle(category: Library, all: Library[], mediaTypes: readonly { key: string; label: string }[]): string {
  const typeLabel = mediaTypes.find((type) => type.key === category.media_type)?.label ?? category.media_type ?? category.name ?? "";
  const shared = all.filter((other) => other.media_type === category.media_type).length > 1;
  if (!shared || !category.kind) return typeLabel;
  return tOr(`discover.kind.${category.kind}`, category.kind.charAt(0).toUpperCase() + category.kind.slice(1));
}

/** The categories of one library together, in the order the server lists them. */
export function groupByLibrary(libraries: Library[]): Library[][] {
  const groups = new Map<number, Library[]>();
  for (const library of libraries) {
    const key = library.library_id ?? library.category_id;
    groups.set(key, [...(groups.get(key) ?? []), library]);
  }
  return [...groups.values()];
}

/** What a library's categories share: language and exclusions are one choice for the library, not one per category. */
export function withShared(member: Library, shared: Library): Library {
  return { ...member, original_languages: shared.original_languages, languages_set: shared.languages_set, exclude_genres: shared.exclude_genres, exclude_networks: shared.exclude_networks };
}

function LibraryCard({ members, globalOn }: { members: Library[]; globalOn: boolean }) {
  const queryClient = useQueryClient();
  const [draftOrNull, setDrafts] = useDraft<Library[]>(members);
  const drafts = draftOrNull ?? members;
  const lead = drafts[0]!;
  const many = drafts.length > 1;
  const mediaTypes = useMediaTypes();
  const poolGenres = useQuery({
    queryKey: ["discover-genres", lead.category_id],
    queryFn: () => ok(api.GET("/discover/genres", { params: { query: { category_id: lead.category_id } } })),
    enabled: drafts.some((one) => one.enabled),
  });
  const refreshed = () => {
    void queryClient.invalidateQueries({ queryKey: ["discover-settings"] });
    void queryClient.invalidateQueries({ queryKey: ["discover-libraries"] });
  };
  const put = (body: Library) => ok(api.PUT("/settings/discover/libraries/{category_id}", { params: { path: { category_id: body.category_id } }, body }));
  const save = useMutation({ meta: { handlesErrors: true }, mutationFn: () => Promise.all(drafts.map((one) => put(withShared(one, lead)))), onSuccess: refreshed });
  const refreshNow = useMutation({ meta: { handlesErrors: true }, mutationFn: () => Promise.all(members.map(put)), onSuccess: refreshed });
  const feedKinds = useDiscoverLibraries().data?.filter((one) => drafts.some((member) => member.category_id === one.category_id)).flatMap((one) => one.feeds.map((feed) => feed.kind)) ?? [];
  const kinds = [...new Set([...feedKinds, ...drafts.flatMap((one) => one.disabled_kinds)].filter((kind) => kind !== ""))].sort();
  const [previewing, setPreviewing] = useState<number | null>(null);
  const change = (categoryId: number, patch: Partial<Library>) => setDrafts(drafts.map((one) => (one.category_id === categoryId ? { ...one, ...patch } : one)));
  const shared = (patch: Partial<Library>) => setDrafts(drafts.map((one) => ({ ...one, ...patch })));
  const previewed = drafts.find((one) => one.category_id === previewing);
  return (
    <Card title={lead.name ?? String(lead.category_id)} help={globalOn ? t("discover.libraryHelp") : t("discover.libraryOff")}>
      <LanguagePicker
        label={t("discover.languages")}
        help={lead.languages_set ? undefined : t("discover.languagesFromProfile")}
        value={lead.original_languages}
        onChange={(next) => shared({ original_languages: next, languages_set: true })}
      />
      <TermChips label={t("discover.libraryGenres")} value={lead.exclude_genres} onChange={(next) => shared({ exclude_genres: next })} suggestions={[...(poolGenres.data ?? []).map((one) => one.genre), ...COMMON_GENRES]} />
      <TermChips label={t("discover.libraryNetworks")} value={lead.exclude_networks} onChange={(next) => shared({ exclude_networks: next })} />
      {kinds.length > 1 && (
        <fieldset className="flex flex-wrap items-center gap-3 text-sm">
          <legend className="text-xs text-ink-muted">{t("discover.kinds")}</legend>
          {kinds.map((kind) => (
            <label key={kind} className="flex items-center gap-1">
              <input
                type="checkbox"
                checked={!lead.disabled_kinds.includes(kind)}
                onChange={(event) => shared({ disabled_kinds: event.target.checked ? lead.disabled_kinds.filter((one) => one !== kind) : [...lead.disabled_kinds, kind] })}
              />
              {kind}
            </label>
          ))}
        </fieldset>
      )}
      {drafts.map((draft) => (
        <div key={draft.category_id} className="flex flex-col gap-2 border-t border-border-subtle pt-2">
          {many && <span className="text-sm font-medium">{sectionTitle(draft, drafts, mediaTypes)}</span>}
          <FeedProblems category={draft.category_id} />
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" checked={draft.enabled} onChange={(event) => change(draft.category_id, { enabled: event.target.checked })} />
            {t("discover.recommendations")}
          </label>
          <label className="flex items-start gap-2 text-sm">
            <input
              type="checkbox"
              className="mt-1"
              checked={draft.auto_add}
              onChange={(event) => {
                change(draft.category_id, { auto_add: event.target.checked });
                if (event.target.checked) setPreviewing(draft.category_id);
              }}
            />
            <span>
              {t("discover.addAutomatically")}
              <span className="block text-xs text-ink-muted">{t("discover.addAutomaticallyHelp")}</span>
            </span>
          </label>
          <table className="text-sm">
            <thead>
              <tr className="text-left text-xs text-ink-muted">
                <th>{t("discover.listName")}</th>
                <th>{t("discover.enabled")}</th>
                <th>{t("discover.amount")}</th>
              </tr>
            </thead>
            <tbody>
              {draft.types.map((row, index) => {
                const edit = (patch: Partial<typeof row>) => change(draft.category_id, { types: draft.types.map((other, at) => (at === index ? { ...other, ...patch } : other)) });
                return (
                  <tr key={row.type}>
                    <td>{t(LIST_LABELS[row.type] ?? "discover.list.highest_rated")}</td>
                    <td><input type="checkbox" aria-label={t(LIST_LABELS[row.type] ?? "discover.list.highest_rated")} checked={row.enabled} onChange={(event) => edit({ enabled: event.target.checked })} /></td>
                    <td><input type="number" className={inputStyle} value={row.amount} onChange={(event) => edit({ amount: Number(event.target.value) })} /></td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      ))}
      <div className="flex items-center gap-2">
        <Button variant="primary" busy={save.isPending} onClick={() => save.mutate()}>{t("discover.saveRefresh")}</Button>
        {members.some((one) => one.enabled) && <Button busy={refreshNow.isPending} onClick={() => refreshNow.mutate()}>{t("discover.refreshNow")}</Button>}
        {refreshNow.isError && <span className="text-xs text-danger">{(refreshNow.error as { detail?: string }).detail ?? t("discover.refused")}</span>}
        {save.isError && <span className="text-xs text-danger">{(save.error as { detail?: string }).detail ?? t("discover.refused")}</span>}
      </div>
      {previewed && (
        <AutoAddPreview
          library={withShared(previewed, lead)}
          onConfirm={() => setPreviewing(null)}
          onCancel={() => {
            change(previewed.category_id, { auto_add: false });
            setPreviewing(null);
          }}
        />
      )}
    </Card>
  );
}

/** What auto-add would add now with the unsaved settings, shown before it is switched on (nothing is added by looking). */
function AutoAddPreview({ library, onConfirm, onCancel }: { library: Library; onConfirm: () => void; onCancel: () => void }) {
  const preview = useQuery({
    queryKey: ["discover-auto-add-preview", library],
    queryFn: () => ok(api.POST("/settings/discover/libraries/{category_id}/preview", { params: { path: { category_id: library.category_id } }, body: library })),
  });
  const data = preview.data;
  return (
    <Dialog
      title={t("discover.preview.title", { name: library.name ?? String(library.category_id) })}
      description={t("discover.preview.description")}
      width="wide"
      onClose={onCancel}
      closeLabel={t("discover.preview.cancel")}
      actions={
        <>
          <Button variant="ghost" onClick={onCancel}>{t("discover.preview.cancel")}</Button>
          <Button variant="primary" disabled={!data} onClick={onConfirm}>{t("discover.preview.confirm")}</Button>
        </>
      }
    >
      {preview.isLoading && <p className="text-sm text-ink-muted">{t("discover.preview.loading")}</p>}
      {preview.isError && <p className="text-sm text-danger">{(preview.error as { detail?: string }).detail ?? t("discover.preview.failed")}</p>}
      {data && data.items.length === 0 && <p className="text-sm text-ink-muted">{t("discover.preview.empty")}</p>}
      {data && data.items.length > 0 && (
        <div className="flex flex-col gap-2">
          <p className="text-sm font-medium">{t("discover.preview.summary", { add: data.would_add, held: data.held_back })}</p>
          <ul className="flex max-h-[50vh] flex-col gap-1 overflow-y-auto text-sm">
            {data.items.map((item, index) => (
              <li key={index} className="flex flex-col gap-0.5 border-b border-border-subtle py-1">
                <span>
                  {item.title}
                  {item.year ? ` (${item.year})` : ""}
                  <span className="ml-2 text-xs text-ink-muted">{item.rating.toFixed(1)} · {item.votes}</span>
                </span>
                {item.would_add ? (
                  <span className="text-xs text-ok">{t("discover.preview.wouldAdd")}</span>
                ) : (
                  item.rejections.map((rejection) => (
                    <span key={rejection.reason + (rejection.value ?? "")} className="text-xs text-ink-muted">
                      {tOr(`discover.reason.${rejection.reason}`, rejection.reason).replace("{value}", rejection.value ?? "")}
                    </span>
                  ))
                )}
              </li>
            ))}
          </ul>
        </div>
      )}
    </Dialog>
  );
}

/** Only the lists that failed on their last read; when each was read lives in the scheduler's log. */
function FeedProblems({ category }: { category: number }) {
  const libraries = useDiscoverLibraries();
  const failing = (libraries.data?.find((one) => one.category_id === category)?.feeds ?? []).filter((feed) => feed.last_error);
  if (failing.length === 0) return null;
  return (
    <ul className="flex flex-col gap-0.5 text-xs text-danger">
      {failing.map((feed) => (
        <li key={`${feed.type}:${feed.kind}:${feed.source}`}>
          {t(LIST_LABELS[feed.type] ?? "discover.list.highest_rated")}
          {feed.kind ? ` (${feed.kind})` : ""}
          {feed.source ? ` · ${feed.source}` : ""}
          {": "}
          {t(`discover.feedError.${feed.last_error}` as MessageKey)}
        </li>
      ))}
    </ul>
  );
}
